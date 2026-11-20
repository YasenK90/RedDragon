package knowledge

// Live end-to-end verification against a DEPLOYED database with a real
// embedding provider configured in its knowledge_config (the NVIDIA key lives
// in the deployment's own settings row — this test never prints it). Gated on
// REDDRAGON_LIVE_DEPLOYED_DSN so CI/plain test runs never touch production
// data; add a real doc, index it live, search it live, verify the semantic
// hit, then remove the doc.

import (
	"context"
	"os"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestLiveDeployedE2E(t *testing.T) {
	dsn := os.Getenv("REDDRAGON_LIVE_DEPLOYED_DSN")
	if dsn == "" {
		t.Skip("REDDRAGON_LIVE_DEPLOYED_DSN not set — skipped (deployment data must not be touched by plain runs)")
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Fatalf("open deployed db: %v", err)
	}
	defer d.Close()

	svc := NewService(d)
	if !svc.SemanticReady() {
		t.Fatalf("semantic not ready on the deployment: pgvector=%v", d.KnowledgeVectorAvailable())
	}
	cfg, _ := d.GetKnowledgeConfig()
	t.Logf("deployment embedder: provider=%s model=%s dims=%d", cfg.Provider, cfg.Model, cfg.Dim)

	// probe dimension against the live provider BEFORE writing anything
	dim, err := svc.TestEmbedder(context.Background())
	if err != nil {
		t.Fatalf("live TestEmbedder: %v", err)
	}
	t.Logf("live probe dimension: %d (configured %d)", dim, cfg.Dim)
	if dim != cfg.Dim {
		t.Fatalf("provider returned dim %d, config expects %d", dim, cfg.Dim)
	}

	// add a probe doc, index it live (passage), search it live (query)
	docID, err := d.AddKnowledgeDoc(&db.KnowledgeDoc{
		Scope:    "global",
		Category: "deployment-selftest",
		Title:    "RedDragon semantic self-test (safe to delete)",
		Content:  "This document exists only to verify live semantic retrieval. The quick brown fox jumps over the lazy dog while emitting a distinctive truffle shuffle signal at noon.",
	})
	if err != nil {
		t.Fatalf("AddKnowledgeDoc: %v", err)
	}
	defer func() {
		_, _ = d.Exec(`DELETE FROM knowledge_docs WHERE id=$1`, docID)
	}()

	if err := svc.IndexDoc(context.Background(), docID); err != nil {
		t.Fatalf("live IndexDoc: %v", err)
	}

	hits, mode, err := svc.SearchAndLog(context.Background(), "truffle shuffle signal at noon", 0, 5, "deployment-selftest")
	if err != nil {
		t.Fatalf("live Search: %v", err)
	}
	t.Logf("live search mode=%s hits=%d", mode, len(hits))
	if len(hits) == 0 {
		t.Fatal("live semantic search returned no hits")
	}
	if mode == "keyword" {
		t.Fatal("expected semantic mode from the live provider, got keyword-only")
	}
	if hits[0].DocID != docID {
		t.Fatalf("live semantic top hit = doc %d, want the probe doc %d", hits[0].DocID, docID)
	}
	t.Logf("LIVE END-TO-END SEMANTIC SEARCH SUCCEEDED: top hit score=%.4f provider=%s model=%s",
		hits[0].Score, cfg.Provider, cfg.Model)

	// the retrieval log must have recorded the query (provenance preserved)
	var logged int
	if err := d.QueryRow(`SELECT count(*) FROM knowledge_retrieval_logs WHERE agent_key='deployment-selftest'`).Scan(&logged); err != nil {
		t.Fatal(err)
	}
	if logged == 0 {
		t.Fatal("retrieval log must record the live search")
	}

}
