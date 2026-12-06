# Model Arbitrage (Spot-Market Model & Account Selection)

ATLAS-AGENT supports multiple LLM providers, subscription logins, and multiple accounts per provider. **Model arbitrage** is an opt-in, real-time scorer that picks the cheapest and fastest eligible `(provider, account, model)` route for each agent step and swarm worker while respecting:

- **Quality-tier equivalence classes** — only models you explicitly configure as equivalent for a tier/role are interchangeable.
- **Prompt-cache affinity & hysteresis** — a warm prompt cache is never thrown away for a marginal saving.
- **Quota & rate-limit windows** — respects 429 cooldowns, per-account rate-limit headers (Anthropic, OpenAI, IETF `RateLimit-*`, `Retry-After`, OpenRouter credits, 5h/daily subscription windows), and remaining token/request headroom.
- **Observed latency & error rates** — tracks bounded rolling p50/p95 latency and rolling error rates per `(provider, account, model)`, persisted across restarts.
- **No invented prices** — prices come strictly from `catwalk` / provider metadata. Candidates with unknown pricing never win on price and are only used as fallback when no priced candidate is eligible.

## How It Works

### 1. Market State (`internal/arbitrage`)

For every `(provider, account, model)` route, the market store tracks:

- **Pricing**: Per-1M input, output, cache-read, and cache-write USD rates from provider metadata (or explicit `flat_rate: true` for subscription accounts).
- **Quota & rate limits**: Parsed from HTTP response headers (`anthropic-ratelimit-*`, `x-ratelimit-*`, `ratelimit-*`, `retry-after`, `retry-after-ms`, `x-openrouter-credits-remaining`, `x-codex-primary-used-percent`, etc.) and error payloads (`429`, `RESOURCE_EXHAUSTED`, `insufficient_quota`), plus existing `credentials.Accounts` cooldowns.
- **Rolling telemetry**: Bounded ring buffers of the last 64 latencies (for p50 and p95) and last 64 request outcomes (for rolling error rate and circuit breaking).
- **Per-session cache warmth**: Tracks last request timestamp, cached prompt size, and long-cache prefix size per `(session, provider, account, model)` against the provider's cache TTL (default 5m standard / 1h long breakpoint).

Market telemetry is persisted atomically to `<data-dir>/arbitrage_market.json` (bounded to 256 routes, dropping expired cooldowns on save).

### 2. Scoring & Hysteresis

For each step, `Arbiter.Decide` evaluates candidates in the requested tier:

1. **Hard filters**: Excludes candidates outside the requested tier, lacking required capabilities (image support, context window), in active cooldown, with exhausted quota/credits, or exceeding the error-rate circuit breaker (`max_error_rate`, default 50% over at least 4 samples).
2. **Pricing isolation**: Splits eligible candidates into *priced* (known token rates or `flat_rate: true`) and *unknown-price*. Unknown-price candidates never compete on price; they are only selected if no priced candidate is eligible.
3. **Cache-aware cost**: Computes the expected cost of *this* step given warm cached tokens on each candidate, amortized across `amortize_steps` (default 3) so a cold alternative must pay back its one-time cache re-warm cost.
4. **Composite score**:
   ```
   score = amortized_cost_usd
         + (p95_latency_sec * latency_weight)
         + (error_rate * error_rate_weight)
         + (quota_pressure * quota_pressure_weight)
   ```
5. **Warm-cache hysteresis**: If the session's current route is still eligible and has a warm prompt cache, switching requires the best alternative to improve the score by at least `hysteresis_fraction` (default 15%) **and** save at least `min_savings_usd` per step (default `$0.0005`).
6. **Deterministic & explainable**: Ties break deterministically by total score, expected cost, p50 latency, and route name. Every decision carries a human-readable `Reason` string.

## Configuration

Model arbitrage is **off by default** (`enabled: false`). Turn it on in `atlas.json` (or `atlasrc`) under `options.arbitrage`:

