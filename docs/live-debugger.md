# Live debugger: hypothesis-driven debugging with DAP

The `debug_investigate` tool lets the agent debug by running your program under a real debugger instead of guessing from the source. It states hypotheses, places breakpoints and logpoints where they can be tested, runs to them, reads the stack and variables, evaluates expressions, and records every observation. A hypothesis is only confirmed or refuted with recorded evidence, and the whole investigation is saved as JSON and a markdown report in your project.

It builds on the `debugger` tool's Delve client (`internal/debugger`), which speaks the Debug Adapter Protocol, and adds adapters for Python and Node, launch detection, the investigation workflow, safety limits, redaction and a voice query path.

## Supported languages

| Language | Adapter | What you need | Launch targets |
|---|---|---|---|
| Go | Delve (`dlv dap`) | `go install github.com/go-delve/delve/cmd/dlv@latest` | `go test ./pkg -run TestX`, a bare `TestX`, `go run ./cmd/app args`, `main.go` |
| Python | debugpy | `python -m pip install debugpy` in the project's interpreter | `pytest tests/test_a.py::test_b`, `python script.py args`, `python -m module` |
| Node | js-debug | the js-debug release or VS Code's JavaScript Debugger | `npm run <script>`, `npm test`, `node app.js`, `npx jest file` |

A missing adapter never crashes anything: `start` returns a message that says exactly what to install, and a record of the failed attempt is still saved.

How adapters are found:

- Go: `tools.debugger.dlv_path`, then `dlv` on `PATH`, then `GOBIN` and `GOPATH/bin`.
- Python: `tools.live_debugger.python_path`, then the active `VIRTUAL_ENV`, the project's `.venv` or `venv`, then `python3`/`python` on `PATH`. The interpreter must be able to `import debugpy.adapter`.
- Node: needs `node` (`node_path` or `PATH`) and js-debug: `js_debug_path` (a `dapDebugServer.js`, or an executable taking `port host`), the `ATLAS_JS_DEBUG` environment variable, a `js-debug-adapter` executable on `PATH`, `~/.atlas/js-debug/js-debug/src/dapDebugServer.js`, or the `ms-vscode.js-debug` extension of VS Code, VS Code Insiders, Cursor or Windsurf.

## Launch detection

`target` is a command the way you would type it. The resolver understands:

- Go: `go test [flags] <pkg>` (`-run`, `-v`, `-count`, `-timeout`, `-short`, `-bench`, `-tags`, `-race`, `-args ...`) for a single package, `go run <pkg or file.go> args`, a bare test name (`TestParseEmpty`, located by searching the repository; ambiguous names list the packages), a `.go` file or a package directory. `./...` is refused because a debug session runs one package.
- Python: `pytest <args>`, `python -m pytest ...`, `python [flags] script.py args`, `python -m module args`, a bare pytest node id (`tests/test_x.py::test_y`) or a `.py` path. Missing files are reported before anything starts.
- Node: `npm run <script>`, `npm test`/`start`, `yarn <script>`, `pnpm <script>` (scripts are checked against `package.json`; the error lists the ones that exist), `node [flags] file.js args`, `npx jest|vitest|mocha ...` (jest is run in band and vitest in a single fork so breakpoints in test code are hit) and bare `.js`/`.mjs`/`.cjs` paths.

With no target, the error lists candidates found in the repository (Go main packages and tested packages, pytest, `package.json` scripts).

## The investigation

```
start      target + hypotheses            launch paused at the entry point
probe      breakpoints / logpoints        placed at hypothesis locations
continue   run to the next stop           records an observation (stack, locals, expressions)
inspect    read more live state           other frames, expressions, expand a value
verdict    confirm / refute with evidence per hypothesis, then the overall outcome
report     markdown + JSON on disk
stop       end without a verdict
```

Data model (`.atlas/debug/<id>/investigation.json`):

- **Hypotheses** `h1..`: statement, status (`open`, `confirmed`, `refuted`, `inconclusive`), summary, evidence observation ids.
- **Probes** `p1..`: kind (`breakpoint` or `logpoint`), file and line (and the line the adapter really used), condition, hit condition, log message, expressions, max hits, hit count, whether the adapter verified it.
- **Observations** `o1..`: kind (`hit`, `log`, `step`, `stop`, `inspect`, `timeout`, `exit`), location, the stack (innermost 8 frames), locals of the innermost project frame, evaluated expressions with children of structured values, program output, the probe and hypotheses it relates to.
- **Verdict**: outcome (`root_cause_found`, `not_reproduced`, `inconclusive`), conclusion, evidence.

Rules the tool enforces: at least one hypothesis to start; a `confirmed` or `refuted` verdict needs recorded evidence and a summary; `root_cause_found` needs a confirmed hypothesis; the overall verdict closes the session so no debuggee is left behind.

Details worth knowing:

