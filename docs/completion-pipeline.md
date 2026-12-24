# Unified completion pipeline

`sessionAgent.evaluateTurn` is an ordered pipeline of named stages. Every
stage returns an `evaluatorDecision` and whether the pipeline stops; a pure
runner (`runCompletionStages`) executes the stages, records a uniform report
and short-circuits at the first stop. The aggregate decision
(`decideTurnCompletion`) is the final gate, and the persisted
`engineering.CompletionCheckpoint` carries both the decision and the stage
report (`stages`) plus the requirement spine (`spine`).

## Stage order

1. `workers` — uncollected background workers from the orchestrator.
2. `swarm_completion` — swarm final verification.
3. `change_detection` — stops with the zero decision when no files changed,
   no check failed and no project snapshot error exists. A stopped turn that
   changed nothing records the stage as `skipped` (`no_changes_for_gate`).
4. `deterministic_checks` — configured completion commands, new lint errors,
   changed-file secret scan, open issues, victory audit.
5. `diff_guard` — weakened checks / leftovers (skipped when nothing changed).
6. `contract` — verification contract with red/green probes and
   alternatives; unresolved contract failures enter the failure corpus.
7. `product` — product verification for web/UI work; unresolved product
   failures enter the failure corpus.
8. `red_green` — red-to-green evidence obligations.
9. `mutation` — changed-line mutation check when enabled.
10. `contract_review` — contract-driven review after quality gates.
11. `evaluator` — independent reviewer with the requirement checklist,
    structured verdict contract and one repair attempt; or checklist
    confirmation + waived review when no reviewer is configured.

## Uniform stage report

Each report entry is `{name, outcome, reason, duration_ms}` with outcome
`pass`, `send_back`, `unresolved`, `unverified`, `skipped` or `failed`.
The report is:

- attached to the returned decision (`evaluatorDecision.Stages`),
- written into `CompletionCheckpoint.Stages` when the decision is persisted,
- recorded as a `stages` map in the run ledger verdict event,
- visible in `atlas session ledger` replay.

## Aggregate decision

`decideCompletion` is a pure function over `unifiedInput` (requirements,
contract gaps, open findings, review status, unknown effects, pause/blocker,
spine rows and spine gaps). Priority:

1. `blocked` — explicit blocker, user pause, unobserved mutation effects,
   or failed/blocked requirements.
2. `incomplete` — unstarted requirements, open findings, required checks
   missing/stale/failing, failed review, or spine gaps (drift, requirement
   traceability, reviewer missing/partial requirement verdict).
3. `unverified` — applied work without current evidence, or a required review
   that could not produce a verdict.
4. `complete` — every requirement verified, review passed or waived, no
   open gap.

The decision is bound to the source fingerprint, task-service fingerprint,
workflow record fingerprint, control-board revision and work contract
fingerprint. `engineering.Store.CompletionStatus` re-checks that binding
after restart; stale evidence becomes `unverified`.

## Tests

- `completion_stage_test.go` covers runner ordering, skipping, short-circuit,
  outcome vocabulary and report binding.
- Existing completion tests (`completion_persistence_test.go`,
  `completion_binding_test.go`, evaluator tests) verify the observable
  behavior of each stage is preserved.
- `spec_spine_test.go` verifies spine gaps and reviewer requirement verdicts
  withhold completion.
