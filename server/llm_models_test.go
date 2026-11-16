package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The model-discovery regression tests: the OpenAI-format branches must probe
// every plausible /models URL (bare hosts must try /v1/models, custom paths must
// be respected, a gateway without any model-list route must degrade to
// "unavailable" instead of a hard error), and the auth failure must read as an
// auth problem, not a raw gateway body.

func TestOpenAIModelCandidates(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "bare gateway root tries /v1 first",
			in:   "https://gw.example.com",
			want: []string{"https://gw.example.com/v1/models", "https://gw.example.com/models"},
		},
		{
			name: "bare host with port",
			in:   "http://127.0.0.1:8080",
			want: []string{"http://127.0.0.1:8080/v1/models", "http://127.0.0.1:8080/models"},
		},
		{
			name: "v1-suffixed base stays single-candidate",
			in:   "https://api.openai.com/v1",
			want: []string{"https://api.openai.com/v1/models"},
		},
		{
			name: "trailing slash normalized",
			in:   "https://api.openai.com/v1/",
			want: []string{"https://api.openai.com/v1/models"},
		},
		{
			name: "pasted chat-completions endpoint stripped",
			in:   "https://api.openai.com/v1/chat/completions",
			want: []string{"https://api.openai.com/v1/models"},
		},
		{
			name: "pasted responses endpoint stripped",
			in:   "https://api.openai.com/v1/responses",
			want: []string{"https://api.openai.com/v1/models"},
		},
		{
			name: "custom path respected first, host convention second",
			in:   "https://open.bigmodel.cn/api/paas/v4",
			want: []string{"https://open.bigmodel.cn/api/paas/v4/models", "https://open.bigmodel.cn/v1/models"},
		},
		{
			name: "path without v1 never auto-appends /v1 to the configured path",
			in:   "https://gw.example.com/custom-route",
			want: []string{"https://gw.example.com/custom-route/models", "https://gw.example.com/v1/models"},
		},
		{
			name: "empty input defaults to openai /v1",
			in:   "",
			want: []string{"https://api.openai.com/v1/models"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := openAIModelCandidates(tc.in)
			if len(got) != len(tc.want) {
				t.Fatalf("openAIModelCandidates(%q) = %v, want %v", tc.in, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("openAIModelCandidates(%q)[%d] = %q, want %q", tc.in, i, got[i], tc.want[i])
				}
			}
		})
	}
}

// startModelsStub is a minimal OpenAI-style /models endpoint with configurable
// behavior per path.
func startModelsStub(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(handler))
	t.Cleanup(srv.Close)
	return srv
}

func writeModelsJSON(t *testing.T, w http.ResponseWriter, ids ...string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"data": ids2data(ids)})
}

func ids2data(ids []string) []map[string]any {
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, map[string]any{"id": id})
	}
	return out
}

func TestProbeModelCandidatesBareHostPrefersV1(t *testing.T) {
	// Gateway routes only /v1/*: the first candidate (/v1/models) must hit and
	// win immediately.
	srv := startModelsStub(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"No route for GET /models"}`))
		case "/v1/models":
			writeModelsJSON(t, w, "model-a", "model-b")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	candidates := openAIModelCandidates(srv.URL)
	models, probes, emptyOK := probeModelCandidates(ctx, srv.Client(), toModelCandidates(candidates))
	if emptyOK || len(models) != 2 || models[0] != "model-a" {
		t.Fatalf("models = %v, want [model-a model-b]; probes = %+v", models, probes)
	}
	if len(probes) != 1 || probes[0].Status != http.StatusOK || probes[0].URL != srv.URL+"/v1/models" {
		t.Fatalf("the /v1/models candidate must hit first and succeed, got %+v", probes)
	}
}

func TestProbeModelCandidatesBareHostFallsBackToLiteral(t *testing.T) {
	// Gateway that serves the model list at the bare host (no /v1): the /v1
	// candidate 404s, the literal candidate wins — both are recorded.
	srv := startModelsStub(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"No route for GET /v1/models"}`))
		case "/models":
			writeModelsJSON(t, w, "root-model")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	candidates := openAIModelCandidates(srv.URL)
	models, probes, emptyOK := probeModelCandidates(ctx, srv.Client(), toModelCandidates(candidates))
	if emptyOK || len(models) != 1 || models[0] != "root-model" {
		t.Fatalf("models = %v; want the literal /models candidate to win", models)
	}
	if len(probes) != 2 || probes[0].Status != http.StatusNotFound || probes[1].Status != http.StatusOK {
		t.Fatalf("probes should record 404 on /v1/models then 200 on /models, got %+v", probes)
	}
}