- Stops inside runtime or library code (a panic, a paused hang) are reported at the innermost frame in your own code, and locals and expressions are evaluated there. `frame_index` still lets you pick any frame.
- A logpoint prints and the run continues; each hit is recorded as a `log` observation. Probe messages are tagged internally so output is matched back to the right probe on every adapter.
- `break_on_exceptions` stops on uncaught exceptions and panics using the adapter's own exception filters.
- `error_output` (the failing output you are chasing) is normalized and looked up in the project's error memory (`.atlas/`), and any fix that worked for the same error before is shown and saved in the record.
- The reports are written to `.atlas/debug/<id>/report.md` next to `investigation.json`. Add `.atlas/` to `.gitignore` if you do not want them in version control.

## Safety

- **Permission.** Starting a session asks for permission because it runs the project's code. Evaluating expressions can run code too, so probes carrying expressions, conditions or log messages, `continue`, and `inspect` with expressions also ask, and the prompt shows the expressions. `verdict`, `report`, `stop` and `inspect` without expressions are low risk. Treat auto-approve modes accordingly: an approved debug session can evaluate code in the debuggee.
- **Bounded run.** The investigation has a wall-clock budget (default 10 minutes, ceiling 1 hour); when it runs out the debuggee is killed and the record is marked `timed_out`. A step budget (default 200 continues and steps, ceiling 1000) stops runaway exploration. Each `continue` waits at most 60 seconds (ceiling 10 minutes) for a stop; if nothing happens the program is **paused** so you can see where it is, which is how hangs and infinite loops are diagnosed. If it cannot be paused it is killed. The agent can only lower these limits per investigation, never raise them past the configured values.
- **No arbitrary attach.** Attaching to a running process by PID (Go and Python only) is off by default, requires `allow_attach`, refuses the agent's own process, its parent and system PIDs, and always asks the user with the PID in the prompt. Closing an attach session disconnects without killing the process.
- **Redaction.** Everything captured is redacted before it is stored or shown to the model, using three layers: the secrets registered with the vault for the session, the repository's credential scanner (token formats and keyword plus entropy; a flagged line is replaced whole), and variable-name heuristics (`password`, `token`, `api_key`, `secret`, `authorization`, `credential`, `cookie`, ... are masked whatever their value; `nil`, empty, booleans and counters such as `tokenCount` stay visible because they are facts, not secrets). Redaction happens at capture time, so the JSON and the report never contain the raw value.
- **Shutdown.** Open sessions are closed when the agent shuts down (`debugger.CloseAllRunners`, also called by the existing manager's `CloseAll`).

## Voice pair-debugging

When the voice assistant is enabled and a debug session is live, the user can ask by voice: "why is x nil here?", "where are we stopped?", "who called this?", "how are the hypotheses doing?". The `debug_ask` tool answers from the live debugger state in a few plain sentences, spoken-friendly (no markdown, code or lists):

- It reads the stopped program's location, evaluates variables the question mentions (names that match locals or look like code), lists nil or empty locals, the callers, and the hypothesis status. It never resumes or changes the program.
- If the program is running it says so; if the debugger is busy it answers immediately that it is busy instead of blocking the call.
- Secrets are redacted in answers too.
- The call may come from a different session than the one that started the investigation; if there is exactly one live investigation it is used.

The Go entry points for the voice gateway are `agent.AskLiveDebugger(ctx, sessionID, question)` and `agent.LiveDebuggerActive(sessionID)`.

## Configuration

`tools.live_debugger` (the `debugger` tool's `dlv_path` and `action_timeout` are reused):

| Option | Default | Meaning |
|---|---|---|
| `enabled` | `false` | Register `debug_investigate`. |
| `python_path` | auto | Interpreter that runs debugpy. |
| `node_path` | `PATH` | Node binary for js-debug. |
| `js_debug_path` | auto | `dapDebugServer.js` or a wrapper executable. |
| `max_runtime` | `10m` | Time budget of one investigation (max `1h`). |
| `step_wait` | `1m` | Longest wait for the next stop before pausing (max `10m`). |
| `max_steps` | `200` | Step budget (max `1000`). |
| `allow_attach` | `false` | Allow attach by PID. |
| `voice` | `true` | Register `debug_ask`. |

## Limits and known gaps

- Verified against Delve end to end (launch, `go test`, breakpoints, conditions, logpoints, pause, locals, evaluate, redaction). The debugpy and js-debug paths follow the DAP specification and are covered by protocol-level tests with a scripted adapter (handshake ordering, child sessions, reverse requests, launch failures), but they have not been run against live debugpy or js-debug installs in CI, so adapter-specific quirks may still need small fixes.
- js-debug runs the debuggee in a child DAP session announced by a `startDebugging` request; the client opens it, replays the breakpoints into it and makes it active. TypeScript needs compiled output or source maps that js-debug can resolve.
- One investigation is active per chat session. Multi-threaded or multi-process debuggees are inspected through the thread that stopped (the project's own frame is preferred).
- Delve cannot read variables of some goroutines paused inside tight compiler-optimized loops; the stack is still recorded and failed expressions are reported with the adapter's error. Prefer a probe in a function with a normal call structure when this happens.
- Killing the adapter at the time limit relies on the adapter's disconnect to terminate the debuggee; an adapter that ignores it can leave an orphaned debuggee on some platforms.
- Expression evaluation uses the language's own syntax and may have side effects; the permission prompt is the guard, not a deny-list.
