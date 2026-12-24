# Closed-loop improvement: trace → corpus → bench → learned methods

The improvement loop turns real session evidence into measurable proposals
without ever changing configuration on its own:

```
turn trace / run ledger
        │  gate + phase + turn metrics, completion verdicts, requirement rows
        ▼
failure corpus  ──►  improvement plan (review-only proposals)
        │                       │
        │ export / mine         │ evidence cases, gate metrics, A/B history
        ▼                       ▼
hard bench tasks  ──►  A/B bench (baseline vs candidate config)
        │                       │
        │ proposal + verdict    ▼
        └──────────► improvement-runs.jsonl history
                                │
completion outcome ──► learned-method standing (auto outcomes)
```

## 1. Capture

- **Failure corpus**: evaluator/contract/product failures are saved as before.
  The completion gate now also saves one case per request when the aggregate
  decision ends a turn without continuation (`completion_incomplete`,
  `completion_unverified`, …), including spec drift and requirement gaps as
  findings. A per-request `corpusSaved` guard prevents duplicate cases.
- **Trace metrics**: phase decisions (`phase_route`), turn lifecycle, gate
  outcomes and tokens/cost are retained in the bounded trace history.
- **Run ledger**: full step/verdict/requirement history for replay.

## 2. Propose

`harnessmetrics.BuildImprovementPlan(cases, traces, runs, now)` combines:

- recurring failure clusters (`ProposeImprovements`) into prompt/rule/tool
  hint proposals with evidence case IDs;
- gates that ran enough times without changing an outcome
  (`AblationCandidates`) into `gate_ablation` candidates with
  `harness.disabled_gates` guidance;
- phase routing churn/negative net benefit into a `phase_routing` tuning
  proposal with exact metrics;
- gates with unverified/failed/fail-open outcomes into review proposals;
- prior A/B runs (`improvement-runs.jsonl`) as history evidence.

Every proposal carries `ab_required: true` and `auto_apply: false`.

CLI: `atlas eval corpus suggest` prints the plan JSON.

## 3. Measure

`atlas eval improve` mines the hardest corpus cases into red-at-start bench
tasks, runs baseline and candidate config on the suite with repeats, writes
the proposal with confidence intervals and warnings, and records the verdict
in `<data>/harness/improvement-runs.jsonl` when the data directory is
available (`--data-dir` or an existing project `.atlas`). Nothing is applied.

## 4. Learn

Learned methods are offered to each task through the delivery context
(`OfferMethods` records the exposure once per task). At the end of a turn
the completion gate automatically records one outcome per offered method:

- **complete**: records a success after `validateMethodSuccess` proves every
  user requirement is verified/delivered and the current aggregate
  completion decision is complete with matching task-service fingerprint;
- **final withheld/incomplete/unverified**: records a failure (a mid-request
  continuation does not record a failure).

`MethodStanding` then promotes a method only after at least three distinct
tasks with a 75% success rate, and unreliable methods stop being offered.
Harness events (`rule_reuse_succeeded` / `rule_reuse_failed`, source
`learned_method_auto`) make the loop observable.

## Tests

- `internal/harnessmetrics/improvement_plan_test.go` — plan assembly,
  ablation/phase/gate proposals, run history round trip.
- `internal/agent/completion_feedback_test.go` — completion failure corpus
  capture once per request.
- `internal/engineering/method_outcomes_test.go` — automatic offered-method
  outcomes, idempotency and success validation.
- Existing `eval improve` / corpus tests remain green.
