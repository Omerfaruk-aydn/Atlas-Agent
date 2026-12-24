Inspect stored security state without running a scanner. Actions:
- `list` (default; recent runs), `findings` (one run's findings with stable
  triage keys, triage overlay, validation state and redacted evidence;
  `run_id` or latest).
- `diff` (compare `base_run_id` to `target_run_id`), `assets` (persistent
  asset/exploration graph), `coverage` (adapters run per target and missing
  installed adapters), `templates`, `plans`, `plan`, `notifications`.
- `report`: md (default), json, sarif, html, `bounty` (submission-ready
  Markdown with triage metadata, CVSS/CWE, validations and hashed evidence;
  rejected/duplicate/fixed omitted) or `bounty-html`.
- `triage`: list triage records (optional `status` filter, `limit`) with
  keys, CVSS, validation history and run ids.
- `program`: bug bounty program profile and whether the scope is in sync.
- `traffic`: list recording-proxy logs or read one with `traffic_id`.
- `scripts`: list workspace security scripts.
Read-only. Typical loop: `security_scope` (program + scope) → `security_run`
(adapters/plans) → `security_results` findings → `security_run` action
`validate`/`triage` → `security_run` action `retest` → `security_results`
report format `bounty`.
