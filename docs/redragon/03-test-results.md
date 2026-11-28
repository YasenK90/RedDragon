# RedDragon — Test Results (Phase 5)

Environment: Go 1.26.10 (linux/amd64), PostgreSQL 16 via Docker, python-docx via a project venv,
Node 26 / Next.js static export. Commands mirror `.github/workflows/ci.yml`.

## Commands run

```bash
go build ./...                          # clean
go vet ./...                            # clean
gofmt -l .                              # clean
go test -p 1 -timeout 50m ./...         # full serial suite (CI parity), fresh databases
go test -race -p 1 ./agent ./cmd/artex ./config ./db ./evidence ./guard \
      ./intercept ./llmpool ./llmrec ./mcphttp ./notify ./server ./sidequestion ./traffic
(cd web && npx tsc --noEmit)            # frontend typecheck
(cd web && NEXT_EXPORT=1 npx next build)  # static export build (embedded UI)
```

## Results (final run, fresh databases)

| Suite | Result |
|---|---|
| `go test -p 1 -timeout 50m ./...` (full serial, CI parity) | **15/16 packages ok**; `server` fails only `TestClaimHeartbeatRenewsThenCancelsOnTakeover` + `TestClaimLostEndsGateWait` |
| `go test -race -p 1` (CI's 14-package selection) | **13/14 ok, 0 data races**; same two server tests |
| `go build ./...` / `go vet ./...` / `gofmt -l` | clean |
| `tsc --noEmit` + `NEXT_EXPORT=1 next build` | clean; all routes prerendered incl. the new pages |

**Pre-existing flakiness, verified on the pristine baseline**: the two claim-takeover tests
(`claim_heartbeat_test.go` / `target_gate_flag_test.go`, "could not take the claim over:
reclaimed=0") fail identically on an unmodified `d0ad632` checkout with a fresh database on this
machine (they pass in isolation in the RedDragon tree — the takeover timing window is
environment-sensitive). Not a RedDragon regression; unchanged ARTEX code.

| Area | Tests | Covers |
|---|---|---|
| `server/llm_models_test.go` | 9 | Phase 2E: candidate URL matrix, /v1-first + literal-fallback probing, unrouted/auth/transport classification, cache-key isolation |
| `report/` | 8+ | Phase 2A: reproduction rendering (zh/en), skill seed round-trips, DOCX end-to-end through the embedded python renderer |
| `db/redragon_report_test.go` | 4 | Phases 2B/2C: reproduction round-trip + clearing + JSON validation, enrichment overlay + partial-preserve patches, evidence CRUD + ordering + counts, report settings/reports/templates round-trips |
| `db/redragon_knowledge_test.go` | 1 | Phase 2D: docs, keyword search, categories, delta counts, retrieval logs, embedder config incl. blank-key-keeps-stored-key |
| `db/redragon_egress_test.go` | 1 | Phase 2F: egress round-trip, clear-to-global, value validation |
| `server/rbac_test.go` | 1 | Phase 2G: legacy login preserved, admin migration, viewer permission matrix, host-exec admin gate, token_version revocation, audit records |
| `db/migrate_test.go` | 3 | migrations 0001–0008 apply in order with checksums recorded |
| everything else | unchanged ARTEX suites | regression coverage for the preserved features |

## Incidents found and fixed during the run (documented honestly)

1. **Migration 0005**: `NOT NULL DEFAULT NULL` is contradictory → column made nullable.
   Caught by `TestFindingReproductionRoundTrip`.
2. **CVSS REAL (float32)** mangled scores (`8.1 → 8.100000381469727`) → `DOUBLE PRECISION`.
   Caught by `TestFindingEnrichmentOverlay`.
3. **GetFinding** could not scan a NULL reproduction into `json.RawMessage` → nullable scan
   wrapper. Caught by the same round-trip test.
4. **tasks INSERT with `NULLIF($13,'')`** wrote NULL into the NOT NULL `egress` column and broke
   every task-creating fixture → binds `opts.Egress` directly. Caught by the agent suite.
5. **`sAudit` nil-deref** on minimal test servers (no data source) → nil-safe. Caught by
   `TestLoginRateLimitReturns429WithRetryAfter`.
6. **`TestHealthHidesVersionWithoutToken`** expected the old service identity → updated to the
   RedDragon-branded `reddragon`.
7. **Route collision**: `GET /api/audit` already exists (ARTEX's per-task guard ring) → the
   platform audit trail moved to `GET /api/audit-logs`.
8. Two timing-sensitive claim-takeover tests failed once under full-suite load and pass in
   isolation (unchanged ARTEX tests; not a regression).

## Frontend

- `tsc --noEmit`: clean.
- `NEXT_EXPORT=1 next build`: all routes prerendered, including the new `/system/knowledge` and
  `/system/reports` pages.
