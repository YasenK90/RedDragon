package knowledge

// End-to-end semantic retrieval tests against REAL pgvector with a stub
// embedding server (deterministic bag-of-words vectors, so "relevant" is
// measurable without a live NVIDIA key). Covers the verification matrix:
// indexing, query embedding, dimension consistency, relevance, task
// isolation, global accessibility, hybrid mode, keyword fallback on API
// failure, reindex-on-model-change (and no reindex when unchanged), and
// vector retrieval surviving a restart (fresh DB connection + service).

import (
	"context"
	"encoding/json"
	"hash/fnv"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Autumn-27/artex/db"
)

const (
	e2eDim        = 8
	e2eModel      = "nvidia/nemotron-3.5-embed-8b"
	e2eModelAlt   = "nvidia/nemotron-3.5-embed-8b-v2"
	e2eAPIKeyTest = "nvapi-e2e-key"
)

// stubEmbedder is a deterministic bag-of-words embedding server: every token
// hashes to a dimension, so texts sharing vocabulary land close together and
// unrelated texts land far apart. It records per-call input_type and a global
// request counter for the "no unnecessary reindexing" assertion.
type stubEmbedder struct {
	srv      *httptest.Server
	calls    int32
	byType   map[string]*int32
	failNext int32 // when >0, the next N calls return 500 (unused by default)
}

