package knowledge

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// Service orchestrates ingestion (chunk → embed → store) and retrieval over the
// two-layer knowledge base. It holds only a *db.DB; embedder config is read fresh
// each call so a settings change takes effect without a restart. Scoping is
// enforced in the DB queries themselves: a search with taskID>0 sees global docs
// plus THAT task's docs — never another task's documents.
type Service struct{ pg *db.DB }

func NewService(pg *db.DB) *Service { return &Service{pg: pg} }

const (
	chunkChars   = 700
	chunkOverlap = 80
	embedBatch   = 16 // inputs per /embeddings call (safe across providers)
)

// SemanticReady reports whether vector search can run: pgvector present + embedder
// enabled + a model + a key configured. When false, retrieval uses keyword search.
func (s *Service) SemanticReady() bool {
	if s == nil || s.pg == nil || !s.pg.KnowledgeVectorAvailable() {
		return false
	}
	cfg, err := s.pg.GetKnowledgeConfig()
	if err != nil || cfg == nil {
		return false
	}
	return cfg.Enabled && cfg.Model != "" && strings.TrimSpace(cfg.APIKey) != ""
}

// IndexStale reports whether the configured embedding identity (provider/model/
// dim) differs from what the current chunk set was built with: the existing
// vectors must not be compared against new-model queries, and the index needs
// rebuilding. Nothing indexed yet → not stale.
func (s *Service) IndexStale() bool {
	if s == nil || s.pg == nil {
		return false
	}
	cfg, err := s.pg.GetKnowledgeConfig()
	if err != nil || cfg == nil {
		return false
	}
	return cfg.ConfigStale()
}

// Categories lists knowledge categories visible for the scope (global + task).
func (s *Service) Categories(taskID int64) ([]string, error) {
	return s.pg.ListKnowledgeCategories(taskID)
}

func (s *Service) embedConfig() (EmbedConfig, error) {
	cfg, err := s.pg.GetKnowledgeConfig()
	if err != nil {
		return EmbedConfig{}, err
	}
	provider := cfg.Provider
	// Safety net: models published under the nvidia/ org (build.nvidia.com) all
	// speak the NVIDIA dialect (input_type/modality/truncate). An older UI save
	// that predates the provider field could leave the marker empty — infer it
	// from the model prefix instead of sending a request NVIDIA will reject.
	if provider == "" && strings.HasPrefix(strings.ToLower(cfg.Model), "nvidia/") {
		provider = ProviderNVIDIA
	}
	return EmbedConfig{Provider: provider, BaseURL: cfg.BaseURL, Model: cfg.Model, APIKey: cfg.APIKey, Dim: cfg.Dim}, nil
}

// IndexDoc chunks + embeds a document and stores its chunks (embedding input
// type: passage — the same text will be retrieved by differently-embedded
// queries). No-op when semantic search isn't ready (keyword mode reads doc
// content directly, no chunks needed).
func (s *Service) IndexDoc(ctx context.Context, docID int64) error {
	if !s.SemanticReady() {
		return nil
	}
	doc, err := s.pg.GetKnowledgeDoc(docID)
	if err != nil || doc == nil {
		return err
	}
	chunks := ChunkText(doc.Content, chunkChars, chunkOverlap)
	if len(chunks) == 0 {
		cfg, _ := s.embedConfig()
		return s.pg.ReplaceKnowledgeChunks(docID, cfg.Provider, cfg.Model, cfg.Dim, nil) // clear + mark indexed
	}
	cfg, err := s.embedConfig()
	if err != nil {
		return err
	}
	inputs := make([]string, len(chunks))
	for i, c := range chunks {
		inputs[i] = embedInput(doc.Category, doc.Title, c)
	}
	vecs := make([][]float32, 0, len(inputs))
	for i := 0; i < len(inputs); i += embedBatch {
		j := i + embedBatch
		if j > len(inputs) {
			j = len(inputs)
		}
		part, err := EmbedTexts(ctx, cfg, inputs[i:j], InputPassage)
		if err != nil {
			return err
		}
		vecs = append(vecs, part...)
	}
	ins := make([]db.KnowledgeChunkInsert, len(chunks))
	for i := range chunks {
		ins[i] = db.KnowledgeChunkInsert{Index: i, Content: chunks[i], Embedding: vecs[i]}
	}
	return s.pg.ReplaceKnowledgeChunks(docID, cfg.Provider, cfg.Model, cfg.Dim, ins)
}

