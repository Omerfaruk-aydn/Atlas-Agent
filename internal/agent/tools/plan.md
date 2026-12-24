Persistent, evidence-backed plan for substantial work. One versioned plan per
project under `.atlas/plan/plan.json` (with a rendered `plan.md` view and
archived `history/` versions). The plan survives compaction, model switches and
new sessions, and the harness shows its status at the start of every request and
withholds completion while an approved plan has open items.

Use it for multi-step features, migrations, refactors, risky changes and any
task where the user should see the approach before work changes files. Skip it
for a one-step fix. A strong plan is concrete enough that another engineer can
execute it without re-deriving your reasoning.

Plan quality (checked by `lint`, which blocks review, approval and finishing):
- Goal: one observable sentence. Success: observable conditions. Non-goals:
  what is explicitly out of scope. Constraints: binding limits.
- Assumptions: beliefs the request did not settle, each with `validate_by`
  (how it will be confirmed or falsified) and low/medium/high confidence.
- Risks: each with a mitigation and an observable early-warning trigger.
- Decisions: each with choice, rationale and rejected alternatives.
- Requirements: every user requirement mapped to item IDs; every item must be
  mapped to at least one requirement.
- Milestones: at least one, each with exit criteria.
- Items: stable ID, imperative title, milestone, owner_role, depends_on,
  owned_paths (literal project-relative paths), acceptance criteria that are
  specific enough to judge done, at least one verify command (exits 0 when
  done) or inspect criterion, estimate S/M/L, risk level. Destructive items
  must state how to roll back. Independent items cannot own the same path.
- Verify commands must be real checks: no dev servers/watchers that never
  exit, no prose sentences. Contract-level `verify` lists commands that must
  exit 0 before the plan can finish.
- Re-plan triggers name the conditions that send work back to planning.
  Deterministic kinds (blocked, check_failed, budget, assumption_refuted) fire
  on their own; qualitative kinds (manual, source_drift, scope_change, risk)
  are armed watch conditions the agent must evaluate, and resolve by replanning
  or dismissing with a reason before finish.
- Budget bounds items, owned paths, parallel agents and time.

Lifecycle: create (draft) -> lint until zero errors -> review (independent
critic on the exact definition digest) -> fix findings -> approve -> next ->
start -> complete with passing evidence -> finish. Changing scope of an
approved/active plan requires `replan`, which creates a new version, preserves
progress only for unchanged items and requires a fresh review and approval.

Field action reference:
- create: plan (full document; id/version/status/digest are assigned); replace
  archives an existing plan first. Use only for a genuinely new task.
- show: current plan, summary, lint and rendered markdown.
- update: plan (full revised document) while status is draft or reviewed.
- lint: deterministic errors and warnings.
- review: runs the independent plan reviewer on the current digest; context is
  the original request. Requires zero lint errors before review.
- approve: digest (optional expected digest). Records approval bound to the
  definition digest; auto/turbo approval policies may skip the user prompt but
  never skip review unless mode is turbo.
- next: ready items (dependencies done/skipped) in non-conflicting waves, plus
  blocked and in-progress items.
- start: item_id. Requires approval, zero lint errors, no firing trigger,
  satisfied dependencies and no overlapping in-progress ownership.
- complete: item_id plus evidence (array). Must be in progress. Requires a
  passing text evidence record for every verify command (kind command/test/debug,
  command contains the required command, result pass) and for every inspect
  criterion (kind inspection, result pass, check equal to the criterion or
  detail containing it). Evidence carries requirement_ids: omitted IDs are
  bound to the item's requirements, and an ID unrelated to the item is
  rejected. Never invent evidence: record the exact command and observed
  result, or what you actually inspected. A failed result stops completion;
  fix it or replan.
- block: item_id, reason. Sets blocked; blocked items fire blocked triggers.
- skip: item_id, reason. Deliberately drop an item; requirements still need at
  least one completed item to finish.
- assumption: item_id is the assumption ID (for example A1), note is
  confirmed or refuted, and reason is the observed evidence from the
  validation check. Confirming or refuting without evidence is rejected.
  Refuting an assumption fires assumption_refuted triggers.
- finish: evidence for every contract-level verify command (command, result
  pass), optional note. Requires all items done/skipped, every requirement
  satisfied by a completed item, zero lint errors, no firing triggers and no
  armed qualitative trigger left unresolved (replan if it occurred, or
  dismiss_trigger with a reason if it no longer applies).
- replan: plan (full revised document), reason, optional trigger_id. Archives
  the current version and saves the next version as draft.
- status: compact machine summary (progress, ready, blocked, triggers,
  coverage, critical path).
- dismiss_trigger: trigger_id, reason. Use only when the trigger no longer
  applies; record why.
- history: archived version numbers. diff: version (0 = previous) shows
  definition changes.
- apply: projects the plan into `.atlas/work.json` so the harness verification
  contract enforces the plan's checks.
- sync_todos: materializes plan items into the session task ledger (IDs,
  dependencies, owners, acceptance, evidence) for workflow dispatch.
- abandon: reason. Close the plan without completing it.

Do not stop while an approved/active plan has open items. Re-plan when a
trigger fires, an assumption is refuted, a check fails, or new requirements
change the scope; never silently widen the approved definition.
