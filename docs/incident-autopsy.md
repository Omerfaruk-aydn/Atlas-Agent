# Incident Autopsy

`incident_autopsy` turns a production failure artifact into a deterministic local reproduction inside an isolated rehearsal copy, launches Atlas's root-cause swarm against it, enforces a strict completion gate, and writes a structured autopsy report under `.atlas/autopsy/<id>/`.

## Supported Incident Formats

| Format | Detection | Extracted Fields |
|---|---|---|
| Go stack trace | `panic:` / `fatal error:` / `goroutine N [...]` | Error type, panic message, frames (`file.go:line`, function) |
| Python traceback | `Traceback (most recent call last):` | Exception type, message, top-first frames (`File "...", line N, in fn`) |
| JS/TS stack trace | `ErrorType: msg` + `at fn (file:line:col)` | Error type, message, frames with file, line, column |
| Java stack trace | `Exception: msg` + `at pkg.Class.m(File.java:N)` + `Caused by:` | Innermost exception, message, package-qualified frames |
| Structured JSON log | JSON with `level`/`msg`/`error`/`stack` | Severity, message, timestamps, service/env metadata, embedded stack |
| Sentry-like event | JSON with `exception.values[].stacktrace.frames` | Exception type/value, reversed frames, tags, request, environment |
| HAR archive | JSON with `log.entries[]` | First HTTP >= 400 entry (method, URL, headers, query, body, response) |
| Unknown | Anything else | Kept raw (`format: "unknown"`, `flagged: true`), never guessed silently |

Stack frames are mapped to repository-relative paths and symbols using `internal/codegraph` (for Go repositories) combined with path suffix matching, while automatically excluding external/stdlib/vendor/`node_modules`/`site-packages` frames.

## Workflow

1. **Parse & Map**: Normalizes the pasted text or file into an `Incident` and computes its canonical `ErrorSignature` (`error_type | top_repo_file | top_function`).
2. **Rehearse & Verify Reproduction**: Writes the reproduction file into a disposable copy of the repository via `internal/rehearsal` and runs the reproduction command. Reproduction is marked **VERIFIED** only when:
   - The command exits non-zero, **and**
   - The observed failure matches the incident's error signature (error type + top in-repo frame).
   Different errors (compile errors, unrelated panics, wrong frame) do not pass verification. Every attempt is recorded up to `max_repro_attempts`.
3. **Root-Cause Swarm**: Once reproduced, `incident_autopsy` starts a swarm via Atlas's existing `StartSwarm` coordinator:
   - **Hypothesis workers** (read-only): each owns one hypothesis and posts `[hypothesis]`, `[evidence]`, and `[verdict: confirmed|refuted|inconclusive]` to the team board.
   - **Fixer worker** (author): implements the minimal fix and preserves the regression test.
   - **Verifier worker** (`quality_only`): verifies the final integrated state.
4. **Completion Gate**: An autopsy completes only when:
   - The reproduction now passes (exit code 0),
   - Existing tests pass,
   - No unrelated files outside the allowed scope were changed, and
   - The independent swarm verifier passed after the last author.
5. **Report & Lessons**: Writes `.atlas/autopsy/<id>/report.md` and `.atlas/autopsy/<id>/report.json` (timeline, reproduction attempts, hypotheses with evidence and verdicts, root cause, fix diff, regression test, gate result, residual risk) and persists verified fixes to `.atlas/errors.json` via `internal/errmemory`.

## Tool Usage

```json
{
  "action": "start",
  "incident_file": "logs/prod-panic.txt",
  "repro_file_path": "internal/billing/repro_test.go",
  "repro_file_content": "...",
  "repro_command": "go test -count=1 ./internal/billing -run TestProdRepro",
  "existing_tests": ["go test ./internal/billing/..."],
  "max_repro_attempts": 3,
  "hypothesis_workers": 3,
  "start_swarm": true
}
```

Other actions:
- `{"action": "status", "autopsy_id": "autopsy-..."}`
- `{"action": "report", "autopsy_id": "autopsy-..."}`
- `{"action": "cancel", "autopsy_id": "autopsy-..."}`

## Configuration

Optional settings live under `options.incident_autopsy` (defined in `internal/config/incident_autopsy.go`):

- `max_repro_attempts` (int, default `3`, max `10`)
- `hypothesis_workers` (int, default `3`, max `6`)
- `command_timeout_seconds` (int, default `300`)
- `store_lessons_to_errmemory` (bool, default `true`)
- `default_test_commands` ([]string)

## Safety & Limits

- Reproduction always executes inside an isolated `internal/rehearsal` copy; the real repository is never modified during reproduction.
- Hypothesis workers are strictly read-only; only the fixer worker may edit files.
- Reproduction attempts are bounded (`<= 10`), and commands are subject to `command_timeout_seconds`.
- Unknown incident payloads are preserved verbatim and flagged rather than silently guessed.
