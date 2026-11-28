# RedDragon — Architecture Assessment (Phase 1)

Status: reconnaissance complete. No upstream repositories were modified; all work happens in this
integration branch (`reddragon-integration`).

## 1. Source baselines (recorded)

| Project | Tag | Commit | License |
|---|---|---|---|
| ARTEX (primary) | v0.6.0-153 (main) | `d0ad632d69890aaa2a9fdc1773fff48075c708ba` | AGPL-3.0 |
| AntiFox (secondary) | v2.0.3-1 (main) | `070f798bf590667bc2a0a13c687dd87d8a4413bf` | AGPL-3.0 |

Both AGPL-3.0 → code reuse is license-compatible provided attribution is preserved. AntiFox's README
declares it a fork of ARTEX v0.1.1 and thanks the upstream author; that provenance note is preserved
in RedDragon's README (Phase 6). AntiFox additionally states its own usage policy (personal study /
local validation only) — RedDragon inherits ARTEX's authorization-first security model (target gate,
scope controls) instead of AntiFox's policy-in-README-only stance, which satisfies the Phase Eight
requirement not to remove or bypass upstream restrictions: nothing restrictive is bypassed; the
authorization machinery is *strengthened*.

## 2. Architecture verdict

AntiFox is a fork of ARTEX v0.1.1 that has since diverged slowly; ARTEX v0.6.0+ is the newer,
substantially more advanced codebase. Shared lineage means the same package names (`agent`, `db`,
`guard`, `intercept`, `llmpool`, `mcphttp`, `traffic`, `server`, `report`, `enrich`, `skills`) exist
in both, with ARTEX versions equal or superior everywhere except the feature areas below.

ARTEX core (preserve, never regress):

- **Single Go binary + Postgres**: ~230-route API on :8787, embedded go-mitmproxy traffic recorder
  on :8788, statically exported Next.js UI embedded into the binary.
- **Agent SDK**: `github.com/BaaRai/Norma` (`agentcore`/`harness`/`llm`/`tool`/`transcript`), wired
  in `agent/provider.go` (formats: anthropic, openai, openai-responses, ollama-sentinel).
- **Dual-graph**: asset graph (companies→domains/IPs/ports/sites) + exploration graph
  (goal/intent/fact/digest nodes) with intent-claim protocol, TTL heartbeats, cold-graph digest
  compaction, hierarchical task→intent token/turn budgets, coverage ledger, retester agent.
- **Security stack**: guard hooks → DB intercept rules (allow/deny/ask + LLM judge + human approval
  queue) → per-host target gate (DNS-resolved pins, block rules, exemptions, redirect/argv gating)
  → egress governor (noise profiles, per-host rate limits) → untrusted-output boundary; secrets
  AES-256-GCM at rest; login rate limiting.
- **Evidence pipeline**: full HTTP capture (file tree + SQLite index) → content-addressed evidence
  blobs → transactional finding↔traffic bindings with optimistic evidence versioning.
- **LLM resilience**: profile chains with failover/rotation, circuit breaker registry persisted to
  DB, usage metering with cost rollups, wire-level capture (`llmrec`).

AntiFox's `engine/` package is the *older sibling* of ARTEX's norma SDK — **do not port**. AntiFox's
`guard`, `intercept`, `enrich`, `mcphttp`, `llmpool` are all behind ARTEX — **do not port**.

## 3. Feature comparison and classification

Legend for AntiFox capability classification (per Phase One): A = already better in ARTEX (reject),
B = missing in ARTEX (port), C = partially implemented in ARTEX (improve), D = incompatible
(reimplement natively), E = redundant (discard), F = licensing concern.

