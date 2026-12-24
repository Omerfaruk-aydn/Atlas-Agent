Manage the workspace's persistent debugging cases under `.atlas/debug/`.
Cases keep the symptom, hashed evidence, falsifiable hypotheses, root cause,
fix and verification records so CLI, web UI, MCP and agents share one source
of truth. Mutating actions ask for permission.

Actions:
- `new`: create a case from `title`, optional `summary`, `severity`
  (critical|high|medium|low|info), `language`, `component`, `environment`,
  `revision`, `repro_command`, `trigger`, `expected`, `actual`, `error` (exact
  error text or stack trace), `tags`, `duplicate_of`. A stable `B-...`
  signature is derived from the trace/error, so recurrences group together.
- `update`: change any supplied field on `case_id`: `title`, `summary`,
  `status` (open|investigating|root_cause_found|fix_proposed|fixed|verified|
  wontfix|duplicate), `severity`, `language`, `component`, `environment`,
  `revision`, `repro_command`, `trigger`, `expected`, `actual`, `error`,
  `tags`, `duplicate_of`, `related_cases`, `files`, `commits`, `urls`,
  `investigation_ids`. `status=duplicate` requires `duplicate_of`.
- `note`: append a redacted free-text `note` to the timeline.
- `evidence_add`: attach explicit `evidence` (`kind`: stacktrace|log|command|
  source|git|bisect|dap|scan|environment|test|artifact|note, `source`,
  `summary`, `excerpt`, `artifact`, `hypothesis_ids`). Evidence is redacted,
  bounded, hashed with SHA-256 and gets a stable `E-...` id. Identical
  evidence is idempotent.
- `hypothesis_add`: add an open hypothesis with a falsifiable `statement`,
  optional `prediction` (what should be observed if true) and `test_plan`.
- `hypothesis_decide`: decide `hypothesis_id` with `decision.status`
  (`supported`|`refuted`|`inconclusive`|`open`), `confidence` 0-100,
  `summary` and `evidence_ids`. A supported or refuted verdict requires a
  summary and at least one evidence id from this case; inconclusive is not
  proof.
- `rootcause_set`: record the demonstrated mechanism with `root_cause.summary`,
  `mechanism`, `category`, `file`, `line`, `function`, `commit`,
  `causal_chain`, `confirmed` and `evidence_ids`. Confirming requires evidence
  (all current case evidence is linked when ids are omitted); unconfirmed
  leads stay clearly labeled.
- `fix_set`: record the repair (`summary`, `description`, `files`, `commit`,
  `regression_test`, `applied`).
- `delete`: remove a case and its runs/artifacts.

Discipline: adapter/analysis output and manual notes are observations, not
root causes. Decide hypotheses only with recorded evidence ids, confirm root
causes only with evidence that distinguishes the mechanism from competing
explanations, and verify fixes with `debug_run` action `verify` before calling
a case verified.
