-- RedDragon knowledge base (Phase 2D, ported from AntiFox, AGPL-3.0):
-- two-layer RAG — a global security-knowledge library plus per-task material.
-- The pgvector semantic layer (knowledge_chunks) is created best-effort at
-- boot (ensureKnowledgeVectorSchema) because CREATE EXTENSION vector needs a
-- superuser-provisioned image; without it everything degrades to keyword
-- search over these tables.

CREATE TABLE IF NOT EXISTS knowledge_docs (
    id         BIGSERIAL PRIMARY KEY,
    scope      TEXT   NOT NULL DEFAULT 'global',           -- global | task
    task_id    BIGINT REFERENCES tasks(id) ON DELETE CASCADE,
    category   TEXT   NOT NULL DEFAULT '',
    title      TEXT   NOT NULL DEFAULT '',
    content    TEXT   NOT NULL DEFAULT '',
    source     TEXT   NOT NULL DEFAULT 'manual',           -- manual | upload | migrated
    file_name  TEXT   NOT NULL DEFAULT '',
    bytes      BIGINT NOT NULL DEFAULT 0,
    indexed    BOOLEAN NOT NULL DEFAULT false,             -- vector chunks generated
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_knowledge_docs_scope ON knowledge_docs(scope);
CREATE INDEX IF NOT EXISTS idx_knowledge_docs_task ON knowledge_docs(task_id);
CREATE INDEX IF NOT EXISTS idx_knowledge_docs_cat ON knowledge_docs(category);

-- Retrieval audit: who (agent) searched what, in which scope/mode, and what
-- matched. Provides provenance for every knowledge snippet that reached an
-- agent's context (strict user/engagement separation is scope+task_id).
CREATE TABLE IF NOT EXISTS knowledge_retrieval_logs (
    id         BIGSERIAL PRIMARY KEY,
    task_id    BIGINT,
    agent_key  TEXT   NOT NULL DEFAULT '',
    query      TEXT   NOT NULL DEFAULT '',
    scope      TEXT   NOT NULL DEFAULT '',
    mode       TEXT   NOT NULL DEFAULT '',                 -- semantic | keyword
    top_k      INT    NOT NULL DEFAULT 0,
    hits       INT    NOT NULL DEFAULT 0,
    doc_ids    BIGINT[] NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_knowledge_logs_created ON knowledge_retrieval_logs(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_knowledge_logs_task ON knowledge_retrieval_logs(task_id);

-- Embedder config (singleton): OpenAI-compatible embeddings endpoint.
-- api_key is never serialized back to the UI.
CREATE TABLE IF NOT EXISTS knowledge_config (
    id         INT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    enabled    BOOLEAN NOT NULL DEFAULT false,             -- off = keyword search only
    base_url   TEXT NOT NULL DEFAULT 'https://open.bigmodel.cn/api/paas/v4',
    model      TEXT NOT NULL DEFAULT 'embedding-3',
    api_key    TEXT NOT NULL DEFAULT '',
    dim        INT  NOT NULL DEFAULT 1024,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO knowledge_config (id) VALUES (1) ON CONFLICT (id) DO NOTHING;
