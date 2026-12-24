---
name: planning
description: "Plan substantial engineering work with the Atlas plan core (plan tool, .atlas/plan/plan.json): goal, success criteria, assumptions, risks, decisions, requirement coverage, dependency and ownership-aware items, acceptance and real verification, independent review, digest-bound approval, evidence-gated completion and versioned replanning."
---

# Planning: durable, evidence-backed plans

Use this skill for multi-step features, refactors, migrations, risky changes or
whenever the user should see the approach before files change. Skip it for a
one-step fix. The plan is the agent's contract with the user, not a scratchpad.

## The plan document

A strong plan answers, concretely and in this order:

1. **Goal and success** — one observable outcome sentence plus the conditions
   that prove the request was satisfied.
2. **Boundaries** — non-goals (what is out of scope) and constraints
   (compatibility, style, environment, authorization).
3. **Assumptions** — beliefs the request did not settle, each with a
   `validate_by` check that confirms or falsifies it before it is relied on.
4. **Risks** — what could go wrong, with a mitigation and an observable
   early-warning trigger per risk.
5. **Decisions** — the choice, why it wins in this codebase, and the rejected
   alternatives.
6. **Requirements** — every user requirement, each mapped to the item IDs that
   implement and prove it. Every item maps back to at least one requirement.
7. **Milestones** — reviewable phases, each with exit criteria.
8. **Items** — stable ID, imperative title, milestone, owner role, dependencies,
   owned paths, specific acceptance criteria, real verify commands and/or
   inspect criteria, estimate S/M/L, risk level; destructive items state rollback.
9. **Re-plan triggers** — conditions, including deterministic kinds (blocked,
   check_failed, budget, assumption_refuted), that send work back to planning.
10. **Budget** — bounds on items, owned paths, parallel agents and time.
11. **Contract verify** — commands that must exit 0 before the plan can finish.

Read entry points and representative callers before writing items. Name the
actual files and boundaries the change crosses: storage, service, transport,
config, UI and tests. A build-only or lint-only check does not prove behavior.

## Lifecycle

`create` -> `lint` (zero errors) -> `review` (independent critic on the exact
definition digest; verify findings against the repository) -> `update` and
`review` again until it passes -> `approve` (bound to the digest, by policy or
user) -> `next` -> `start` -> `complete` with passing evidence -> `finish` with
contract evidence.

Rules the harness enforces:

- Approval, `start` and `finish` refuse while lint errors exist.
- `review` requires zero lint errors; approval requires a passing review of the
  same digest unless the approval mode is `turbo`.
- `start` requires approval, no firing trigger, satisfied dependencies and no
  overlapping in-progress ownership.
- `complete` requires the item to be in progress and passing evidence for every
  verify command and every inspect criterion. Failed results stop completion.
- `finish` requires all items done/skipped, every requirement satisfied by a
  completed item, no firing triggers and passing contract evidence for every
  plan-level verify command.
- The harness shows the plan at the start of each request and withholds
  completion while an approved/active plan has open items.

## Evidence discipline

For command evidence record the exact command that was run and the observed
result (`result: pass` only when it actually passed). For inspection evidence
record what was actually observed and match the criterion through `check` or
`detail`. Never invent evidence, never mark an item done from memory, never
weaken a check to make it pass.

## Re-planning

When a trigger fires, an assumption is refuted, a check fails, an item blocks or
the user changes scope: call `replan` with the revised full plan, a reason and
the trigger ID. The old version is archived. Progress survives only for items
whose definition did not change. Review and approval are required again. Never
silently widen the approved definition. Deterministic triggers (blocked,
check_failed, budget, assumption_refuted) fire on their own; qualitative
triggers (manual, source_drift, scope_change, risk) stay armed as watch
conditions shown in the plan block. Evaluate them as you work and resolve each
one before `finish`: replan if it occurred, or `dismiss_trigger` with the
reason it no longer applies.

## Bridges

- `apply` projects the approved plan into `.atlas/work.json` so the existing
  verification contract enforces the plan's checks at turn end.
- `sync_todos` materializes plan items into the session task ledger (IDs,
  dependencies, owners, acceptance, evidence) for `workflow` dispatch.
- CLI: `atlas plan show|status|lint|next|create|approve|start|complete|block|skip|assumption|finish|replan|dismiss-trigger|history|diff|apply|abandon`.
