package knowledge

// Embedding-client unit tests (no DB): NVIDIA vs OpenAI request shapes, input
// typing, response validation (dimensions, finiteness, counts), and retry
// behavior (auth fails fast; 429 honors Retry-After; 5xx retries).

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func nvidiaCfg(base string) EmbedConfig {
	return EmbedConfig{Provider: ProviderNVIDIA, BaseURL: base, Model: DefaultNVIDIAModel, APIKey: "nvapi-test", Dim: 4}
}

func openaiCfg(base string) EmbedConfig {
	return EmbedConfig{Provider: ProviderOpenAICompat, BaseURL: base, Model: "text-embed-test", APIKey: "sk-test", Dim: 4}
}

// okEmbedder returns an embeddings stub replying with the given vectors.
func okEmbedder(t *testing.T, vecs [][]float32, seen func(req embedReq)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req embedReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		if seen != nil {
			seen(req)
		}
		data := make([]map[string]any, len(vecs))
		for i, v := range vecs {
			data[i] = map[string]any{"index": i, "embedding": v}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
}

func TestNVIDIARequestShape(t *testing.T) {
	var got embedReq
	var auth string
	srv := okEmbedder(t, [][]float32{{1, 0, 0, 0}}, func(req embedReq) { got = req })
	defer srv.Close()
	authHdr := ""
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHdr = r.Header.Get("Authorization")
		var req embedReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		got = req
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"index": 0, "embedding": []float32{1, 0, 0, 0}}}})
	})

	_, err := EmbedTexts(context.Background(), nvidiaCfg(srv.URL), []string{"doc text"}, InputPassage)
	if err != nil {
		t.Fatalf("EmbedTexts: %v", err)
	}
	// NVIDIA dialect fields must be present and exactly per spec
	if got.InputType != "passage" {
		t.Errorf("input_type = %q, want passage", got.InputType)
	}
	if got.Modality != "text" {
		t.Errorf("modality = %q, want text", got.Modality)
	}
	if got.EncodingFormat != "float" {
		t.Errorf("encoding_format = %q, want float", got.EncodingFormat)
	}
	if got.Truncate != "END" {
		t.Errorf("truncate = %q, want END", got.Truncate)
	}
	if got.Dimensions != 0 {
		t.Errorf("dimensions = %d, want absent for NVIDIA (fixed-dim model)", got.Dimensions)
	}
	if got.Model != DefaultNVIDIAModel {
		t.Errorf("model = %q", got.Model)
	}
	if authHdr != "Bearer nvapi-test" {
		t.Errorf("Authorization = %q", authHdr)
	}
	_ = auth // (keep linters quiet about the shadow above)
	_ = authHdr
}

func TestOpenAIRequestShapeSendsDimensions(t *testing.T) {
	var got embedReq
	srv := okEmbedder(t, [][]float32{{0, 1, 0, 0}}, func(req embedReq) { got = req })
	defer srv.Close()
	_, err := EmbedTexts(context.Background(), openaiCfg(srv.URL), []string{"doc text"}, InputQuery)
	if err != nil {
		t.Fatalf("EmbedTexts: %v", err)
	}
	if got.Dimensions != 4 {
		t.Errorf("dimensions = %d, want 4 (OpenAI-style hint)", got.Dimensions)
	}
	if got.InputType != "" || got.Truncate != "" {
		t.Errorf("NVIDIA-only fields leaked into the OpenAI dialect: %+v", got)
	}
}

func TestEmbedTextsRejectsWrongInputType(t *testing.T) {
	if _, err := EmbedTexts(context.Background(), nvidiaCfg("http://127.0.0.1:1"), []string{"x"}, "document"); err == nil {
		t.Fatal("invalid input_type must be rejected")
	}
}

func TestEmbedTextsValidatesDimensionMismatch(t *testing.T) {
	srv := okEmbedder(t, [][]float32{{1, 0, 0}}, nil) // 3-dim, config expects 4
	defer srv.Close()
	_, err := EmbedTexts(context.Background(), nvidiaCfg(srv.URL), []string{"x"}, InputQuery)
	if err == nil || !containsAll(err.Error(), "dimension") {
		t.Fatalf("dimension mismatch must be rejected, got %v", err)
	}
}

func TestEmbedTextsRejectsOutOfRangeVector(t *testing.T) {
	// A real API can return an over-range literal (1e400 overflows float32);
	// encoding/json rejects it at decode — either way an out-of-range value
	// must never reach the pgvector index.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,0,1e400,0]}]}`))
	}))
	defer srv.Close()
	if _, err := EmbedTexts(context.Background(), nvidiaCfg(srv.URL), []string{"x"}, InputQuery); err == nil {
		t.Fatal("an over-range vector must be rejected")
	}
}