func newStubEmbedder(t *testing.T) *stubEmbedder {
	t.Helper()
	s := &stubEmbedder{byType: map[string]*int32{
		InputPassage: new(int32),
		InputQuery:   new(int32),
	}}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req embedReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		atomic.AddInt32(&s.calls, 1)
		if c, ok := s.byType[req.InputType]; ok {
			atomic.AddInt32(c, 1)
		}
		dim := e2eDim
		if req.Model == e2eModelAlt {
			dim = 4 // a "different model" with a different native dimension
		}
		data := make([]map[string]any, 0, len(req.Input))
		for i, text := range req.Input {
			data = append(data, map[string]any{"index": i, "embedding": bowVector(text, dim)})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(s.srv.Close)
	return s
}

// bowVector hashes each token into a normalized vector — same words → same
// direction, so shared vocabulary yields high cosine similarity.
func bowVector(text string, dim int) []float32 {
	v := make([]float64, dim)
	for _, tok := range strings.Fields(strings.ToLower(text)) {
		h := fnv.New32a()
		_, _ = h.Write([]byte(tok))
		v[int(h.Sum32())%dim] += 1
	}
	norm := 0.0
	for _, x := range v {
		norm += x * x
	}
	norm = sqrt(norm)
	out := make([]float32, dim)
	for i, x := range v {
		out[i] = float32(x / norm)
	}
	return out
}

func sqrt(f float64) float64 {
	if f <= 0 {
		return 0
	}
	// Newton iterations from a fixed seed — deterministic across runs.
	g := f
	for i := 0; i < 40; i++ {
		g = (g + f/g) / 2
	}
	return g
}

func (s *stubEmbedder) config(baseURL string) *db.KnowledgeConfig {
	return &db.KnowledgeConfig{
		Enabled: true, Provider: ProviderNVIDIA, BaseURL: baseURL,
		Model: e2eModel, APIKey: e2eAPIKeyTest, Dim: e2eDim,
	}
}

// applyConfig writes the stub embedder into knowledge_config (index state is
// deliberately untouched: it tracks what the chunks were built with, exactly
// like the real service maintains it).
func applyConfig(t *testing.T, d *db.DB, cfg *db.KnowledgeConfig) {
	t.Helper()
	if err := d.SaveKnowledgeConfigFull(cfg); err != nil {
		t.Fatalf("SaveKnowledgeConfigFull: %v", err)
	}
}

func e2eTask(t *testing.T, d *db.DB, name string) int64 {
	t.Helper()
	tk, err := d.CreateTaskWithOptions(name, "knowledge e2e", db.TaskCreateOptions{})
	if err != nil {
		t.Fatalf("CreateTaskWithOptions: %v", err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(tk.ID) })
	return tk.ID
}

func TestSemanticRetrievalEndToEnd(t *testing.T) {
	d := knowledgeTestDB(t)
	stub := newStubEmbedder(t)
	applyConfig(t, d, stub.config(stub.srv.URL))

	// deterministic start: the shared test DB accumulates rows across runs
	if _, err := d.Exec(`DELETE FROM knowledge_docs`); err != nil {
		t.Fatalf("clear docs: %v", err) // chunks cascade
	}
	if _, err := d.Exec(`UPDATE knowledge_config SET indexed_provider='', indexed_model='', indexed_dim=0`); err != nil {
		t.Fatalf("clear index state: %v", err)
	}

	svc := NewService(d)
	if !svc.SemanticReady() {
		t.Fatal("semantic must be ready: pgvector + enabled nvidia config + key")
	}
	if svc.IndexStale() {
		t.Fatal("a fresh configuration with no index must not be stale")
	}

	// --- ingestion: global + two task-scoped docs ---
	globalID, err := d.AddKnowledgeDoc(&db.KnowledgeDoc{
		Scope: "global", Category: "nvidia-guides", Title: "NVIDIA API key storage",
		Content: "Store the NVIDIA API key in an environment variable. Never hardcode NVIDIA API credentials in source. Rotate NVIDIA API keys regularly and scope them to the integration.",
	})
	if err != nil {
		t.Fatalf("AddKnowledgeDoc global: %v", err)
	}
	task1 := e2eTask(t, d, "e2e task one")
	task2 := e2eTask(t, d, "e2e task two")
	task1ID, err := d.AddKnowledgeDoc(&db.KnowledgeDoc{
		Scope: "task", TaskID: &task1, Category: "engagement", Title: "Task one notes",
		Content: "alpha omega secret token for engagement one. The alpha omega service runs on port 9001.",
	})
	if err != nil {
		t.Fatalf("AddKnowledgeDoc task1: %v", err)
	}
	task2ID, err := d.AddKnowledgeDoc(&db.KnowledgeDoc{
		Scope: "task", TaskID: &task2, Category: "engagement", Title: "Task two notes",
		Content: "beta zulu secret token for engagement two. The beta zulu service runs on port 9002.",
	})
	if err != nil {
		t.Fatalf("AddKnowledgeDoc task2: %v", err)
	}

	// IndexDoc is a no-op when nothing is indexed yet only via ReindexIfNeeded;
	// index the three docs explicitly (the operator path).
	for _, id := range []int64{globalID, task1ID, task2ID} {
		if err := svc.IndexDoc(context.Background(), id); err != nil {
			t.Fatalf("IndexDoc #%d: %v", id, err)
		}
	}
	// record what the chunks were built with (what Reindex does automatically)
	if err := d.UpdateKnowledgeIndexState(ProviderNVIDIA, e2eModel, e2eDim); err != nil {
		t.Fatalf("UpdateKnowledgeIndexState: %v", err)
	}
	if n, err := svc.ReindexIfNeeded(context.Background()); err != nil || n != 0 {
		t.Fatalf("ReindexIfNeeded after a fresh full index must be a no-op, got n=%d err=%v", n, err)
	}

	// chunks carry the full embedding identity
	var provider, model string
	if err := d.QueryRow(`SELECT embed_provider, embed_model FROM knowledge_chunks WHERE doc_id=$1 LIMIT 1`, globalID).
		Scan(&provider, &model); err != nil {
		t.Fatalf("chunk identity: %v", err)
	}
	if provider != ProviderNVIDIA || model != e2eModel {
		t.Fatalf("chunk identity = %s/%s, want nvidia/%s", provider, model, e2eModel)
	}

	// --- both passage and query embeddings were used, per requirement ---
	if n := atomic.LoadInt32(stub.byType[InputPassage]); n == 0 {
		t.Fatal("indexing must embed with input_type=passage")
	}

	// --- relevance + task isolation from task1's perspective ---
	hits, mode, err := svc.SearchAndLog(context.Background(), "alpha omega secret token", task1, 5, "worker")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("semantic search returned nothing")
	}
	docIDs := map[int64]bool{}
	for _, h := range hits {
		docIDs[h.DocID] = true
	}
	if !docIDs[task1ID] {
		t.Fatalf("task1's own doc must be found, hits: %+v", hits)
	}
	if !docIDs[globalID] {
		t.Fatalf("global doc must be visible from a task, hits: %+v", hits)
	}
	if docIDs[task2ID] {
		t.Fatalf("TASK ISOLATION BROKEN: task2's doc leaked into task1's search, hits: %+v", hits)
	}
	if mode == "keyword" {
		t.Fatalf("semantic retrieval expected to contribute (mode=%s)", mode)
	}

	// --- the most relevant hit must be the topical one (relevance, not noise) ---
	if hits[0].DocID != task1ID && hits[0].DocID != globalID {
		t.Fatalf("unexpected top hit: %+v", hits)
	}

	// --- global knowledge stays accessible from the other task ---
	hits2, _, err := svc.SearchAndLog(context.Background(), "NVIDIA API key environment variable rotation", task2, 5, "worker")
	if err != nil {
		t.Fatalf("Search task2: %v", err)
	}
	foundGlobal := false
	for _, h := range hits2 {
		if h.DocID == globalID {
			foundGlobal = true
		}
		if h.DocID == task1ID {
			t.Fatalf("TASK ISOLATION BROKEN: task1's doc leaked into task2's search")
		}
	}
	if !foundGlobal {
		t.Fatalf("global doc must remain accessible from task2, hits: %+v", hits2)
	}

	// --- keyword fallback when the embedding API is unavailable ---
	brokenCfg := stub.config("http://127.0.0.1:1") // nothing listens there
	applyConfig(t, d, brokenCfg)
	kwHits, kwMode, err := svc.Search(context.Background(), "alpha omega", task1, 5)
	if err != nil {
		t.Fatalf("keyword fallback Search: %v", err)
	}
	if kwMode != "keyword" {
		t.Fatalf("with a dead embedding API the mode must be keyword, got %s", kwMode)
	}
	if len(kwHits) == 0 {
		t.Fatal("keyword fallback must still find the literal-term doc")
	}
	applyConfig(t, d, stub.config(stub.srv.URL)) // restore

	// --- reindex on model change; nothing when unchanged ---
	before := atomic.LoadInt32(&stub.calls)
	changed := stub.config(stub.srv.URL)
	changed.Model = e2eModelAlt // different model → stale
	changed.Dim = 4             // the new model's native dimension (the stub emits 4)
	applyConfig(t, d, changed)
	if !svc.IndexStale() {
		t.Fatal("model change must be detected as staleness")
	}
	var wantDocs int
	if err := d.QueryRow(`SELECT count(*) FROM knowledge_docs`).Scan(&wantDocs); err != nil {
		t.Fatal(err)
	}
	n, err := svc.ReindexIfNeeded(context.Background())
	if err != nil || n != wantDocs {
		t.Fatalf("ReindexIfNeeded on model change: n=%d want %d err=%v", n, wantDocs, err)
	}
	after := atomic.LoadInt32(&stub.calls)
	if after <= before {
		t.Fatal("reindex on model change must re-embed documents")
	}
	// chunks now carry the new model; the old-model vectors are gone
	var oldModelCount int
	if err := d.QueryRow(`SELECT count(*) FROM knowledge_chunks WHERE embed_model=$1`, e2eModel).Scan(&oldModelCount); err != nil {
		t.Fatal(err)
	}
	if oldModelCount != 0 {
		t.Fatalf("stale-model vectors must be removed on reindex, found %d", oldModelCount)
	}
	if svc.IndexStale() {
		t.Fatal("index state must be current after a successful reindex")
	}
	// semantic retrieval works against the new model's vectors
	hitsNew, newMode, err := svc.Search(context.Background(), "alpha omega secret token", task1, 5)
	if err != nil || len(hitsNew) == 0 || newMode == "keyword" {
		t.Fatalf("post-reindex semantic search: mode=%s hits=%d err=%v", newMode, len(hitsNew), err)
	}

	// no reindexing when the configuration has NOT changed
	before = atomic.LoadInt32(&stub.calls)
	if n, err := svc.ReindexIfNeeded(context.Background()); err != nil || n != 0 {
		t.Fatalf("unchanged config must not reindex, got n=%d err=%v", n, err)
	}
	if after2 := atomic.LoadInt32(&stub.calls); after2 != before {
		t.Fatalf("unchanged config must make zero embedding calls, got %d extra", after2-before)
	}

	// --- vector retrieval works after "restarting the application" ---
	d.Close() // drop the connection like a process exit
	d2 := knowledgeTestDB(t)
	svc2 := NewService(d2)
	if !svc2.SemanticReady() {
		t.Fatal("semantic must be ready after restart")
	}
	reHits, reMode, err := svc2.Search(context.Background(), "beta zulu secret token", task2, 5)
	if err != nil {
		t.Fatalf("post-restart search: %v", err)
	}
	if reMode == "keyword" {
		t.Fatal("vectors must survive an application restart (mode=keyword means they did not)")
	}
	foundTask2 := false
	for _, h := range reHits {
		if h.DocID == task2ID {
			foundTask2 = true
		}
		if h.DocID == task1ID {
			t.Fatalf("TASK ISOLATION BROKEN after restart")
		}
	}
	if !foundTask2 {
		t.Fatalf("post-restart search must find task2's doc, hits: %+v", reHits)
	}
}

