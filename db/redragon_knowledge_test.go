package db

// RedDragon knowledge-base data-layer tests (Phase 2D). The test container
// usually has no pgvector, so semantic search degrades to keyword mode —
// exactly the behavior the port must preserve.

import (
	"testing"
)

func TestKnowledgeDocsAndKeywordSearch(t *testing.T) {
	d := redragonTestDB(t)

	id, err := d.AddKnowledgeDoc(&KnowledgeDoc{
		Scope: "global", Category: "vuln-patterns", Title: "Auth bypass via default creds",
		Content: "Many appliance login endpoints accept admin:admin or vendor defaults. Always try documented default credentials before brute force.",
	})
	if err != nil {
		t.Fatalf("AddKnowledgeDoc: %v", err)
	}
	taskID := int64(0) // task-scoped doc: no real task row → stays global-only; keep keyword assertions on global
	if _, err := d.AddKnowledgeDoc(&KnowledgeDoc{
		Scope: "global", Category: "scopes", Title: "Engagement rules example",
		Content: "Only *.example.com is in scope; rate limit to 5 rps.",
	}); err != nil {
		t.Fatalf("AddKnowledgeDoc 2: %v", err)
	}

	// Keyword search (the no-pgvector fallback) must hit both docs by title content.
	hits, err := d.SearchKnowledgeKeyword("default credentials", taskID, 5)
	if err != nil {
		t.Fatalf("SearchKnowledgeKeyword: %v", err)
	}
	if len(hits) != 1 || hits[0].DocID != id {
		t.Fatalf("keyword search hits = %+v, want the auth-bypass doc", hits)
	}
	if hits[0].Scope != "global" {
		t.Fatalf("hit scope = %q", hits[0].Scope)
	}

	hits, err = d.SearchKnowledgeKeyword("nonexistent-token-xyz", taskID, 5)
	if err != nil || len(hits) != 0 {
		t.Fatalf("no-match search: hits=%d err=%v", len(hits), err)
	}

	// Categories + doc counts
	cats, err := d.ListKnowledgeCategories(0)
	if err != nil || len(cats) != 2 {
		t.Fatalf("ListKnowledgeCategories: %v %v", cats, err)
	}
	g, tk, err := d.KnowledgeDocCount()
	if err != nil || g != 2 || tk != 0 {
		t.Fatalf("KnowledgeDocCount: %d %d %v", g, tk, err)
	}

	// Retrieval log round-trip (best-effort write, must be readable)
	d.AddKnowledgeRetrievalLog(0, "worker", "default credentials", "global", "keyword", 5, 1, []int64{id})
	logs, err := d.ListKnowledgeRetrievalLogs(10)
	if err != nil || len(logs) == 0 || logs[0].Query != "default credentials" {
		t.Fatalf("ListKnowledgeRetrievalLogs: %+v err=%v", logs, err)
	}

	// Embedder config singleton: defaults, save with key-keep semantics
	cfg, err := d.GetKnowledgeConfig()
	if err != nil || cfg.BaseURL == "" {
		t.Fatalf("GetKnowledgeConfig: %+v err=%v", cfg, err)
	}
	if err := d.SaveKnowledgeConfig(true, "https://emb.example/v1", "test-embed", "", 768); err != nil {
		t.Fatalf("SaveKnowledgeConfig: %v", err)
	}
	cfg, _ = d.GetKnowledgeConfig()
	if cfg.BaseURL != "https://emb.example/v1" || cfg.Model != "test-embed" || cfg.Dim != 768 || cfg.HasKey {
		t.Fatalf("config after save (no key): %+v", cfg)
	}
	if err := d.SaveKnowledgeConfig(true, "", "", "sk-secret", 0); err != nil {
		t.Fatalf("SaveKnowledgeConfig with key: %v", err)
	}
	cfg, _ = d.GetKnowledgeConfig()
	if !cfg.HasKey || cfg.APIKey != "sk-secret" {
		t.Fatalf("key not stored: %+v", cfg)
	}
	// Saving without a key must KEEP the stored key.
	if err := d.SaveKnowledgeConfig(false, "https://x.example", "m2", "", 512); err != nil {
		t.Fatalf("SaveKnowledgeConfig keep-key: %v", err)
	}
	cfg, _ = d.GetKnowledgeConfig()
	if !cfg.HasKey || cfg.APIKey != "sk-secret" {
		t.Fatal("blank-key save wiped the stored key")
	}

	if err := d.DeleteKnowledgeDoc(id); err != nil {
		t.Fatalf("DeleteKnowledgeDoc: %v", err)
	}
}
