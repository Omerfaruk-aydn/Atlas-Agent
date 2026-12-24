Read-only inspection of the workspace debug lab (`.atlas/debug/`). No
permission prompt and no state change.

Actions:
- `list` (default): recent cases with id, severity, status, language, evidence,
  hypothesis counts, run count, signature and update time. Filter with
  `status`, `severity`, `component`, `query` and `limit`.
- `show`: one case (`case_id` or `latest`): symptom, redacted error output,
  hypotheses with verdicts, evidence ids/hashes/artifacts, runs, notes and
  links. Use it before deciding a hypothesis or recording a root cause.
- `runs`: recent diagnostic runs, optionally filtered by `case_id`.
- `run`: one run (`run_id` or `latest`) with analysis frames, signals,
  suggested hypotheses/next steps, source context, logs, git suspects, bisect
  steps, scan leads, environment snapshot, DAP import or verification details.
- `report`: full case report with evidence excerpts, runs, fix, verification,
  artifacts, timeline and links. `format`: `md` (default), `html` or `json`.
- `similar`: other cases sharing the same `B-...` signature.
- `reference`: built-in debugging expert playbook. With `topic` returns
  symptoms, checks, discriminating experiments and pitfalls for that class
  (nil-deref, bounds, concurrency, deadlock, resource-leak, memory,
  serialization, encoding, time, network, database, environment,
  auth-permission, frontend, build, test-failure, filesystem, flaky, cache,
  error-handling, input-validation). Without `topic`, search/list topics with
  `query` and `limit`.
- `dap_list`: list `debug_investigate` DAP investigations available for
  import with `debug_run` action `dap`.

Typical loop: `debug_case` new -> `debug_run` analyze/logs/scan/environment ->
`debug_results` show/reference -> `debug_case` hypothesis_add ->
`debug_run` repro/git/bisect/dap -> `debug_case` evidence_add/hypothesis_decide/
rootcause_set -> `debug_case` fix_set -> `debug_run` verify -> `debug_results`
report. Do not describe a suggestion as observed evidence: suggestions from
analysis are unverified candidates until a run, experiment or source proof
confirms them.