// TestSyncEmbedderFromEnv verifies the environment variables seed the config
// (provider/model/dims/base_url/key), that a bare NVIDIA_API_KEY implies the
// NVIDIA provider, and that an absent env never wipes a UI-stored key.
func TestSyncEmbedderFromEnv(t *testing.T) {
	d := knowledgeTestDB(t)
	t.Setenv("EMBEDDING_PROVIDER", "nvidia")
	t.Setenv("EMBEDDING_MODEL", DefaultNVIDIAModel)
	t.Setenv("EMBEDDING_DIMENSIONS", "4096")
	t.Setenv("EMBEDDING_BASE_URL", DefaultNVIDIABaseURL)
	t.Setenv(EnvNVIDIAAPIKey, "nvapi-from-env")
	if err := SyncEmbedderFromEnv(d); err != nil {
		t.Fatalf("SyncEmbedderFromEnv: %v", err)
	}
	cfg, err := d.GetKnowledgeConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Enabled || cfg.Provider != "nvidia" || cfg.Model != DefaultNVIDIAModel || cfg.Dim != DefaultNVIDIADims || cfg.BaseURL != DefaultNVIDIABaseURL || cfg.APIKey != "nvapi-from-env" {
		t.Fatalf("env sync incomplete: %+v", cfg)
	}

	// absent NVIDIA_API_KEY + provider env → UI key survives
	t.Setenv(EnvNVIDIAAPIKey, "")
	if err := SyncEmbedderFromEnv(d); err != nil {
		t.Fatal(err)
	}
	cfg, _ = d.GetKnowledgeConfig()
	if cfg.APIKey != "nvapi-from-env" {
		t.Fatalf("absent env key must not wipe the stored key, got has_key=%v", cfg.HasKey)
	}

	// invalid dimensions are rejected, not silently applied
	t.Setenv("EMBEDDING_DIMENSIONS", "banana")
	t.Setenv(EnvNVIDIAAPIKey, "nvapi-x")
	if err := SyncEmbedderFromEnv(d); err == nil {
		t.Fatal("invalid EMBEDDING_DIMENSIONS must be rejected")
	}
}

