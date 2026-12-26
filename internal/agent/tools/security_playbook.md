Adaptive security playbooks for authorized testing and bug-bounty work.
A playbook holds checks, validation steps, harmless detection probes,
suggested adapters, tags and CWEs. Built-ins cover the reference topics and
the engagement loop (recon, mapping, validation, reporting). Workspace
library, candidates, revisions and outcome memory live under
`.atlas/security/playbooks/`.

Outcomes update global and phase/asset/category stats; `select` pools global
with matching phase/asset stats using UCB1 plus a bounded context boost
(untried explored first, proven kept, failing faded).

Read actions:
- `list` (default): playbooks with phase, source, version and stats. Filter
  by `phase`/`category`; `limit` defaults to 100.
- `show`: full guidance, archived revisions and recent outcomes for `id`.
- `select`: rank for `target`, `asset_type`, `phase`, `tags` and `limit`
  (default 3, max 10); records selection history. `phase` strictly filters.
- `evolve`: failure analysis returning `refine` suggestions for weak
  playbooks and `create` suggestions for confirmed CWEs no playbook covers,
  with evidence. Read-only until a candidate is promoted.
- `candidates`: list candidates with evaluation score, failed checks and
  status (`status` filter).

Outcomes and evolution:
- `feedback`: record `id`, `result` (`confirmed`, `no_finding`, `refuted` or
  `false_positive`) plus optional `target`, `asset_type`, `phase`,
  `severity`, `finding_key`, `note`. Needs permission. Triage `playbook`
  attribution credits confirm/reject once automatically.
- `save`: store/update a custom playbook (`playbook` fields: `id`, `title`,
  `description`, `category`, `phase`, `based_on`, `rationale`, `adapters`,
  `cwes`, `tags`, `checks`, `validation`, `probes`). Requires a check and a
  validation step; destructive/remote-execution payloads are rejected.
  Built-in ids are reserved; updating a custom id bumps the version and
  archives the previous one. Needs permission.
- `generate`: draft a candidate from `suggestion` (refine playbook id or
  suggested pb id) with the session reviewer model, falling back to the
  session model and configured fallbacks when no reviewer is set or its
  provider rejects it, then store it. Needs
  permission. Deterministic evaluation checks schema/reserved ids, safety
  lint, novelty over `based_on`, suggestion alignment and concrete guidance.
  Candidates never affect selection before promotion.
- `promote`: re-evaluate and save a passing candidate as a custom playbook
  (archiving prior versions); `reject` blocks promotion with optional
  `reason`. `rollback` with `id` and `version` restores an archived custom
  version as a new version. Mutations need permission.

Playbooks are guidance, not proof: only test authorized targets inside
`security_scope`, keep probes harmless, and confirm findings with evidence.
