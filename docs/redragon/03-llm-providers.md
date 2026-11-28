# RedDragon — LLM Provider Compatibility & Diagnostics

## 1. Supported providers

RedDragon speaks four wire formats (from the norma SDK, wired in `agent/provider.go`):

| Format | Typical endpoint | Auth | Notes |
|---|---|---|---|
| `anthropic` | `https://api.anthropic.com` (base WITHOUT `/v1`; `/v1/messages` is appended) | `x-api-key` + `anthropic-version` | Anthropic and Anthropic-compatible third parties |
| `openai` | `https://api.openai.com/v1` (base WITH `/v1`; `/chat/completions` is appended) | `Bearer` | OpenAI and any OpenAI-compatible gateway |
| `openai-responses` | same base as `openai` (base WITH `/v1`; `/responses` is appended) | `Bearer` | OpenAI Responses API |
| `ollama` | `http://127.0.0.1:11434/v1` (a bare host gets `/v1` appended automatically) | keyless (placeholder bearer) | local/LAN Ollama; never inherits cloud keys |

Custom API gateways / self-hosted endpoints / OpenRouter / DeepSeek / Zhipu / vLLM / LM Studio /
LiteLLM etc. all work through the `openai` (or `anthropic`) format with a custom **Base URL**.
Optional per-profile extras: custom **session header** (name = header, value = per-session id —
for sticky-routing gateways like opencode zen), custom **User-Agent**, rate limits (RPS/RPM),
context window, thinking type / reasoning effort, streaming mode, max tokens (+ field-name
override), retry overrides, proxy (http/https/socks5, per profile), price fields for the
cost ledger.

Env path (before the UI is configured): `ARTEX_LLM_PROVIDER`, `ARTEX_LLM_MODEL`,
`ARTEX_LLM_BASE_URL`, `ARTEX_LLM_PROXY`, `ANTHROPIC_API_KEY` / `OPENAI_API_KEY`,
`ARTEX_LLM_STREAM`. Provider config precedence and key-sealing are unchanged from ARTEX.

## 2. Base URL conventions (and the fixed `/models` 404)

The historical bug: the OpenAI-format branches of model discovery built a single candidate URL
with no `/v1` normalization, so a gateway base of `https://gw.example.com` probed
`gw.example.com/models` and the gateway's `404 No route for GET /models` surfaced as a hard
"Failed to load models" error.

RedDragon behavior:

- **Chat** URL construction is unchanged (base + endpoint path), so existing profiles behave
  identically. The OpenAI convention holds: base ends in `/v1`. A pasted full endpoint URL is
  tolerated (suffix stripped).
- **Discovery** (`POST /api/llm/models`, the refresh button next to the model field) is
  provider-aware and multi-candidate:
  - bare host (`https://gw.example.com`) → tries `{host}/v1/models` **then** `{host}/models`;
  - `/v1`-suffixed or custom-path base → the literal `{base}/models` first (custom paths are
    respected), then `{host}/v1/models` as a last resort;
  - a pasted `/chat/completions` or `/responses` endpoint is stripped first;
  - ollama and anthropic branches keep their existing candidate logic (and now also carry
    diagnostics).
- **Outcomes are distinguished**:
  - a model list → `{ok:true, models:[...]}` (cached 10 minutes per provider/base/key
    fingerprint/proxy; the refresh button sends `refresh:true` to bypass);
  - every candidate answered 404/405 → `{ok:true, models:[], unavailable:true, warning,…}`:
    the UI shows an amber hint to enter the model id manually — **never a hard error**;
  - any 401/403 → `{ok:false, error:"authentication failed…", attempts:[...]}`;
  - other statuses / transport errors → `{ok:false, error, attempts}` with the last detail.
- **Discovery is optional by design**: startup never calls it, saving a profile never requires
  it, and a provider without a model-list route works fine with a manually typed model id.

## 3. Provider diagnostics

**Connection test** (`POST /api/llm/test`, the profile editor's Test button) performs a real
1-turn completion ("ping" → "OK") using the profile's exact send/receive mode, thinking params,
session header and User-Agent, so "test passes but conversations fail" cannot happen. The
response now carries **per-HTTP-attempt wire diagnostics** (`attempts: [{status, body}]`) —
captured from the transport via `agent.TestConnectionDiagnostics` — and the UI shows them on
failure: an auth rejection (401), a wrong path (404) and an unreachable host (status 0) are
visibly different failures. Attempts are also logged server-side (`[llm-test]`).

**Model discovery** responses carry `attempts: [{url, status, detail}]` — exactly which
candidate URL was tried and what came back.

**Egress probe** (`POST /api/tasks/egress-test`) echoes the host's public IP direct and through
the configured global egress proxy, so an operator can see which route target traffic takes.

## 4. Failover and health (unchanged ARTEX behavior)

Ordered profile chains with failover/rotation (`llmpool.Pool`), a persisted circuit-breaker
registry (1min/5min/30min ladder; 401/402/403/404 trip hard), usage metering to `llm_usage`
with cost rollups, wire capture (`llmrec`), and safe-window stream retries. A chat-path 404 is
failover-eligible; with correct discovery URLs this only fires when the endpoint itself is wrong.

## 5. Testing

Coverage added in `server/llm_models_test.go` (candidate construction matrix, /v1-first and
literal-fallback probing, unrouted/auth/transport classification, cache key isolation) and
`server/llm_ollama_test.go` (existing). The `unavailable` outcome, per-probe diagnostics and the
UI hint are exercised through `pgListModels` classification helpers; the connection-test
diagnostics ride the existing `TestConnection` path.