// Search retrieves the top-k relevant chunks/docs for a query across global + the
// given task. Retrieval is HYBRID where semantic is ready: semantic hits (cosine,
// ordered by similarity) are merged with keyword hits not already covered, so a
// doc that scores poorly on the embedding but matches the literal terms still
// surfaces. Returns the hits and the mode used ("semantic+keyword" | "semantic" |
// "keyword"). Task isolation lives in the SQL scope clauses, never in the client.
func (s *Service) Search(ctx context.Context, query string, taskID int64, topK int) ([]db.KnowledgeHit, string, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, "keyword", nil
	}
	if topK <= 0 {
		topK = 5
	}
	if s.SemanticReady() {
		cfg, err := s.embedConfig()
		if err == nil {
			vecs, verr := EmbedTexts(ctx, cfg, []string{query}, InputQuery)
			if verr != nil {
				warnSemanticFailure("query embedding", verr)
			} else if len(vecs) == 1 {
				hits, serr := s.pg.SearchKnowledgeVector(vecs[0], cfg.Provider, cfg.Model, taskID, topK)
				if serr != nil {
					warnSemanticFailure("vector search", serr)
				} else if len(hits) > 0 {
					// Hybrid: append keyword matches not already covered by the
					// semantic results (a literal-terms hit can beat a semantic
					// neighbor for exact identifiers, CVE ids, error strings).
					seen := map[int64]bool{}
					for _, h := range hits {
						seen[h.DocID] = true
					}
					if kw, kerr := s.pg.SearchKnowledgeKeyword(query, taskID, topK); kerr == nil {
						merged := hits
						for _, h := range kw {
							if !seen[h.DocID] {
								merged = append(merged, h)
								seen[h.DocID] = true
							}
						}
						if len(merged) > len(hits) {
							if len(merged) > topK {
								merged = merged[:topK]
							}
							return merged, "semantic+keyword", nil
						}
					}
					return hits, "semantic", nil
				}
				// semantic answered but empty (nothing indexed or no match): fall
				// through to keyword so exact-term matches still surface.
			}
		} else {
			warnSemanticFailure("config load", err)
		}
		// semantic failures are logged (never silent) and degrade to keyword here
	}
	hits, err := s.pg.SearchKnowledgeKeyword(query, taskID, topK)
	return hits, "keyword", err
}

// SearchAndLog runs Search and records a retrieval-log row (used by agent tools).
func (s *Service) SearchAndLog(ctx context.Context, query string, taskID int64, topK int, agentKey string) ([]db.KnowledgeHit, string, error) {
	hits, mode, err := s.Search(ctx, query, taskID, topK)
	if err == nil {
		scope := "global"
		if taskID > 0 {
			scope = "global+task"
		}
		ids := make([]int64, 0, len(hits))
		for _, h := range hits {
			ids = append(ids, h.DocID)
		}
		s.pg.AddKnowledgeRetrievalLog(taskID, agentKey, query, scope, mode, topK, len(hits), ids)
	}
	return hits, mode, err
}

// Reindex re-embeds every document (after an embedder/model change). Requires
// semantic search to be ready, and records the new index state on success so
// staleness detection has something accurate to compare against.
func (s *Service) Reindex(ctx context.Context) (int, error) {
	if !s.SemanticReady() {
		return 0, fmt.Errorf("semantic retrieval not ready: needs pgvector + an enabled embedder + model + api_key")
	}
	cfg, err := s.embedConfig()
	if err != nil {
		return 0, err
	}
	if err := s.pg.ClearKnowledgeChunks(); err != nil {
		return 0, err
	}
	docs, err := s.pg.ListKnowledgeDocs("", 0) // all docs
	if err != nil {
		return 0, err
	}
	n := 0
	for _, doc := range docs {
		if err := s.IndexDoc(ctx, doc.ID); err != nil {
			return n, fmt.Errorf("document #%d(%s) indexing failed: %w", doc.ID, doc.Title, err)
		}
		n++
	}
	if err := s.pg.UpdateKnowledgeIndexState(cfg.Provider, cfg.Model, cfg.Dim); err != nil {
		return n, err
	}
	return n, nil
}

// ReindexIfNeeded rebuilds the index ONLY when the configured embedding
// identity changed since the last full index (provider/model/dim mismatch) —
// no-op (no API spend) when the configuration is unchanged. Safe to call at
// startup and after config saves.
func (s *Service) ReindexIfNeeded(ctx context.Context) (int, error) {
	if !s.SemanticReady() || !s.IndexStale() {
		return 0, nil
	}
	cfg, _ := s.pg.GetKnowledgeConfig()
	log.Printf("[knowledge] embedding identity changed (%s/%s/%d -> %s/%s/%d) — rebuilding the semantic index",
		cfg.IndexedProvider, cfg.IndexedModel, cfg.IndexedDim, cfg.Provider, cfg.Model, cfg.Dim)
	return s.Reindex(ctx)
}

// TestEmbedder verifies the configured embedder by embedding a probe string as
// a query. Returns the vector dimension actually returned (compared by the
// caller against the configured expectation).
func (s *Service) TestEmbedder(ctx context.Context) (int, error) {
	cfg, err := s.embedConfig()
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return 0, fmt.Errorf("api_key not configured")
	}
	vecs, err := EmbedTexts(ctx, cfg, []string{"知识库连通性测试 knowledge base connectivity test"}, InputQuery)
	if err != nil {
		return 0, err
	}
	if len(vecs) != 1 || len(vecs[0]) == 0 {
		return 0, fmt.Errorf("embedder returned an empty vector")
	}
	return len(vecs[0]), nil
}
