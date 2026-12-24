Durable living specifications under `.atlas/specs/<id>/` (canonical `spec.json`
plus rendered `spec.md` and archived `history/`). A specification is the
long-lived statement of intent for a feature or system; plans are per-task work
orders. Specifications stay across sessions and plans, and are bound to an exact
definition digest for review, approval and verification.

Use the spec tool when:
- the user describes a capability, feature or system that should outlive the
  current task, or asks to document/verify requirements;
- an approved or verified specification exists and you need its obligations,
  drift state or trace into the active plan;
- you are about to plan work that maps to an existing specification.

Quality rules (deterministic `lint` blocks review, approval and verification):
- Title and a one-sentence observable goal.
- Requirements: stable ID, short title, precise text, priority must/should/may
  (at least one must), acceptance criteria that are observable (never "works",
  "done", "as expected"), at least one verify command or inspect criterion, and
  project-relative linked paths where code/tests live.
- Verify commands must be real checks that exit 0: no dev servers/watchers that
  never exit, no browser test suites, no prose sentences.
- Decisions (ADRs): title, choice and rationale; alternatives when they lost.
- requirement depends_on must reference known requirements without cycles.
- Contract-level `verify` lists commands that must exit 0 before the whole
  specification can be verified.
- Non-goals and constraints are expected for specifications with more than two
  requirements.

Lifecycle: create (draft) -> update while draft/in_review -> lint until zero
errors -> review (independent critic on the exact digest) -> approve (bound to
the digest) -> implement -> verify with passing evidence (requirement checks and
contract checks; linked files are fingerprinted) -> verified. Changing an
approved/implementing/verified definition requires `revise`, which archives the
current version, creates the next version as draft and requires fresh review and
approval.

Action reference:
- list: every specification summary.
- show: summary, lint, rendered markdown, drift report.
- lint: deterministic errors and warnings.
- drift: compares the latest verification fingerprints with the current linked
  files; reports unverified, changed, added and missing files with the owning
  requirement.
- trace: requirement-to-plan coverage, done items and gaps against the active
  plan in `.atlas/plan/plan.json`, plus the requirement spine: linked plan
  items, passing evidence and test commands, changed files, verdict and drift
  gaps. Plan requirements should reuse the specification requirement IDs;
  `seed_plan` does this automatically. Drift in implementing, verified or
  approved-touched specs withholds completion until re-verified or revised.
- seed_plan: returns a draft plan skeleton carrying goal, requirements, items,
  acceptance and verification; pass it to the plan tool's create action after
  completing ownership, ordering, budget and triggers.
- history: archived version numbers; with version > 0 returns that archived
  version.
- create: spec (full document; id/version/status/digest are assigned); spec_id
  optional when spec.id is empty. replace archives an existing spec with the
  same ID.
- update: spec (full revised document) while draft or in_review.
- revise: spec (full revised document) plus reason. Archives the current version
  and starts the next version as draft.
- review: runs the independent reviewer on the current digest; context is the
  original request. Requires zero lint errors.
- approve: digest optional. Records approval bound to the definition digest;
  auto/turbo policies may skip the user prompt but never skip review unless
  mode is turbo.
- implement: moves an approved or verified spec into implementation.
- verify: evidence array covering every requirement verify/inspect check and
  every contract verify command. Evidence carries requirement_ids: omitted IDs
  are bound to the requirements the evidence proves, and an explicit ID the
  evidence does not prove is rejected. Never invent evidence: record the exact
  command and observed result or what was actually inspected. A failed result
  is rejected; fix it or revise the spec.
- supersede: by_id names the replacement specification (must exist); links both
  directions.
- deprecate: reason closes the spec without a replacement.

Do not silently widen an approved specification. If behavior changes, revise it
with a reason, re-run lint/review/approve, then implement and verify.