func TestValidateEmbeddingsRejectsNonFinite(t *testing.T) {
	// Direct coverage of the validator (defense in depth for non-JSON paths).
	err := validateEmbeddings([][]float32{{1, 0, float32(math.Inf(1)), 0}}, 4)
	if err == nil || !containsAll(err.Error(), "non-finite") {
		t.Fatalf("non-finite values must be rejected, got %v", err)
	}
	err = validateEmbeddings([][]float32{{float32(math.NaN()), 0}}, 2)
	if err == nil || !containsAll(err.Error(), "non-finite") {
		t.Fatalf("NaN must be rejected, got %v", err)
	}
	err = validateEmbeddings([][]float32{{1, 0}}, 4)
	if err == nil || !containsAll(err.Error(), "dimension") {
		t.Fatalf("dimension mismatch must be rejected, got %v", err)
	}
}

func TestEmbedTextsAuthFailsFastWithoutRetry(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"detail":"invalid API key"}`))
	}))
	defer srv.Close()
	start := time.Now()
	_, err := EmbedTexts(context.Background(), nvidiaCfg(srv.URL), []string{"x"}, InputQuery)
	if err == nil || !containsAll(err.Error(), "authentication") {
		t.Fatalf("401 must read as an auth failure, got %v", err)
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("401 must not be retried, got %d attempts", n)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("auth failure must be immediate, took %s", time.Since(start))
	}
}

func TestEmbedTextsRetries429HonoringRetryAfter(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"detail":"rate limited"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"index": 0, "embedding": []float32{0, 0, 1, 0}}}})
	}))
	defer srv.Close()
	vecs, err := EmbedTexts(context.Background(), nvidiaCfg(srv.URL), []string{"x"}, InputQuery)
	if err != nil {
		t.Fatalf("429 then success must succeed: %v", err)
	}
	if n := atomic.LoadInt32(&calls); n != 2 {
		t.Fatalf("want exactly 2 attempts (429 then success), got %d", n)
	}
	if len(vecs) != 1 || len(vecs[0]) != 4 {
		t.Fatalf("vectors = %v", vecs)
	}
}

func TestEmbedTextsRetries5xxThenSucceeds(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) < 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"index": 0, "embedding": []float32{0, 0, 0, 1}}}})
	}))
	defer srv.Close()
	_, err := EmbedTexts(context.Background(), nvidiaCfg(srv.URL), []string{"x"}, InputQuery)
	if err != nil {
		t.Fatalf("two 502s then success must succeed: %v", err)
	}
	if n := atomic.LoadInt32(&calls); n != 3 {
		t.Fatalf("want 3 attempts, got %d", n)
	}
}

func TestEmbedTextsGivesUpAfterBudgetOnPersistent5xx(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	_, err := EmbedTexts(context.Background(), nvidiaCfg(srv.URL), []string{"x"}, InputQuery)
	if err == nil {
		t.Fatal("persistent 500 must fail")
	}
	if n := atomic.LoadInt32(&calls); n != embedRetryAttempts {
		t.Fatalf("want %d attempts, got %d", embedRetryAttempts, n)
	}
}

func TestEmbedTextsCountMismatchRejected(t *testing.T) {
	srv := okEmbedder(t, [][]float32{{1, 0, 0, 0}, {0, 1, 0, 0}}, nil) // 2 vectors for 1 input
	defer srv.Close()
	_, err := EmbedTexts(context.Background(), nvidiaCfg(srv.URL), []string{"x"}, InputQuery)
	if err == nil || !containsAll(err.Error(), "count mismatch") {
		t.Fatalf("count mismatch must be rejected, got %v", err)
	}
}

func TestEmbedTextsPreservesOrderViaIndex(t *testing.T) {
	// Respond with reversed index order; the client must restore input order.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"index": 1, "embedding": []float32{0, 0, 0, 2}},
			{"index": 0, "embedding": []float32{2, 0, 0, 0}},
		}})
	}))
	defer srv.Close()
	vecs, err := EmbedTexts(context.Background(), nvidiaCfg(srv.URL), []string{"first", "second"}, InputPassage)
	if err != nil {
		t.Fatalf("EmbedTexts: %v", err)
	}
	if vecs[0][0] != 2 || vecs[1][3] != 2 {
		t.Fatalf("order not restored via index field: %v", vecs)
	}
}

func TestRetryDelayParsing(t *testing.T) {
	if d := retryDelay("2"); d != 2*time.Second {
		t.Fatalf("retryDelay(2) = %s", d)
	}
	if d := retryDelay("999"); d > time.Minute {
		t.Fatalf("retryDelay caps at a minute, got %s", d)
	}
	if d := retryDelay(""); d != time.Second {
		t.Fatalf("retryDelay(empty) = %s", d)
	}
	if d := retryDelay("bogus"); d != time.Second {
		t.Fatalf("retryDelay(bogus) = %s", d)
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !stringContains(s, sub) {
			return false
		}
	}
	return true
}

func stringContains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
