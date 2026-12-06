Run a structured Incident Autopsy from a production failure artifact (Go, Python, JS/TS, or Java stack trace, structured JSON log, Sentry-like event, or HAR archive).

## How it works

1. **Parse & map**: Normalizes the failure into an `Incident` and maps stack frames to repository files and symbols. Unrecognized formats are kept raw and flagged rather than guessed.
2. **Rehearse & verify reproduction**: Writes the minimal failing reproduction inside an isolated rehearsal copy of the repository (never touching the real working tree) and runs it up to `max_repro_attempts` times. Reproduction is **VERIFIED** only when the command exits non-zero with the same error signature (error type + top in-repo frame).
3. **Root-cause swarm**: Once reproduced, optionally launches Atlas's existing swarm (`StartSwarm`) with read-only hypothesis workers, a fixer worker, and an independent `quality_only` verifier enforcing the completion gate (repro passes, existing tests pass, no unrelated files changed).
4. **Autopsy report & lessons**: Persists Markdown and JSON reports under `.atlas/autopsy/<id>/` and records verified fixes to `.atlas/errors.json` (`errmemory`).

## Actions

- `start`: Begin a new autopsy from `incident_text` or `incident_file`. Optionally pass `repro_file_path`, `repro_file_content`, `repro_command`, `existing_tests`, `allowed_scope`, `max_repro_attempts`, `hypothesis_workers`, and `start_swarm` (default `true`).
- `status`: Inspect an autopsy run's current phase, reproduction attempts, and swarm board hypotheses/verdicts by `autopsy_id`.
- `report`: Render the full Markdown autopsy report and file paths for `autopsy_id`.
- `cancel`: Cancel an in-progress autopsy and stop its attached swarm by `autopsy_id`.
