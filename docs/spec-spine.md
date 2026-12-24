# Requirement spine: living spec, plan, task, evidence and verdict

The spine makes requirement IDs the join key across the whole delivery
pipeline. A requirement is no longer a paragraph that a reviewer interprets;
it is a traceable obligation that reaches the plan item, the observed
evidence, the test command, the changed files and the independent reviewer's
verdict line. It is enforced at completion time, not just reported.

## Data model

- **Living spec** (`.atlas/specs/<id>/spec.json`): `requirements[].id`,
  acceptance criteria, verify commands, inspect criteria and linked `paths`.
- **Plan** (`.atlas/plan/plan.json`): `requirements[].item_ids` and
  `items[].requirement_ids` are kept bidirectional by `Normalize`
  (`syncRequirementLinks`). A caller may populate either side; lint rejects
  unknown or inconsistent explicit references.
- **Evidence** (plan item evidence and spec verification evidence) carries
  `requirement_ids`. `plancore.CompleteItem` binds omitted IDs to the item's
  requirements, and rejects an ID that is not mapped to that item.
  `speccore.Verify` binds omitted IDs to every requirement whose verify,
  inspect or acceptance criteria the evidence actually proves, and rejects
  explicit tags for a requirement the evidence does not prove.
- **Reviewer verdict** (structured `submit_review` JSON) carries a
  `requirements[]` array with one entry per checklist requirement:
  `{requirement_id, status: "met"|"missing"|"partial", note}`. A `pass`
  verdict is inconsistent with any non-met requirement. The checklist is
  built from binding specs and the active plan; missing, duplicate, unknown
  entries are rejected by `checkRequirementCoverage` and repaired once when
  the evaluator repair path is enabled.

## Traceability report

`speccore.Spine(root, spec, plan, changedFiles)` produces `SpineReport` with
one `SpineRow` per requirement:

| Field | Origin |
| --- | --- |
| `items`, `done_items` | active plan requirement mapping |
| `evidence` | passing plan item evidence + latest spec verification evidence |
| `tests` | exact command strings from passing evidence |
| `linked_paths` | spec requirement paths + plan item owned paths |
| `changed_files` | intersected with files the request actually changed |
| `verdict` | spec verification proof and/or independent reviewer status |
| `status` | `verified`, `planned`, `in_progress`, `unplanned`, `drifted`, `missing` |
| `gaps` | per-requirement drift, uncovered changes and missing proof |

The matrix is bound into the completion checkpoint (`completion.spine`),
shown by `spec trace` / the `spec` tool and recorded in the durable run
ledger verdict event.

## Drift blocks completion automatically

`speccore.DriftGapLines(root, changedFiles)` is evaluated by the completion
gate (`completionInput`) for every turn:

- **Implementing spec**: must be mapped to plan items with passing evidence
  and verified for its current definition digest; otherwise completion is
  withheld with the missing requirement IDs and plan gaps.
- **Verified spec**: any changed, added or missing file under a linked path
  after verification is drift; completion is withheld until the spec is
  re-verified (after intended changes) or revised/deprecated.
- **Approved spec**: if the request's changed files touch a linked path and
  the spec has no current verification, completion is withheld and tells the
  agent to run `spec implement` then `spec verify`, or revise the spec when
  scope changed.
- Draft and in-review specs do not block unrelated work.

Completion also blocks when the reviewer marks any requirement `missing` or
`partial`, and when the reviewer omits a checklist requirement.

## CLI and tools

- `atlas spec trace <id>` prints requirement-to-plan coverage, then each
  spine row with status, verdict, test commands, evidence count, changed
  files and gaps. `--json` returns the extended `TraceResult` including
  `spine` and `drift`.
- The `spec` tool action `trace` returns the same matrix.
- Plan item `complete` and spec `verify` evidence accept optional
  `requirement_ids`; omitted IDs are bound automatically.
- `atlas spec show/verify/drift`, plan `lint` and the completion checkpoint
  all read the same core types.
