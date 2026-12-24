# Living specifications

Living specifications are Atlas's durable statement of intent. A plan is a
per-task work order and disappears when the task ends; a specification outlives
plans, sessions and model switches. It records what a capability must do, why
the design was chosen, which files implement it and which commands prove it,
and it detects when verified behavior drifts.

Specifications live under `.atlas/specs/<id>/`:

- `spec.json` — canonical document, versioned and bound to a definition digest.
- `spec.md` — rendered human-readable view, refreshed on every save.
- `history/<id>-vNNNN.json` — archived previous versions.

The project has one file per specification, so a project can carry many specs
(one per capability, service, subsystem or accepted proposal).

## Document model

| Field | Purpose |
| --- | --- |
| `title`, `summary`, `goal` | Concise identity and one observable outcome sentence. |
| `non_goals`, `constraints` | Scope boundaries and binding limits. |
| `owners`, `tags` | Accountability and grouping. |
| `requirements[]` | Stable ID, title, precise text, priority `must`/`should`/`may`, observable `acceptance`, `verify` commands, `inspect` criteria, project-relative `paths`, `depends_on`, notes. |
| `decisions[]` | Architecture decisions: status, context, choice, rationale, rejected alternatives, optional `superseded_by`. |
| `verify[]` | Contract-level commands that must exit 0 before the whole spec is verified. |
| `approvals[]` | Approvals bound to a definition digest (`user`, `auto`, `policy`; mode `always`, `auto`, `turbo`). |
| `reviews[]` | Independent review verdicts bound to a definition digest. |
| `verifications[]` | Passing evidence + SHA-256 fingerprints of linked files at verification time. |
| `supersedes`, `superseded_by`, `closure_note` | Replacement links and closure reasons. |
| `revisions[]` | Why each version was revised. |

The **definition digest** covers the specification's content (title, summary,
goal, boundaries, requirements, decisions, contract checks) and excludes
lifecycle state, approvals, reviews, verifications and revision notes. Review,
approval and verification therefore stay valid as evidence accumulates, and
become stale the moment the definition changes.

## Lifecycle

```
draft ──review pass──▶ in_review ──approve──▶ approved ──implement──▶ implementing
  ▲                        │                                              │
  └──────review fail───────┘                                              ▼
                                                               verify ──▶ verified
superseded / deprecated ◀── supersede / deprecate (from any active state)
```

- **Create** (`draft`): version 1. `update` replaces the document while it is
  draft or in-review; changing the definition sends it back to draft.
- **Review**: an independent reviewer (usually the read-only `review`
  specialist) critiques the exact digest. A failing review needs concrete
  findings; a passing review moves draft to `in_review`.
- **Approve**: requires zero lint errors and, unless mode is `turbo`, a passing
  review of the same digest. Approval is recorded for that digest only.
- **Implement**: requires clean lint and an approval for the current digest.
- **Verify**: records evidence for every requirement check and every contract
  verify command. Each command/test/debug evidence entry names the exact
  command and observed result; inspection/user entries describe what was
  observed. A failed result is rejected. Verification computes fingerprints for
  all linked files and marks the spec `verified`. Re-verifying after intended
  changes refreshes the fingerprints.
- **Revise**: for an approved, implementing or verified spec, `revise` requires
  a reason, archives the current version, creates the next version as a draft
  and resets review, approval and verification.
- **Supersede / deprecate**: close an active spec with a replacement link or a
  reason. Terminal specs are excluded from agent context.

## Deterministic lint

`lint` blocks review, approval and verification until there are zero errors:

- Empty title/goal or no requirements; no `must` requirement.
- A requirement without acceptance criteria, or vague criteria such as "works",
  "done", "ok", "as expected".
- A requirement without verification (no verify command and no inspect
  criterion), empty commands, commands that start servers/watchers, browser
  test suites, or prose sentences instead of commands.
- Invalid linked paths: absolute, traversal, wildcards, special characters.
- Unknown or cyclic requirement dependencies.
- Decisions without title, choice or rationale.
- State inconsistencies (approved without an approval for the digest, verified
  without a verification record, superseded without a replacement).
- Warnings for missing paths, inspection-only verification, missing non-goals or
  constraints, missing contract verify commands, long fields and sensitive
  paths.

## Drift detection

Every verification snapshots SHA-256 hashes of all existing files under linked
requirement paths (skipping `.git`, `.atlas`, `node_modules` and common build
caches). `drift` compares that snapshot with the current tree:

- `unverified` — no verification exists for the current digest;
- `changed` — a file existed at verification and its content changed;
- `added` — a new file appeared under a linked path;
- `missing` — a file existed at verification and is gone.

Each item names the owning requirement when a path matches one. Drift is
reported by the CLI, the tool, the HTTP API and `spec show`; it does not block
other operations but must be resolved by re-verifying or revising.

