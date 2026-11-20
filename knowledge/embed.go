// Package knowledge implements the two-layer RAG knowledge base (global +
// per-task): document ingestion (chunk → embed), semantic + keyword retrieval,
// and the embeddings clients. It degrades to keyword search when no embedder
// is configured or pgvector is unavailable — loudly (logged, and surfaced via
// the config endpoint's semantic_ready/index_stale fields), never silently
// when semantic retrieval is expected to work.
package knowledge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Embedding input types. Retrieval-optimized models (e.g. NVIDIA Nemotron
// embed models) embed passages and queries with different prefixes — using the
// right type per call is required for meaningful cosine similarity.
const (
	InputPassage = "passage"
	InputQuery   = "query"
)

// Embedding wire-dialect providers.
const (
	// ProviderOpenAICompat ("" too) sends the plain OpenAI /embeddings payload
	// — works with OpenAI/Ollama/Zhipu/SiliconFlow and every compatible gateway.
	ProviderOpenAICompat = ""
	// ProviderNVIDIA sends NVIDIA's build.nvidia.com embeddings dialect:
	// input_type (passage|query) + modality + encoding_format + truncate, and
	// NO dimensions field (NVIDIA embed models have a fixed native dimension;
	// the OpenAI-style dimensions parameter is not part of that contract).
	ProviderNVIDIA = "nvidia"
)

// EmbedConfig is one embeddings endpoint.
type EmbedConfig struct {
	Provider string // "" = OpenAI-compatible | "nvidia"
	BaseURL  string
	Model    string
	APIKey   string
	Dim      int // expected vector dimension (0 = unchecked)
}

type embedReq struct {
	Model      string   `json:"model"`
	Input      []string `json:"input"`
	Dimensions int      `json:"dimensions,omitempty"`
	// NVIDIA dialect fields (omitted for the OpenAI-compatible dialect):
	InputType      string `json:"input_type,omitempty"`
	Modality       string `json:"modality,omitempty"`
	EncodingFormat string `json:"encoding_format,omitempty"`
	Truncate       string `json:"truncate,omitempty"`
}

type embedResp struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// embedClientTimeout is generous: a 4096-dim model returning a full batch is a
// large JSON payload over a possibly slow uplink.
const embedClientTimeout = 120 * time.Second

// embedRetryBudget: transient failures (429 with backoff, 5xx, transport
// errors) are retried within this many total attempts; auth/parameter errors
// fail immediately — retrying a wrong key or a bad model id is pointless.
const embedRetryAttempts = 3

// EmbedTexts calls the /embeddings endpoint once for the given inputs (callers
// chunk large sets into batches). inputType must be InputPassage or InputQuery.
// Preserves input order via the response's index field, validates the response
// shape (count, dimensions, finite values), and retries transient failures.
func EmbedTexts(ctx context.Context, cfg EmbedConfig, texts []string, inputType string) ([][]float32, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, fmt.Errorf("embedder api_key not configured")
	}
	if strings.TrimSpace(cfg.Model) == "" {
		return nil, fmt.Errorf("embedder model not configured")
	}
	if len(texts) == 0 {
		return nil, nil
	}
	if inputType != InputPassage && inputType != InputQuery {
		return nil, fmt.Errorf("invalid embedding input_type %q (want passage or query)", inputType)
	}

	var lastErr error
	for attempt := 1; attempt <= embedRetryAttempts; attempt++ {
		if attempt > 1 {
			// exponential backoff between transient attempts (1s, 2s)
			backoff := time.Duration(attempt-1) * time.Second
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		res, retryAfter, err := embedOnce(ctx, cfg, texts, inputType)
		if err == nil {
			return res, nil
		}
		lastErr = err
		if !retryAfter.shouldRetry {
			return nil, err
		}
		if attempt < embedRetryAttempts && retryAfter.wait > 0 {
			// rate-limited: honor the server's Retry-After instead of the ladder
			select {
			case <-time.After(retryAfter.wait):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	return nil, lastErr
}

type retryPolicy struct {
	shouldRetry bool
	wait        time.Duration
}

// embedOnce performs one HTTP attempt. Transient failures (429/5xx/transport)
// return shouldRetry=true; permanent failures (auth, bad request, unknown
// model, invalid response) return false so the caller fails fast.
func embedOnce(ctx context.Context, cfg EmbedConfig, texts []string, inputType string) ([][]float32, retryPolicy, error) {
	url := strings.TrimRight(cfg.BaseURL, "/") + "/embeddings"
	payload := embedReq{Model: cfg.Model, Input: texts}
	if cfg.Provider == ProviderNVIDIA {
		// NVIDIA build API dialect. The expected dimension is validated from the
		// response — the dimensions parameter is not part of NVIDIA's contract.
		payload.InputType = inputType
		payload.Modality = "text"
		payload.EncodingFormat = "float"
		payload.Truncate = "END"
	} else if cfg.Dim > 0 {
		// OpenAI-style matryoshka dimension hint (ignored by providers without it).
		payload.Dimensions = cfg.Dim
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, retryPolicy{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, retryPolicy{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)

	client := &http.Client{Timeout: embedClientTimeout}
	resp, err := client.Do(req)
	if err != nil {
		// transport failure (timeout, refused, DNS) — transient
		return nil, retryPolicy{shouldRetry: true}, fmt.Errorf("embeddings request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))

	// auth errors are permanent: the message says what to fix, retrying won't help
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, retryPolicy{}, fmt.Errorf("embeddings authentication failed (HTTP %d): check the API key — %s", resp.StatusCode, snippet(raw))
	}
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound {
		return nil, retryPolicy{}, fmt.Errorf("embeddings rejected the request (HTTP %d): check model id and parameters — %s", resp.StatusCode, snippet(raw))
	}
	// rate limits: honor Retry-After when present
	if resp.StatusCode == http.StatusTooManyRequests {
		wait := retryDelay(resp.Header.Get("Retry-After"))
		return nil, retryPolicy{shouldRetry: true, wait: wait}, fmt.Errorf("embeddings rate limited (HTTP 429): %s", snippet(raw))
	}
	// server-side trouble: transient
	if resp.StatusCode >= 500 {
		return nil, retryPolicy{shouldRetry: true}, fmt.Errorf("embeddings server error (HTTP %d): %s", resp.StatusCode, snippet(raw))
	}

	var out embedResp
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, retryPolicy{}, fmt.Errorf("embeddings response parse failed (HTTP %d): %s", resp.StatusCode, snippet(raw))
	}
	if out.Error != nil && out.Error.Message != "" {
		return nil, retryPolicy{}, fmt.Errorf("embeddings error: %s", out.Error.Message)
	}
	if resp.StatusCode >= 400 {
		return nil, retryPolicy{}, fmt.Errorf("embeddings HTTP %d: %s", resp.StatusCode, snippet(raw))
	}
	if len(out.Data) != len(texts) {
		return nil, retryPolicy{}, fmt.Errorf("embeddings count mismatch: got %d want %d", len(out.Data), len(texts))
	}
	res := make([][]float32, len(texts))
	for _, d := range out.Data {
		if d.Index >= 0 && d.Index < len(res) {
			res[d.Index] = d.Embedding
		}
	}
	for i := range res {
		if res[i] == nil { // provider didn't return index order — fall back to positional
			for j := range out.Data {
				res[j] = out.Data[j].Embedding
			}
			break
		}
	}
	if err := validateEmbeddings(res, cfg.Dim); err != nil {
		return nil, retryPolicy{}, err
	}
	return res, retryPolicy{}, nil
}

// validateEmbeddings enforces the response contract: every vector present,
// dimension consistent with the configured expectation, values finite. A NaN
// or wrong-dimension vector would poison the pgvector index silently.
func validateEmbeddings(vecs [][]float32, wantDim int) error {
	for i, v := range vecs {
		if len(v) == 0 {
			return fmt.Errorf("embeddings validation: vector %d is empty", i)
		}
		if wantDim > 0 && len(v) != wantDim {
			return fmt.Errorf("embeddings validation: vector %d has dimension %d, want %d (check EMBEDDING_DIMENSIONS / model)", i, len(v), wantDim)
		}
		for j, x := range v {
			if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
				return fmt.Errorf("embeddings validation: vector %d contains a non-finite value at position %d", i, j)
			}
		}
	}
	return nil
}

// retryDelay parses a Retry-After header (seconds or HTTP-date); unparsable or
// absurd values fall back to a sane default.
func retryDelay(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Second
	}
	if secs, err := strconv.Atoi(v); err == nil && secs >= 0 {
		if secs > 60 {
			secs = 60 // never let a server-imposed wait stall ingestion for minutes
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			if d > time.Minute {
				d = time.Minute
			}
			return d
		}
	}
	return time.Second
}

// snippet clips a raw response body for error messages (rune-safe).
func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

// warnSemanticFailure logs (never silently swallows) a semantic-retrieval
// failure that degrades to keyword search: operators must see WHY the semantic
// layer is not contributing when they expect it to work.
func warnSemanticFailure(op string, err error) {
	log.Printf("[knowledge] semantic %s failed — degrading to keyword search for this query (semantic_ready should be re-checked): %v", op, err)
}