func TestProbeModelCandidatesUnroutedDegradesGracefully(t *testing.T) {
	// Chat-only gateway: every candidate 404s → unavailable outcome (not a hard error).
	srv := startModelsStub(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"No route for ` + r.Method + " " + r.URL.Path + `"}`))
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	candidates := openAIModelCandidates(srv.URL)
	models, probes, emptyOK := probeModelCandidates(ctx, srv.Client(), toModelCandidates(candidates))
	if len(models) != 0 || emptyOK {
		t.Fatalf("models = %v, emptyOK = %v; want none", models, emptyOK)
	}
	if !allModelProbesUnrouted(probes) {
		t.Fatalf("all-404 probes must classify as unrouted: %+v", probes)
	}
	if len(probes) != 2 { // bare host → /v1/models then /models
		t.Fatalf("want 2 probes for a bare host, got %+v", probes)
	}
}

func TestProbeModelCandidatesAuthFailureDistinguished(t *testing.T) {
	srv := startModelsStub(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid api key"}`))
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	candidates := openAIModelCandidates(srv.URL + "/v1")
	_, probes, _ := probeModelCandidates(ctx, srv.Client(), toModelCandidates(candidates))
	if allModelProbesUnrouted(probes) {
		t.Fatal("401 must not classify as unrouted")
	}
	msg, ok := modelProbeAuthFailure(probes)
	if !ok || !strings.Contains(msg, "authentication failed") {
		t.Fatalf("modelProbeAuthFailure = %q, %v; want an auth message", msg, ok)
	}
}

func TestProbeModelCandidatesTransportErrorNotUnrouted(t *testing.T) {
	// Port 1 on localhost: connection refused — a network failure, never "unrouted".
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	candidates := openAIModelCandidates("http://127.0.0.1:1")
	client := &http.Client{Timeout: 2 * time.Second}
	_, probes, _ := probeModelCandidates(ctx, client, toModelCandidates(candidates))
	if allModelProbesUnrouted(probes) {
		t.Fatalf("transport errors must not classify as unrouted: %+v", probes)
	}
	for _, p := range probes {
		if p.Status != 0 || p.Detail == "" {
			t.Fatalf("transport failure must record status 0 with a detail, got %+v", p)
		}
	}
}

func TestProbeModelCandidatesEmptyListKeepsTrying(t *testing.T) {
	// First candidate answers 200 with no ids; second returns real ones.
	srv := startModelsStub(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/v1/models") {
			writeModelsJSON(t, w, "real-model")
			return
		}
		writeModelsJSON(t, w) // 200, empty data
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Custom path order: path/models first (empty), host/v1/models second (real).
	candidates := []modelCandidate{
		{url: srv.URL + "/models", hdr: http.Header{}},
		{url: srv.URL + "/v1/models", hdr: http.Header{}},
	}
	models, probes, emptyOK := probeModelCandidates(ctx, srv.Client(), candidates)
	if len(models) != 1 || models[0] != "real-model" || emptyOK {
		t.Fatalf("models = %v emptyOK = %v; want the second candidate to win", models, emptyOK)
	}
	if len(probes) != 2 {
		t.Fatalf("want both candidates probed, got %+v", probes)
	}
}

func TestModelListCacheRoundTrip(t *testing.T) {
	key := func(apiKey string) string { return modelListCacheKey("openai", "https://x.example/v1", apiKey, "") }
	models := []string{"m1", "m2"}
	cacheModelList("openai", "https://x.example/v1", "secret-key", "", models)
	got, ok := cachedModelList("openai", "https://x.example/v1", "secret-key", "")
	if !ok || len(got) != 2 {
		t.Fatalf("cache hit failed: ok=%v got=%v", ok, got)
	}
	if _, ok := cachedModelList("openai", "https://x.example/v1", "other-key", ""); ok {
		t.Fatal("a different API key must not read another key's cache entry")
	}
	if key("secret-key") == key("other-key") {
		t.Fatal("cache key must depend on the API key fingerprint")
	}
	// The cache key must be a fingerprint: the raw API key never appears in it.
	if strings.Contains(key("secret-key"), "secret-key") {
		t.Fatal("raw API key leaked into the cache key")
	}
}

// toModelCandidates wraps plain URLs into candidates with empty headers.
func toModelCandidates(urls []string) []modelCandidate {
	out := make([]modelCandidate, 0, len(urls))
	for _, u := range urls {
		out = append(out, modelCandidate{url: u, hdr: http.Header{}})
	}
	return out
}