## Plan seeding and traceability

`seed_plan` / `atlas spec seed-plan <id>` returns a draft `plancore` plan
skeleton that preserves requirement IDs and maps each requirement to one item
(`I-<requirement id>`), carrying acceptance, verify/inspect commands, owned
paths, dependencies and accepted decisions. After the agent completes
ownership, ordering, budget and triggers, `plan create` accepts the skeleton
(its lint is clean for a lint-clean spec).

`trace` / `atlas spec trace <id>` compares the specification with the active
plan in `.atlas/plan/plan.json`:

- `covered` — the requirement maps to at least one plan item;
- `satisfied` — every mapped plan item is done;
- `gaps` — missing requirements, uncovered requirements, open items, a plan
  that is not done, or missing specification verification.

## CLI

```
atlas spec list [--json]
atlas spec show <id> [--drift] [--json]
atlas spec lint [id] [--json]
atlas spec create --file spec.json [--replace]
atlas spec update <id> --file spec.json
atlas spec revise <id> --file spec.json --reason "why"
atlas spec approve <id> [--digest ...] [--mode always|auto|turbo] [--by user] [--note ...]
atlas spec implement <id>
atlas spec verify <id> --evidence '{"kind":"test","command":"go test ./...","result":"pass"}' [--evidence-file ...] [--note ...] [--by ...]
atlas spec drift <id> [--json]
atlas spec trace <id> [--json]
atlas spec seed-plan <id> [--out plan.json]
atlas spec history <id> [--version N] [--json]
atlas spec supersede <id> --by <other-id> [--note ...]
atlas spec deprecate <id> --reason "why"
```

## Agent tool

The `spec` tool mirrors the CLI with actions `list`, `show`, `lint`, `trace`,
`drift`, `history`, `seed_plan`, `create`, `update`, `revise`, `review`,
`approve`, `implement`, `verify`, `supersede`, `deprecate`.

- Read actions run without prompts and are allowed in plan mode.
- Mutations go through the normal permission pipeline. `approve` prompts the
  user unless the policy is `auto` (small, low-risk specs only) or `turbo`, and
  always rejects lint errors or missing review before prompting.
- `review` invokes the built-in read-only `review` specialist with the exact
  definition digest and requires zero lint errors first.
- Sub-agents do not inherit `spec` (it is parent-owned like `plan`). An explicit
  grant builds it read-only and blocks all mutation actions with a clear
  message, so workers report findings instead of editing project intent.

## HTTP API

Workspace endpoints (server) and their gateway relays use the same surface:

```
GET    /v1/workspaces/{id}/specs[?drift=1]
POST   /v1/workspaces/{id}/specs              {"spec": {...}, "replace": false}
GET    /v1/workspaces/{id}/specs/{sid}
PUT    /v1/workspaces/{id}/specs/{sid}        {"spec": {...}, "reason": "..."}  (update or revise)
POST   /v1/workspaces/{id}/specs/{sid}/review {"digest", "verdict", "findings", "reviewer"}
POST   /v1/workspaces/{id}/specs/{sid}/approve {"digest", "by", "mode", "note"}
POST   /v1/workspaces/{id}/specs/{sid}/implement
POST   /v1/workspaces/{id}/specs/{sid}/verify {"evidence": [...], "note", "by"}
POST   /v1/workspaces/{id}/specs/{sid}/revise {"spec": {...}, "reason"}
POST   /v1/workspaces/{id}/specs/{sid}/supersede {"by_id", "note"}
POST   /v1/workspaces/{id}/specs/{sid}/deprecate {"reason"}
GET    /v1/workspaces/{id}/specs/{sid}/drift
GET    /v1/workspaces/{id}/specs/{sid}/trace
GET    /v1/workspaces/{id}/specs/{sid}/history[?version=N]
GET    /v1/workspaces/{id}/specs/{sid}/seed-plan
```

The desktop and web gateway exposes the same routes under
`/api/workspaces/{id}/specs...` with session and CSRF protection.

## Agent context

Every main-agent request includes a compact index of active specifications
(`Project specifications`), listing ID, version, status, title, requirement
count and whether the current digest is verified. Drift is not hashed in the
prompt; the agent inspects it on demand with `spec` action `drift`. Sub-agents
do not receive the block.

## Determinism and safety

- Store writes are atomic (temp file + rename) and serialized by an in-process
  mutex plus a cross-process advisory lock under `.atlas/specs/specs.lock`.
- Reads are bounded to 512 KiB; collection sizes, text lengths and path counts
  are capped; specification IDs are validated before any path is built.
- Linked paths must stay inside the project; fingerprinting skips VCS, Atlas
  state and dependency/build directories and caps file counts.
- Verification refuses failing evidence and demands evidence for every
  requirement and contract check; nothing is marked verified from memory.
