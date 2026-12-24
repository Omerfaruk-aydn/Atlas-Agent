# Phase-based model routing

Phase routing maps the stage of work — exploration, planning, implementation,
verification or review — to its own model and reasoning effort through
`model_roles` entries of the same names:

```json
{
  "options": {
    "model_roles": {
      "exploration":    {"provider": "anthropic", "model": "claude-haiku-4-5", "reasoning_effort": "low"},
      "planning":       {"provider": "anthropic", "model": "claude-sonnet-4-5", "reasoning_effort": "medium"},
      "implementation": {"provider": "anthropic", "model": "claude-sonnet-4-5"},
      "verification":   {"provider": "openai", "model": "gpt-5.2-codex", "reasoning_effort": "high"},
      "review":         {"provider": "openai", "model": "gpt-5.2", "reasoning_effort": "high"}
    }
  }
}
```

An explicit `phase_routing.enabled=false` disables the policy while leaving
the role entries untouched. Without any of those five roles, phase routing is
inactive and the historical single-model / fast-strong router behavior is
unchanged.

## Phase inference

`modelrouter.ClassifyPhase` is deterministic and reads the latest completed
step's tool calls (falling back to the prompt wording on the first step):

- implementation tools (`edit`, `write`, `multiedit`, `replace_symbol`,
  `rename_symbol`, …) → `implementation`
- verification tools (`bash`, `test_run`, `lint_run`, `verify`, `job_output`,
  …) → `verification`
- review / planning / exploration tools map to their phases
- prompt keywords (English and Turkish) classify the opening step

A failed tool call or failing test/build output is an **urgent** signal: it
waives dwell and oscillation guards (cost accounting still applies).

## Transition policy

Prompt caches are per model, so switching models re-reads the context
uncached; switching only reasoning effort on the same model keeps the cache.
For each step the router compares staying on the current model with moving
to the phase role model over an expected horizon `h` of remaining steps in
the phase:

```
saving        = h * (stepCost(current) - stepCost(candidate))
cachePenalty  = uncachedTokens * max(0, max(candidate.cacheWrite, candidate.in) - candidate.cacheRead)
                * (1.25 when crossing providers)
latencyPenalty= (h * (latency(candidate) - latency(current)) + crossProviderLatency) * dollarPerMS
netBenefit    = saving + qualityValue(phase) - cachePenalty - latencyPenalty
switch iff netBenefit > hysteresis   (and dwell / switch budget / oscillation guards pass)
```

- `stepCost` prices the context at the cache-read rate (falling back to
  input) plus expected output tokens at the output rate.
- Latency comes from the model config or an exponential moving average the
  router learns from completed steps (`ObserveLatency`).
- `qualityValue(phase)` is the USD-equivalent value per step of running the
  phase on its configured role model. Defaults: exploration 0, planning
  $0.02, implementation $0.03, verification $0.04, review $0.04. An explicit
  value in `phase_routing.phase_value_usd` overrides a default; explicit `0`
  disables the bonus for that phase.
- Unknown prices trust the configured role (the policy cannot prove a switch
  is wasteful), still respecting window, dwell and budget.
- `min_dwell_steps` (default 2) keeps a short phase from bouncing the cache;
  a new turn may enter its phase model immediately.
- `max_switches_per_turn` (default 6) bounds churn.
- Switching the same model pair back and forth inside `oscillation_window`
  (default 6) past `oscillation_limit` (default 3) raises the required net
  benefit, and a switch never proceeds when the candidate context window is
  too small.
- Signature-bound providers (Gemini, Antigravity) never switch models
  mid-turn, because thought signatures bind to the producing model and
  thought settings.
- A phase decision owns the step's model: the fast/strong router is skipped
  for that step, and `RoutePhase` clears any routed override.

## Configuration (`options.phase_routing`)

| Field | Default | Purpose |
| --- | --- | --- |
| `enabled` | `true` | Turn the phase policy off while keeping roles |
| `min_dwell_steps` | 2 | Minimum steps between two switches |
| `max_switches_per_turn` | 6 | Switch budget per turn |
| `default_horizon_steps` | 3 | Expected remaining steps when no per-phase value is set |
| `horizon_steps` | `{}` | Per-phase expected remaining steps |
| `expected_output_tokens` | 800 | Output size priced per step |
| `latency_usd_per_ms` | 0.000002 | Dollar value of one millisecond of latency |
| `cross_provider_latency_ms` | 1500 | One-off first-step cross-provider latency |
| `cross_provider_cache_scale` | 1.25 | Multiplier on cache priming across providers |
| `phase_value_usd` | built-in | Per-phase quality value per step |
| `hysteresis_usd` | 0 | Minimum net benefit to switch |
| `oscillation_window` | 6 | Steps counted for reversal detection |
| `oscillation_limit` | 3 | Same-pair switches before a larger margin is required |

## Observability

Every decision records a `phase_route` trace event (name = phase, outcome
`switch`/`keep`, reason, metadata with from/to model configs, horizon,
saving, cache penalty, latency penalty, quality value, net benefit, switch
count, cross-provider flag) and switch decisions also record `model_stage`
in the harness event log. `atlas stats harness` prints a phase summary
(decisions, switches, switch rate, estimated saving/cache/latency/net and
decisions per phase/model). The improvement loop proposes tuning
`phase_routing` when traces show excessive switch churn or negative net
benefit.

## Tests

- `internal/modelrouter/phase_test.go` covers classification, dwell, cache
  amortization, warm cache, latency penalty, effort-only switches, urgent
  dwell waiver, oscillation guard, switch budget, learned latency, context
  window and config keys.
- `internal/agent/phase_routing_test.go` covers step-path integration,
  cache-aware hold/switch, trace metadata, and clearing a fast-router
  override on switch.
- `internal/harnessmetrics/phase_stats_test.go` covers trace metrics.
