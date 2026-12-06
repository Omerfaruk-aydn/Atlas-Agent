Debug by running the program under a real debugger (Debug Adapter Protocol) and recording evidence, instead of guessing from the source. Supported: Go (Delve), Python (debugpy) and Node (js-debug). Use it when a bug is not obvious from reading the code, a test fails for a reason the output does not explain, a value is wrong or nil at runtime, or a program hangs.

## Workflow

1. `start` with the failing command as `target` and at least one **hypothesis**: a falsifiable statement of what you think is wrong ("parseHeader returns a nil map when the input is empty"). The program is launched paused at its entry point.
2. `probe` places a **breakpoint** (stops there) or a **logpoint** (prints and keeps running) at the line where the hypothesis can be checked, plus the `expressions` to evaluate every time it is reached. Link it with `hypothesis_id`.
3. `continue` runs to the next stop (or `mode`: `next`, `step_in`, `step_out`). Every stop is recorded automatically as an observation with the stack, the locals of the innermost project frame and the probe's expression values. Logpoint hits are recorded as `log` observations.
4. `inspect` reads more of the live state while stopped: other frames (`frame_index`), more `expressions`, or expand a structured value with `variables_reference`. Pass `hypothesis_id` to file the observation as evidence.
5. `verdict` with `hypothesis_id` and `status` (`confirmed`, `refuted`, `inconclusive`) and a `summary` of what the evidence shows. Confirmed and refuted verdicts are refused without recorded evidence, so probe first. When the question is answered, give the overall verdict with `outcome` (`root_cause_found`, `not_reproduced`, `inconclusive`) and `conclusion`; that closes the session.
6. Only then edit code. After the fix, run the failing command normally to confirm.

`report` writes and returns the markdown report (`.atlas/debug/<id>/report.md`, with `investigation.json` beside it). `stop` ends the session without a verdict.

## Actions and parameters

- `start`: `target` (required unless `attach_pid`), `hypotheses` (required), `goal`, `title`, `language` (`go`, `python`, `node`; usually inferred), `args` (extra program arguments), `probes` (initial probes), `break_on_exceptions` (stop on uncaught exceptions or panics), `error_output` (the failing output, used to look up fixes seen before), `max_seconds`, `max_steps`, `step_wait_seconds`.
- `probe`: `probes` to add (each `file`, `line`, optional `hypothesis_id`, `kind`, `condition`, `hit_condition`, `log_message`, `expressions`, `max_hits`) and `remove_probes` (ids such as `p2`).
- `continue`: optional `mode`.
- `inspect`: `expressions`, `frame_index`, `variables_reference`, `hypothesis_id`, `note`.
- `verdict`: see the workflow.
- `report`: optional `investigation_id` to read an earlier investigation of this project.
- `stop`.

## Targets

`target` is a command as you would type it, resolved to the right adapter automatically:

- `go test ./pkg/parser -run TestParseEmpty`, a bare `TestParseEmpty` (searched in the repository), `go run ./cmd/server --port 8080`, `main.go`
- `pytest tests/test_api.py::test_login -x`, `python scripts/migrate.py --dry-run`, `python -m mymodule`
- `npm run build`, `npm test`, `node server.js`, `npx jest path/to/a.test.js`

Use paths relative to the project. For a package with several tests, name one test with `-run` so the run is short.

## Probing well

- Put probes where a hypothesis becomes true or false: the line that produces a suspicious value, not where it crashes.
- Use `condition` (for example `i == 3` or `user == nil`) or `hit_condition` to skip uninteresting hits; use `max_hits` to bound a loop. Use a logpoint with `log_message` such as `id={id} total={total}` to watch many iterations without stopping; use a breakpoint when you need to explore the state.
- Expressions use the language of the target and are evaluated in the program. Prefer reading values over calling functions that change state.
- A line that is not executable may be moved by the adapter to the next one; the response shows the actual line and whether the probe is verified.

## Safety and limits

- Starting a session asks for permission because it runs the project's code. Evaluating expressions can run code too, so probes with expressions and inspect with expressions also ask.
- The session is time bounded (default 10 minutes), step bounded (default 200 continues and steps) and each continue waits at most `step_wait_seconds` for a stop. When a wait runs out the program is paused so you can inspect where it is: that is how a hang or infinite loop shows up. When the time budget runs out the debuggee is killed.
- Attaching to an already running process (`attach_pid`, Go and Python only) is disabled by default, needs the `allow_attach` setting and is always confirmed with the user. Never guess a PID.
- Values that look like secrets (password, token and key names, credential-shaped strings) are redacted before they are stored or shown. Do not try to extract them.
- If the debug adapter for the language is not installed, `start` explains exactly how to install it. Relay that to the user instead of retrying.
- Only one investigation is active per conversation; finish or stop it before starting another.

If the user asks about the live session by voice ("why is x nil here?"), the `debug_ask` tool answers from the debugger state without resuming the program.
