-- RedDragon reporting integration (ported from AntiFox, AGPL-3.0; adapted to
-- ARTEX's findings-table model): structured exploitation documentation (the
-- verbatim reproduction the worker records in-situ at report_finding time),
-- per-finding AI/human enrichment overlay, per-finding evidence screenshots,
-- and the report-management stores (org settings, generated reports, named
-- templates). Enrichment/evidence key on findings.id (ARTEX's canonical
-- finding store); AntiFox keyed them on exploration node ids.

-- Structured reproduction recorded in-situ by report_finding (entry point,
-- prerequisites, verbatim request/response steps, provenance). NULL = the
-- finding predates the feature or the worker recorded none; the report then
-- falls back to the Evidence markdown.
ALTER TABLE findings ADD COLUMN IF NOT EXISTS reproduction JSONB;

-- AI-generated / human-edited structured vuln data overlay. The finding row is
-- never mutated. severity here is a human override (empty = use the finding's);
-- source: ai | manual.
CREATE TABLE IF NOT EXISTS finding_enrichment (
    finding_id   BIGINT PRIMARY KEY REFERENCES findings(id) ON DELETE CASCADE,
    name         TEXT NOT NULL DEFAULT '',   -- polished vulnerability name
    target       TEXT NOT NULL DEFAULT '',   -- affected host / URL
    module       TEXT NOT NULL DEFAULT '',
    severity     TEXT NOT NULL DEFAULT '',   -- human override (empty = follow the finding)
    status       TEXT NOT NULL DEFAULT 'open', -- open|confirmed|fixed|false_positive|ignored
    cvss_score   DOUBLE PRECISION NOT NULL DEFAULT 0,
    cvss_vector  TEXT NOT NULL DEFAULT '',
    cvss_metrics JSONB NOT NULL DEFAULT '{}'::jsonb,
    description  JSONB NOT NULL DEFAULT '[]'::jsonb, -- string[]
    test_process JSONB NOT NULL DEFAULT '[]'::jsonb, -- [{type,content}]
    risk_analysis JSONB NOT NULL DEFAULT '[]'::jsonb, -- string[]
    remediation  JSONB NOT NULL DEFAULT '[]'::jsonb, -- string[]
    source       TEXT NOT NULL DEFAULT 'ai',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_finding_enrichment_status ON finding_enrichment(status);

-- Evidence screenshots per finding; files live under
-- dataDir/report_assets/evidence/<finding_id>/. step_index ties a screenshot to
-- a reproduction step (0 = overview/unassigned) so reports interleave them.
CREATE TABLE IF NOT EXISTS finding_evidence (
    id          BIGSERIAL PRIMARY KEY,
    finding_id  BIGINT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
    filename    TEXT NOT NULL,                -- filename under report_assets/evidence/<finding_id>/
    caption     TEXT NOT NULL DEFAULT '',     -- figure caption
    step_index  INT NOT NULL DEFAULT 0,       -- reproduction step number (0 = overview)
    sort_order  INT NOT NULL DEFAULT 0,       -- display order
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_finding_evidence_finding ON finding_evidence(finding_id);

-- Org-level report settings (singleton) — cover metadata defaults.
CREATE TABLE IF NOT EXISTS report_settings (
    id              INT PRIMARY KEY DEFAULT 1,
    company_name    TEXT NOT NULL DEFAULT '',   -- report issuer
    company_name_en TEXT NOT NULL DEFAULT '',
    logo_path       TEXT NOT NULL DEFAULT '',   -- relative under dataDir
    personnel_json  JSONB NOT NULL DEFAULT '[]'::jsonb, -- [{name,role,contact}]
    cvss_version    TEXT NOT NULL DEFAULT '3.1',
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT report_settings_singleton CHECK (id = 1)
);

-- Generated-report register (deliverable list on the management page).
CREATE TABLE IF NOT EXISTS reports (
    id         BIGSERIAL PRIMARY KEY,
    task_id    TEXT,
    task_desc  TEXT NOT NULL DEFAULT '',
    filename   TEXT NOT NULL DEFAULT '',
    path       TEXT NOT NULL DEFAULT '',
    size       BIGINT NOT NULL DEFAULT 0,
    company    TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_reports_created ON reports(created_at DESC);

-- Named report templates: reusable "issuer / logo / personnel / CVSS / locale"
-- presets. The skeleton (methodology/checklist/tools/standards) is provided by
-- the editable report-generation skill per locale; templates do not store it.
CREATE TABLE IF NOT EXISTS report_templates (
    id              BIGSERIAL PRIMARY KEY,
    name            TEXT NOT NULL DEFAULT '',
    company_name    TEXT NOT NULL DEFAULT '',
    company_name_en TEXT NOT NULL DEFAULT '',
    logo_path       TEXT NOT NULL DEFAULT '',
    personnel_json  JSONB NOT NULL DEFAULT '[]'::jsonb,
    cvss_version    TEXT NOT NULL DEFAULT '3.1',
    locale          TEXT NOT NULL DEFAULT 'zh-CN',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
