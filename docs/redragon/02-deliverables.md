# RedDragon — Integration Deliverables (Phase 5/7)

Source baselines and license posture: see [01-architecture-assessment.md](01-architecture-assessment.md).
All work is on branch `reddragon-integration`; upstream repositories were never modified.

## 1. Feature comparison: ARTEX vs AntiFox vs RedDragon

| Feature | ARTEX v0.6.0 | AntiFox v2.0.3 | RedDragon |
|---|---|---|---|
| Agent orchestration | dual-graph (asset+exploration), cold-graph digests, intent-claim protocol, hierarchical budgets, retester, coverage ledger | single-loop engine SDK (v0.1.1 lineage) | **ARTEX (unchanged)** |
| Autonomous reconnaissance | nmap/nuclei/httpx/ffuf/bbot deterministic ingestion, ScopeSentry sync, api-recon skill | older subset | **ARTEX (unchanged)** |
| Vulnerability verification | retester agent, verification status + counterevidence + confidence rationale, PoE levels | none | **ARTEX (unchanged)** |
| Evidence collection | MITM capture → SQLite index → content-addressed evidence blobs → versioned finding bindings | MITM + simpler links | **ARTEX (unchanged)** |
| Exploitation documentation | Evidence markdown + PoE | verbatim structured `reproduction` (entry point, prerequisites, exact HTTP steps, provenance) + per-step evidence screenshots | **AntiFox's model, ported natively** (findings.reproduction JSONB + report_finding schema + per-step evidence) |
| Reporting | Markdown quick-view only | DOCX pipeline (python-docx), TOC/page numbers/CVSS/3 locales, org settings, templates | **AntiFox pipeline ported** + ARTEX grounding (findings table, reporter profile binding) + RedDragon redaction patterns |
| CVSS enrichment | none | AI CVSS score/vector/metrics + human override | **AntiFox ported** + DOUBLE PRECISION storage fix + verification status never touched by AI |
| Knowledge base | none | pgvector two-layer RAG + keyword fallback + retrieval logs | **AntiFox ported** + task-id scoping over ARTEX tasks + ARTEX tool wiring |
| LLM routing | llmpool failover chains + breaker + usage ledger + session headers | similar (older) | **ARTEX (unchanged)** |
| Model discovery | single-candidate OpenAI discovery → the `/models` 404 bug | none (manual only) | **Improved natively**: multi-candidate provider-aware discovery, graceful unavailable outcome, per-probe diagnostics, TTL cache |
| Provider compatibility | openai/openai-responses/anthropic/ollama, session headers, retry layers | same lineage, no discovery | **ARTEX + improved discovery/diagnostics** |
| Proxy support | egress governor (throttling) + global MITM upstream proxy | global + per-task egress | **ARTEX + per-task egress override + route probe** |
| RBAC | single-admin JWT only | 38-permission catalog, 4 roles, token_version revocation | **AntiFox ported**, legacy single-admin login preserved verbatim |
| Security controls | target gate + intercept rules + LLM judge + approvals + untrusted-output boundary | destructive-regex guard only | **ARTEX (unchanged) + admin-only host-exec gate** |
| Audit | per-task guard ring only | platform audit log | **AntiFox audit ported** + hooks on login/user/role/task-delete/finding-delete |

## 2. Integrated AntiFox features

1. **DOCX reporting pipeline** — `report/` package + embedded `pybuilder/report_builder.py`;
   org settings, named templates, generated-report register, logo upload; 3 locales;
   markdown-zip fallback when python-docx is absent. AI layer: prose-only, grounded in the
   finding's own recorded material, skeleton fallback on every failure; internal scratch paths
   redacted from client deliverables (now matches the `reddragon` data-dir family too).
2. **Structured exploitation documentation** — `reproduction` JSONB on findings; `report_finding`
   tool gains the optional structured record (verbatim request/response steps, provenance);
   persisted atomically in `RecordFindingTx`; one-time schema retrofit for existing DBs;
   per-step evidence screenshots with hardened upload (content sniff, decode, re-encode,
   bomb guard, nosniff serving); auto-captions from the recorded step text.
3. **Finding enrichment** — `finding_enrichment` overlay (keyed by findings.id), AI analysis
   endpoint with dedup/polling, confirm-triggers-enrich hook in `patchFinding`, human
   partial-preserve edits, severity override honored at report time.
4. **Knowledge base / RAG** — `knowledge/` service + db layer + `search_knowledge` /
   `list_knowledge_categories` agent tools wired into worker+planner; pgvector semantic layer
   created best-effort (keyword fallback without it); model-tagged chunks; retrieval audit logs;
   System→Knowledge admin page.
5. **RBAC + audit** — catalog/roles/users/token_version revocation; enforcement adapted to
   ARTEX's routes (fail-open valve, admin bypass, admin-only host-exec); legacy login preserved;
   platform audit log with hooks.
6. **Per-task egress** — tasks.egress override + egress route probe endpoint.
7. **Skills library** — 22 methodology skills (invisible by default per ARTEX policy).
8. **Editable report-generation skill** — seeded from Go defaults, user edits survive restarts.

## 3. Rejected AntiFox features (with reasons)

