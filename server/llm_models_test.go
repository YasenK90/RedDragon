package server

// Model-discovery regression tests (RedDragon): the candidate-URL matrix for
// the OpenAI-format branches, the unrouted/auth/transport outcome
// classification, and cache isolation. The full probe loop lives inline in
// pgListModels behind the SSRF guard (upstream v0.7.0); the end-to-end path is
// covered by the live deployed E2E in the knowledge package.

import (
	"strings"
	"testing"
)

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

func TestAllModelProbesUnrouted(t *testing.T) {
	all404 := []modelProbe{{URL: "a", Status: 404}, {URL: "b", Status: 404}}
	if !allModelProbesUnrouted(all404) {
		t.Fatal("all-404 probes must classify as unrouted")
	}
	mixed := []modelProbe{{URL: "a", Status: 404}, {URL: "b", Status: 200}}
	if allModelProbesUnrouted(mixed) {
		t.Fatal("a successful probe must not classify as unrouted")
	}
	auth := []modelProbe{{URL: "a", Status: 401}}
	if allModelProbesUnrouted(auth) {
		t.Fatal("401 must not classify as unrouted")
	}
	transport := []modelProbe{{URL: "a", Status: 0, Detail: "request failed: refused"}}
	if allModelProbesUnrouted(transport) {
		t.Fatal("transport errors must not classify as unrouted")
	}
	if allModelProbesUnrouted(nil) {
		t.Fatal("no probes must not classify as unrouted")
	}
}

func TestModelProbeAuthFailureDistinguished(t *testing.T) {
	probes := []modelProbe{
		{URL: "https://x/v1/models", Status: 401, Detail: "API returned 401 Unauthorized"},
	}
	msg, ok := modelProbeAuthFailure(probes)
	if !ok || !strings.Contains(msg, "authentication failed") {
		t.Fatalf("modelProbeAuthFailure = %q, %v; want an auth message", msg, ok)
	}
	probes404 := []modelProbe{{URL: "https://x/v1/models", Status: 404}}
	if _, ok := modelProbeAuthFailure(probes404); ok {
		t.Fatal("404 must not read as an auth failure")
	}
}

func TestModelListCacheRoundTrip(t *testing.T) {
	models := []string{"m1", "m2"}
	cacheModelList("openai", "https://x.example/v1", "secret-key", "", models)
	got, ok := cachedModelList("openai", "https://x.example/v1", "secret-key", "")
	if !ok || len(got) != 2 {
		t.Fatalf("cache hit failed: ok=%v got=%v", ok, got)
	}
	if _, ok := cachedModelList("openai", "https://x.example/v1", "other-key", ""); ok {
		t.Fatal("a different API key must not read another key's cache entry")
	}
	key := modelListCacheKey("openai", "https://x.example/v1", "secret-key", "")
	if strings.Contains(key, "secret-key") {
		t.Fatal("raw API key leaked into the cache key")
	}
	// a different proxy is a different route
	cacheModelList("openai", "https://x.example/v1", "secret-key", "socks5://p", models)
	if _, ok := cachedModelList("openai", "https://x.example/v1", "secret-key", ""); !ok {
		t.Fatal("empty-proxy entry must remain readable")
	}
}