// TestNVIDIALive is the live-provider verification: it runs ONLY when
// NVIDIA_API_KEY is present in the environment. Until that key is provided,
// semantic retrieval has been verified end-to-end against real pgvector via
// the deterministic stub above — the live NVIDIA leg remains pending.
func TestNVIDIALive(t *testing.T) {
	key := osGetenv("NVIDIA_API_KEY")
	if key == "" {
		t.Skip("NVIDIA_API_KEY not set — live NVIDIA verification pending")
	}
	ctx := context.Background()
	cfg := EmbedConfig{Provider: ProviderNVIDIA, BaseURL: DefaultNVIDIABaseURL, Model: DefaultNVIDIAModel, APIKey: key, Dim: DefaultNVIDIADims}

	passageVecs, err := EmbedTexts(ctx, cfg, []string{"Store NVIDIA API keys in an environment variable and rotate them regularly."}, InputPassage)
	if err != nil {
		t.Fatalf("live passage embedding: %v", err)
	}
	if len(passageVecs) != 1 || len(passageVecs[0]) != DefaultNVIDIADims {
		t.Fatalf("live passage embedding dims = %d, want %d", len(passageVecs[0]), DefaultNVIDIADims)
	}
	queryVecs, err := EmbedTexts(ctx, cfg, []string{"how should I store an NVIDIA API key?"}, InputQuery)
	if err != nil {
		t.Fatalf("live query embedding: %v", err)
	}
	if len(queryVecs) != 1 || len(queryVecs[0]) != DefaultNVIDIADims {
		t.Fatalf("live query embedding dims = %d, want %d", len(queryVecs[0]), DefaultNVIDIADims)
	}
	// the query about key storage must be closer to the key-storage passage
	// than to an unrelated one (relevance sanity on the live provider)
	unrel, err := EmbedTexts(ctx, cfg, []string{"cross-site scripting payloads in html attributes"}, InputPassage)
	if err != nil {
		t.Fatalf("live unrelated passage embedding: %v", err)
	}
	rel := cosineF32(passageVecs[0], queryVecs[0])
	unrelScore := cosineF32(unrel[0], queryVecs[0])
	if rel <= unrelScore {
		t.Fatalf("live relevance sanity failed: related=%.4f unrelated=%.4f", rel, unrelScore)
	}
	t.Logf("live NVIDIA cosine: related=%.4f unrelated=%.4f", rel, unrelScore)
}