| Feature | Reason |
|---|---|
| `engine/` agent SDK | ARTEX's `norma` SDK is its evolved successor; porting would regress orchestration |
| `guard`, `intercept`, `enrich`, `mcphttp`, `llmpool`, `loginlimiter` | ARTEX versions are equal or superior (supersets) |
| `selfupdate/` (apply/rollback) | out of scope for v1; an auto-update channel is an RCE surface; ARTEX's check-only banner retained |
| `finding_traffic` auto-link (`traffic.ResolveSteps`) | conflicts with ARTEX's interactive, role-tagged `bind_finding_traffic` + evidence-version model; ARTEX's flow is stronger |
| `mcp_stats`/`skill_stats` counters | near-redundant with ARTEX's tool_usage/skill_usage |
| AntiFox i18n framework for the web UI | ARTEX UI is English-only; report-level 3-locale output was ported instead |
| AntiFox's RoE-removal stance | RedDragon keeps ARTEX's authorization machinery (target gate etc.) — strengthening, not bypassing, upstream restrictions |

## 4. Preserved ARTEX capabilities (regression-tested)

Dual-graph orchestration, planner/worker/main-agent loop, cold-graph compaction, budgets,
coverage ledger, retester, intercept rules + approvals + LLM judge, target gate, egress governor,
noise profiles, traffic capture + evidence store, llmpool failover + breaker, llmrec usage ledger,
MCP (Streamable HTTP + SSE), custom tools, skills CRUD, scheduler/triggers, conversations,
side questions, notifications, ScopeSentry sync, workspace, archives. All green in `go test ./...`
(db-backed) — see §7.

## 5. Improved ARTEX capabilities (native work)

1. Provider-aware model discovery + diagnostics (Phase 2E) — fixes the reported
   "Failed to load models: API returned 404 / No route for GET /models".
2. Report-role LLM resolution through ARTEX's per-agent binding (reporter agent).
3. Findings DTO carries `reproduction`; `SetFindingReproduction` JSON validation.
4. Per-task egress; egress route probe.
5. Migration test expectations extended for migrations 0005-0008.

## 6. Database migrations

Numbered, checksummed, applied once in order by `db.Open` (`schema_migrations`):

| Version | File | Content | Destructive? |
|---|---|---|---|
| 0005 | 0005_redragon_reporting.sql | findings.reproduction JSONB; finding_enrichment (FK→findings, CASCADE); finding_evidence (FK→findings, CASCADE); report_settings; reports; report_templates | No — additive only; existing rows untouched |
| 0006 | 0006_redragon_knowledge.sql | knowledge_docs (FK→tasks CASCADE); knowledge_retrieval_logs; knowledge_config singleton | No |
| 0007 | 0007_redragon_task_egress.sql | tasks.egress TEXT DEFAULT '' | No |
| 0008 | 0008_redragon_rbac_audit.sql | rbac_* tables; audit_logs | No (ARTEX's legacy login keeps working; bootstrap copies the settings password into the builtin admin) |

`knowledge_chunks` (pgvector) is created best-effort at boot by
`ensureKnowledgeVectorSchema` — `CREATE EXTENSION vector` needs a pgvector-enabled Postgres
image (`pgvector/pgvector:pg16`, wired into docker-compose.yml). Without it the knowledge base
degrades to keyword search and startup never fails.

ARTEX configurations stay compatible: `ARTEX_*` env names, `config.json`, saved LLM profiles
(keys re-sealed; nothing overwritten), agent prompt edits, skill visibility and intercept rules
all carry over untouched.

## 7. Test results

Filled from the final `go test ./...` run (Go 1.26.10, PostgreSQL 16 via Docker, python-docx via
project venv): see the commit history and `docs/redragon/03-test-results.md` for the full log.
Frontend: `tsc --noEmit` clean; static export build verified in CI-equivalent command.

## 8. Performance

Measured on the dev machine (archlinux, Go 1.26.10, Docker PG16):

- Build time: unchanged (new packages compile in the same dependency graph).
- Startup: +1 best-effort knowledge-vector probe and 1 RBAC catalog upsert pass per boot
  (single-digit milliseconds on the test DB; zero when pgvector is absent).
- Per-request: RBAC enforcement adds one `ResolveRBACAccess` query for named-user tokens only;
  legacy tokens take the pre-existing path untouched.
- Model discovery: cached 10 min per (provider, base, key fingerprint, proxy); refresh bypasses.
- DOCX generation: skeleton path ~1s wall (python subprocess); AI narrative adds LLM latency
  (bounded, concurrent, fallback-protected).
- Memory: in-memory additions are bounded maps (model-list cache capped at 128 entries;
  report/enrich job maps per task/finding, dropped on restart).

## 9. Known limitations

1. **RBAC admin UI**: user/role management is API-complete (`/api/rbac/*`) but has no web page
   yet (the spec flagged complexity; single-admin deployments don't need it).
2. **Per-task egress** applies at agent construction: a running intent keeps its route;
   `direct` mode trades capture for egress isolation (documented in the UI copy).
3. **Knowledge semantic layer** needs a pgvector-enabled Postgres image; keyword fallback works
   everywhere.
4. **DOCX rendering** needs python3 + python-docx at runtime (Dockerfile note below); otherwise
   the markdown-zip fallback is produced.
5. **Report locale**: persisted enrichment is reused for zh-CN only; zh-TW/en-US regenerate
   prose per finding (inherited behavior, documented).
6. AntiFox's automatic step↔traffic matching (`traffic.ResolveSteps`) was intentionally not
   ported; use ARTEX's interactive traffic binding (reproduction steps link via evidence instead).

## 10. Outstanding issues

- None blocking known. `go vet ./...` clean; `gofmt` clean; frontend `tsc --noEmit` clean.
