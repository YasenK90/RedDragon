-- RedDragon NVIDIA embedding provider (model-aware indexing): chunks record
-- WHICH provider+model+dims produced them so vectors from incompatible
-- embedding models are never compared (retrieval filters on both provider and
-- model), and the config row carries an index-state snapshot (what the current
-- chunks were built with) so staleness is detectable without scanning chunks.
--
-- knowledge_chunks is created best-effort AFTER migrations (it needs the
-- pgvector extension, which a deployment may lack), so the ALTERs below run
-- only when the table already exists; fresh installs get the column from
-- ensureKnowledgeVectorSchema's CREATE TABLE instead.
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = 'knowledge_chunks') THEN
        ALTER TABLE knowledge_chunks ADD COLUMN IF NOT EXISTS embed_provider TEXT NOT NULL DEFAULT '';
        CREATE INDEX IF NOT EXISTS idx_knowledge_chunks_model_provider ON knowledge_chunks(embed_provider, embed_model);
    END IF;
END $$;

ALTER TABLE knowledge_config ADD COLUMN IF NOT EXISTS provider TEXT NOT NULL DEFAULT '';
-- Index-state snapshot: what the CURRENT chunk set was built with ("" = nothing indexed yet).
ALTER TABLE knowledge_config ADD COLUMN IF NOT EXISTS indexed_provider TEXT NOT NULL DEFAULT '';
ALTER TABLE knowledge_config ADD COLUMN IF NOT EXISTS indexed_model  TEXT NOT NULL DEFAULT '';
ALTER TABLE knowledge_config ADD COLUMN IF NOT EXISTS indexed_dim    INT   NOT NULL DEFAULT 0;