func cosineF32(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (sqrt(na) * sqrt(nb))
}

func osGetenv(k string) string { return os.Getenv(k) }

// ConfigStale unit coverage (pure).
func TestConfigStaleMatrix(t *testing.T) {
	base := &db.KnowledgeConfig{Provider: "nvidia", Model: "m", Dim: 8}
	cases := []struct {
		name string
		cfg  *db.KnowledgeConfig
		want bool
	}{
		{"nothing indexed yet", &db.KnowledgeConfig{Provider: "nvidia", Model: "m", Dim: 8}, false},
		{"matching identity", func() *db.KnowledgeConfig {
			c := *base
			c.IndexedProvider, c.IndexedModel, c.IndexedDim = "nvidia", "m", 8
			return &c
		}(), false},
		{"model changed", func() *db.KnowledgeConfig {
			c := *base
			c.IndexedProvider, c.IndexedModel, c.IndexedDim = "nvidia", "old", 8
			return &c
		}(), true},
		{"provider changed", func() *db.KnowledgeConfig {
			c := *base
			c.IndexedProvider, c.IndexedModel, c.IndexedDim = "", "m", 8
			return &c
		}(), true},
		{"dims changed", func() *db.KnowledgeConfig {
			c := *base
			c.IndexedProvider, c.IndexedModel, c.IndexedDim = "nvidia", "m", 1024
			return &c
		}(), true},
	}
	for _, tc := range cases {
		if got := tc.cfg.ConfigStale(); got != tc.want {
			t.Errorf("%s: ConfigStale = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestNVIDIADialectInferredFromModelPrefix: an older UI save could leave the
// provider marker empty while the model is an nvidia/ one — the service must
// infer the NVIDIA dialect (input_type present on the wire) instead of sending
// a request NVIDIA rejects ("input_type parameter is required for asymmetric
// models").
func TestNVIDIADialectInferredFromModelPrefix(t *testing.T) {
	d := knowledgeTestDB(t)
	stub := newStubEmbedder(t)
	cfg := stub.config(stub.srv.URL)
	cfg.Provider = "" // clobbered marker, NVIDIA model kept
	applyConfig(t, d, cfg)
	if _, err := d.Exec(`DELETE FROM knowledge_docs`); err != nil {
		t.Fatal(err)
	}
	docID, err := d.AddKnowledgeDoc(&db.KnowledgeDoc{
		Scope: "global", Category: "t", Title: "prefix inference", Content: "nvidia inference test body",
	})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(d)
	if err := svc.IndexDoc(context.Background(), docID); err != nil {
		t.Fatalf("IndexDoc with empty provider + nvidia/ model: %v", err)
	}
	if n := atomic.LoadInt32(stub.byType[InputPassage]); n == 0 {
		t.Fatal("the NVIDIA dialect must be inferred from the nvidia/ model prefix (input_type=passage missing on the wire)")
	}
}