| # | Feature | ARTEX v0.6.0 | AntiFox v2.0.3 | Class | RedDragon action |
|---|---|---|---|---|---|
| 1 | Agent orchestration (dual-graph, planner/worker, budgets) | dual-graph, cold-graph digests, claim protocol, budgets, retester, coverage ledger | single-loop engine SDK (v0.1.1 lineage) | A | Keep ARTEX |
| 2 | Security controls (target gate, intercept, guard) | target gate + intercept rules + LLM judge + approvals | destructive-regex guard only, RoE scope removed | A | Keep ARTEX |
| 3 | Traffic capture & evidence | MITM + SQLite index + content-addressed evidence store + versioned bindings | MITM + simpler finding_traffic links | A | Keep ARTEX |
| 4 | LLM pool / failover / breaker | `llmpool` + persisted breaker + usage ledger | similar, stringly-typed status parsing | A | Keep ARTEX |
| 5 | MCP clients | Streamable HTTP + legacy SSE + tool cache | Streamable HTTP only | A | Keep ARTEX |
| 6 | Enrichment of assets | DNS + HTTP probe via dnsx, cooldown pool | same (older) | A | Keep ARTEX |
| 7 | Login limiting | `server/login_limit.go` + tests | `server/loginlimiter.go` | E | Discard (redundant) |
| 8 | **DOCX reporting** | Markdown only | full DOCX pipeline (Go assembly → embedded python-docx renderer), TOC, page numbers, CVSS chapter, 3 locales, org settings, templates, report list | B | **Port report/ + pybuilder + report store + management UI** |
| 9 | **Structured exploitation documentation** | findings have Evidence markdown + PoE levels + interactive traffic binding | verbatim `Reproduction` (entry point, prerequisites, numbered steps with exact HTTP req/resp, per-step evidence screenshots, provenance) | C | **Port Reproduction model + evidence screenshots; integrate with ARTEX evidence/traffic_refs** |
| 10 | **Vulnerability enrichment (CVSS/CWE-style metadata)** | verification status, confidence rationale, dedup at agent level | `finding_enrichment` overlay (AI title/description/risk/remediation/CVSS score+vector+metrics), confirm-triggers-enrich, human override wins | C | **Port enrichment overlay; add CWE/OWASP fields natively; never upgrade verification from LLM output** |
| 11 | **Knowledge base / RAG** | none | pgvector semantic search + keyword fallback, global+task scope, retrieval logs, model-tagged chunks, agent tools | B | **Port knowledge/ + db layer + agent tools** |
| 12 | **Model discovery / provider compatibility** | single-candidate OpenAI discovery, no /v1 normalization → the known `/models` 404 bug | no discovery at all (manual model + real completion test) | C | **Fix natively: provider-aware discovery, /v1 normalization, graceful degradation, diagnostics** (Phase 2E, critical) |
| 13 | Provider diagnostics | TestConnection logs attempts to server log only | real 1-turn completion test | C | Expose per-step diagnostics in `POST /api/llm/test` response + UI |
| 14 | **Egress proxy** | egress governor = throttling only; LLM proxy env | global upstream proxy for target traffic + per-task egress (global/direct/proxy) | C | Add global upstream proxy + per-task egress selection natively (scope-safe) |
| 15 | **RBAC / multi-user** | single-admin JWT | 38-permission catalog, 4 system roles, custom roles, token_version revocation, sliding refresh, host-exec admin gate | C | Port RBAC data layer + enforcement + UI (spec: MEDIUM, keep simple defaults) |
| 16 | **Audit log** | none | `audit_logs` table + endpoint + events | B | Port (trivial, immediately useful) |
| 17 | **Skills library** | 10 skills | +22 methodology skills (sqli/xss/ssrf/idor/xxe/...) incl. api-recon scripts | B | Port AntiFox-only skills |
| 18 | Finding back-fill extraction | none (agents record during runs) | retroactive LLM extraction from transcripts | B | Port if time allows (LOW priority) |
| 19 | MCP/skill usage stats panels | tool_usage/skill_usage tables exist | mcp_stats + skill_stats counters | E | Discard (near-redundant) |
| 20 | Self-update (apply/rollback) | check-only | full apply/rollback with exit-75 supervisor | E | Discard for v1 (RCE channel, out of scope) |
| 21 | 3-locale reporting i18n | none | zh-CN/zh-TW/en-US report output | B | Port inside the reporting feature |
| 22 | Report-role LLM profile (stronger model for reports) | per-agent model bindings exist | dedicated report-role profile | C | Map onto ARTEX per-agent binding model |

No licensing/usage restriction blocks items 8–17, 21–22 (AGPL-compatible, attribution preserved).

## 4. The `/models` 404 root cause (verified in source)

1. UI refresh button → `POST /api/llm/models` (`web/src/app/(main)/system/llm/page.tsx:381-399`,
   toast at :392 prints `Failed to load models: …`).
2. Handler `pgListModels` (`server/server_mgmt.go:2163`), OpenAI branch at `:2230-2238` builds
   exactly **one** candidate: `{base − "/chat/completions" − "/responses"}/models` — no `/v1`
   handling. A base URL of `https://gw.example.com` (what most gateways advertise) yields
   `gw.example.com/models` → gateway answers 404 `No route for GET /models`.
3. The norma SDK does plain concatenation (`BaseURL + "/chat/completions"`), so chat *works* when
   the operator configures base-with-`/v1`, but discovery still fails for base-without-`/v1`
   (and vice versa) because the two URL builders disagree.
4. Anthropic branch already has a 3-candidate fallback (`:2259-2267`); Ollama branch already
   normalizes `/v1` (`:2246-2249`) — the OpenAI branch never received the equivalent fix.
5. Discovery is **not** a hard prerequisite (startup never calls `/models`; model entry is
   free-text), but a 404 is surfaced as a blocking raw error with no "enter manually" guidance.

Fix plan (Phase 2E): shared `normalizeOpenAIBaseURL` in `agent/provider.go` used by chat config,
env config, discovery and endpoint matching; multi-candidate discovery for openai/openai-responses;
distinct "discovery unavailable" soft outcome with manual-entry guidance; provider connection test
that reports which step failed (URL/network/auth/discovery/chat-completion); tests for all branches.

## 5. Integration order

1. **2E (critical)** provider/model-discovery fixes + diagnostics + tests — no new deps.
2. **2A reporting** port report pipeline (retarget AI calls to norma), report store/management,
   DOCX branding = RedDragon.
3. **2B exploitation documentation** port Reproduction + per-step evidence upload, integrate with
   ARTEX evidence versioning and traffic bindings.
4. **2C enrichment** port enrichment overlay; add CWE/OWASP natively; strict facts-vs-interpretation
   separation (enrichment never changes `verification_status`).
5. **2D knowledge** port pgvector RAG (graceful without extension), agent tools, retrieval logs.
6. **2F egress** global upstream proxy + per-task egress selection, scope-gate preserved.
7. **2G RBAC + audit** port data layer + enforcement (fail-open valve, admin gate for host exec) + UI.
8. **Skills** port AntiFox-only methodology skills.
9. **Phase 6 branding** RedDragon identity (user-visible strings, report identity, README; no import
   path/module/DB identifier renames).
10. Regression: `go build/vet/test ./...`, frontend `tsc --noEmit`, security checks.

## 6. Environment notes

- Go 1.26.10; baseline `go build ./...` passes at `d0ad632`.
- Python 3.14.7 present, `python-docx` NOT installed → install for DOCX tests; pipeline degrades to
  Markdown without it (by design).
- No local Postgres; Docker available → `docker-compose.yml` postgres service for DB-backed tests.
- Node 26 for frontend typecheck/build.