```json
{
  "options": {
    "arbitrage": {
      "enabled": true,
      "hysteresis_fraction": 0.15,
      "min_savings_usd": 0.0005,
      "amortize_steps": 3,
      "latency_weight": 0.0002,
      "error_rate_weight": 0.05,
      "quota_pressure_weight": 0.002,
      "max_error_rate": 0.5,
      "default_cache_ttl_seconds": 300,
      "long_cache_ttl_seconds": 3600,
      "persist_state": true,
      "equivalence_classes": {
        "strong": [
          { "provider": "anthropic", "model": "claude-sonnet-4" },
          { "provider": "openai", "model": "gpt-5" },
          { "provider": "copilot", "model": "claude-sonnet-4", "flat_rate": true }
        ],
        "fast": [
          { "provider": "anthropic", "model": "claude-haiku-4-5" },
          { "provider": "openai", "model": "gpt-5-mini" }
        ]
      }
    }
  }
}
```

### Configuration Fields

| Field | Default | Description |
| --- | --- | --- |
| `enabled` | `false` | Opt-in switch. When `false`, existing router/account-pool behavior is completely unchanged. |
| `equivalence_classes` | `{}` | Map of tier/role name (`strong`, `fast`, `worker`, `verifier`, etc.) to interchangeable `(provider, model, accounts?, flat_rate?)` entries. |
| `hysteresis_fraction` | `0.15` | Minimum relative score improvement (0–1) required to leave a warm prompt cache. |
| `min_savings_usd` | `0.0005` | Minimum per-step USD saving required to break a warm prompt cache. |
| `amortize_steps` | `3` | Number of steps over which to amortize cache re-warming. |
| `latency_weight` | `0.0002` | USD-equivalent penalty per second of observed p95 latency. |
| `error_rate_weight` | `0.05` | USD-equivalent penalty per unit of rolling error rate (0–1). |
| `quota_pressure_weight` | `0.002` | USD-equivalent penalty as a route approaches its quota window limit. |
| `max_error_rate` | `0.50` | Rolling error rate threshold above which a route is circuit-broken. |
| `default_cache_ttl_seconds` | `300` | Standard prompt-cache lifetime in seconds. |
| `long_cache_ttl_seconds` | `3600` | Long cache-breakpoint lifetime in seconds. |
| `persist_state` | `true` | Persist bounded market observations under `<data-dir>/arbitrage_market.json`. |

## Visibility & CLI

### CLI Commands

```bash
# Show observed routes, latency p50/p95, error rates, quota status, and savings
atlas-agent arbitrage status

# Filter by provider or output JSON
atlas-agent arbitrage status --provider anthropic --days 30
atlas-agent arbitrage status --json

# Clear persisted market observations (all or one provider)
atlas-agent arbitrage reset
atlas-agent arbitrage reset --provider openai
```

### Agent Tool

When wired in `coordinator.go`, the read-only `arbitrage_status` tool exposes the same live market snapshot and harnessmetrics savings summary to the agent without leaking credentials or contacting providers.

### Harness Metrics

Arbitrage decisions and switches are recorded to `<data-dir>/harness/events.jsonl` as `arbitrage_decision` and `arbitrage_switch` events, aggregated via `harnessmetrics.ArbitrageSavings`.

## Safety & Limits

- **Never invents prices**: Models with missing catalog pricing (`CostPer1MIn == 0 && CostPer1MOut == 0` and not marked `flat_rate: true`) are excluded from price ranking and only selected as fallback if no priced candidate is eligible.
- **No silent quality downgrades**: Candidates outside the requested `Tier` are excluded.
- **Thought-signature safety**: Providers/models bound by per-model thought signatures (e.g., Gemini/Antigravity mid-turn) remain subject to the existing `signatureBound` guard in `internal/agent/model_router.go`.
- **Bounded disk & memory**: At most 256 routes on disk, 64 latency samples and 64 outcomes per route, and 256 in-memory session cache entries.
- **Credential safety**: CLI and tool outputs never print API keys, OAuth tokens, or raw auth headers.
