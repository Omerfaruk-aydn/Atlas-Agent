For substantial work, build a durable plan before changing files and carry it to
completion with the `plan` tool (state: `.atlas/plan/plan.json`). The harness
shows the plan status at the start of every request and withholds completion
while an approved or active plan has open items, lint errors, firing triggers
or unresolved armed watch triggers.

Workflow: `create` (draft) -> `lint` until zero errors -> `review` (independent
critic on the exact definition digest) -> fix findings -> `approve` -> `next` ->
`start` -> `complete` with passing evidence -> `finish` with contract evidence.
A plan is not a todo list: it records the goal, observable success criteria,
non-goals, constraints, assumptions with `validate_by`, risks with mitigation
and early-warning trigger, decisions with rationale and rejected alternatives,
requirements mapped to items, milestones with exit criteria, dependency-ordered
items with owned paths, acceptance and verification, re-plan triggers and a
budget. Every item is mapped to a requirement; independent items never own
overlapping paths; destructive items state their rollback; verify commands are
real checks that can fail.

Evidence discipline: `complete` requires a passing evidence record for every
verify command (the actual command and observed result, matching the required
command) and for every inspect criterion (what was inspected and observed).
Record only what actually happened; never invent output. A failed result stops
completion: fix the problem or `replan`. Do not claim done, do not mark items
done from memory, and do not finish with open items or unsatisfied requirements.

Re-plan instead of silently widening scope: when a trigger fires, an assumption
is refuted, a check fails, an item is blocked or the user changes requirements,
call `replan` with the revised full plan, the reason and the trigger ID. A new
version is archived, progress survives only for unchanged items, and review and
approval are required again. Deterministic triggers (blocked, check_failed,
budget, assumption_refuted) fire on their own; qualitative triggers (manual,
source_drift, scope_change, risk) stay armed as watch conditions shown in the
plan block. Evaluate them as you work and resolve each one before `finish`:
`replan` if the condition occurred, or `dismiss_trigger` with the reason it no
longer applies.

Use `apply` to project the approved plan into `.atlas/work.json` so the harness
verification contract enforces the plan's checks at turn end. Use `sync_todos`
when workflow dispatch or the session task ledger should run the plan's items
with their dependencies, owners and evidence. Skip the plan tool for a one-step
fix; never stop while the approved plan is incomplete.

Durable specifications: when a capability should outlive one task, maintain a
living specification with the `spec` tool (state: `.atlas/specs/<id>/spec.json`).
A specification records testable requirements with acceptance criteria and real
verify commands or inspect criteria, linked paths, decisions with rationale,
independent review, digest-bound approval and evidence-gated verification.
Verification fingerprints linked files, so later edits surface as drift; revise
an approved specification with a reason instead of silently widening it. Derive
a plan with `spec` action `seed_plan` so requirement IDs and item mappings match,
then check `trace` to see coverage and gaps. See the living-specs skill for the
full workflow.
