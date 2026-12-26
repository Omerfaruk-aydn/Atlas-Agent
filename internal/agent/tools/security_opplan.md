Manage the persistent engagement plan (OPPLAN) in
`.atlas/security/opplan.json`: phase-ordered objectives (recon → mapping →
testing → validation → reporting) with prerequisites, rules-of-engagement
status, progress, warnings and next actions.

Objectives linked to playbooks are chosen by UCB selection for the primary
target; testing objectives complete when a matching playbook outcome is
recorded; validation completes when every observation is triaged and none is
unconfirmed; the report objective is manual.

Actions:
- `show` (default): ensure a plan exists, refresh derived status/progress
  from workspace evidence and return the Markdown view. Optional `goal` is
  used when first building.
- `refresh`: recompute the existing plan and return it.
- `build`: rebuild from current state with optional `goal`. Needs permission.
- `update`: set `objective_id` to `status` (`pending`, `active`, `done`,
  `blocked`, `skipped`) and append optional `evidence`. Updated objectives
  become manual and survive refresh. Needs permission.

The plan reports `authorized: true` only with scope targets plus an
authorization reference (scope note, program policy/handle/name). Missing or
expired authorization (`expires_at`) blocks testing/mapping/validation
objectives with a warning. Scope enforcement still lives in
`security_run`/`security_scope`.
