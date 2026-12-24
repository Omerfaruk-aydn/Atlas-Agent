---
name: debug-ops
description: "Run evidence-backed debugging like a senior debugger with Atlas native tools (debug_case, debug_run, debug_results): persistent bug cases, trace/log analysis, bounded reproduction commands, suspect commit ranking, automated git bisect, DAP investigation import, native DWARF/Go symbolization, minidump crash parsing, source bug-pattern leads, environment snapshots, verification and reports."
---

# Debug operations: systematic root-cause engineering

Use this skill whenever something is broken and the cause is not yet
proven: crashes, panics, failing tests, wrong behavior, intermittent flakes,
production errors or a log anomaly. Every surface (CLI, web UI, agent tools,
REST API, MCP) shares the same state under `.atlas/debug/`. The agent is
expected to drive the full loop: capture the symptom, gather evidence,
form falsifiable hypotheses, run discriminating experiments, prove the root
cause, apply the minimal fix and verify it against the original reproducer.

## Epistemic discipline

1. **Observation != hypothesis != conclusion.** Stack traces, logs, command
   output and source snippets are observations. A hypothesis is a falsifiable
   statement about the mechanism. A root cause is confirmed only when specific
   evidence IDs distinguish it from competing explanations.
2. **Never fabricate evidence.** Use `debug_run` or `debug_case evidence_add`
   so observations are redacted, bounded, hashed with SHA-256 and get stable
   `E-...` ids. The same evidence is deduplicated.
3. **Decide hypotheses with evidence.** `hypothesis_decide` requires a summary
   and at least one evidence id for `supported` or `refuted`. `inconclusive`
   is honest when evidence is missing.
4. **Confirm root causes only with evidence.** `rootcause_set` with
   `confirmed: true` requires evidence IDs; without proof keep it unconfirmed
   and say so. Name the mechanism (`path:line` and why that state arises), not
   a category.
5. **Verify fixes against the original failure.** Use `debug_run` action
   `verify` with the original reproducer or a regression command. A passing
   run with a changed reproducer is not verification of the original bug.
6. **No symptom suppression.** Do not add sleeps, blanket recovery/retries,
   widened catches or longer timeouts without a demonstrated mechanism.

## Tool loop

1. **Intake** (`debug_case` action `new`): record title, summary, severity,
   language, component, environment, revision, `repro_command`, `trigger`,
   `expected`, `actual` and exact `error` text/stack trace. The case gets a
   stable `B-...` signature so recurrences group together.
2. **Orient** (`debug_run` + `debug_results`):
   - `debug_run` `environment` snapshots OS/arch, git branch/commit/dirty,
     toolchains, manifests and env var names (values omitted).
   - `debug_run` `analyze` parses Go, JS/TS, Python, Java/Kotlin, .NET, Rust,
     C/C++ sanitizer, Ruby and PHP traces; attaches project frames, bounded
     source context, failure signals, ranked suspects, suggested hypotheses
     and next steps.
   - `debug_run` `logs` aggregates text/JSON-lines logs into severity counts,
     normalized templates, error groups, minute buckets, request/trace
     correlations and signals.
   - `debug_run` `symbolize` resolves raw addresses against a workspace
     ELF/PE/Mach-O binary with the native DWARF and Go pclntab reader; pass
     `addresses` and/or `text` with `0x` addresses and `base` for relocated
     runtime addresses. Returns function, source file/line, inline frames and
     project markers without external addr2line/nm.
   - `debug_run` `minidump` parses a workspace `.dmp` natively (exception,
     modules, threads, stack unwind, module+offset and DWARF/Go symbolization
     when module binaries are present) and creates trace evidence and a case.
   - `debug_run` `scan` finds high-signal code leads (advisory only).
   - `debug_results` `reference` shows the expert playbook for the detected
     category; `debug_results show` reviews the case evidence; `dap_list`
     finds existing `debug_investigate` sessions.
3. **Hypothesize** (`debug_case` `hypothesis_add`): write 1-3 falsifiable
   statements with a prediction (what must be observed if true) and a
   discriminating experiment. Prefer the cheapest experiment that separates
   competing causes.
4. **Experiment**:
   - `debug_run` `repro`: bounded command with `expected_exit` and/or
     `failure_marker`; output is redacted and stored as evidence + artifact.
   - `debug_run` `command`: capture a bounded diagnostic command without a
     reproduction verdict.
   - `debug_run` `git`: rank suspect commits touching stack/root-cause files
     and blame failing lines.
   - `debug_run` `bisect`: automated clean-tree-only `git bisect` between
     `good` and `bad` using the failure-predicate command (exit 0 = good,
     125 = skip, other nonzero = bad); always resets. Never bisect with a
     dirty tracked tree.
   - `debug_run` `dap`: import a `debug_investigate` investigation; its
     observations become evidence, its hypotheses and verdict carry evidence
     links and a confirmed root-cause verdict requires observation evidence.
     Address-only live-debugger frames are symbolized natively when binary
     `paths` are supplied.
   - Use `debugger` for live breakpoints or `debug_investigate` for
     hypothesis-driven DAP sessions (Go/Python/Node) when live state is needed;
     import the investigation afterward. No external adapter is required:
     when dlv/debugpy/js-debug are absent Atlas uses its built-in native Go
     debugger (Windows x64 and Linux amd64/arm64; breakpoints, stepping,
     conditions, logpoints, locals/evaluation, goroutine stacks, attach), a
     stdlib Python tracer (threads, traced Python subprocesses, Windows PID
     attach) and a Node inspector backend (direct scripts, npm/npx/yarn/pnpm
     scripts and test runners). On macOS and other Go architectures Delve is
     still required.
   - `debug_run` `minidump` prefers native unwind metadata (PE `.pdata`/`.xdata`,
     ELF `.eh_frame`, Mach-O `__eh_frame` CFI) and system module exports before
     frame-pointer/validated stack-scan fallbacks.
5. **Decide** (`debug_case` `hypothesis_decide`): supported/refuted with
   evidence ids and summary; refuted hypotheses stay recorded as ruled out.
   Add notes for ruled-out conditions and environment differences.
6. **Root cause & fix** (`debug_case` `rootcause_set`, `fix_set`): record
   mechanism, category, file:line, function, commit and causal chain; confirm
   with evidence. Record the minimal fix, changed files and regression test.
7. **Verify & report** (`debug_run` `verify`, `debug_results` `report`):
   verify exit code, absence of the failure marker and absence of the old
   signature; passing verification marks the case verified. Render `md`,
   `html` or `json`; use `similar` to link duplicate signatures.

## Reference playbooks

`debug_results` action `reference` (or `atlas debug reference`) covers:
nil-deref, bounds, concurrency, deadlock, resource-leak, memory,
serialization, encoding, time, network, database, environment,
auth-permission, frontend, build, test-failure, filesystem, flaky, cache,
error-handling, input-validation. Each entry has symptoms, checks,
discriminating experiments and pitfalls. Read the relevant playbook before
inventing experiments.

## Agent tools

- `debug_case`: `new`, `update`, `note`, `evidence_add`, `hypothesis_add`,
  `hypothesis_decide`, `rootcause_set`, `fix_set`, `delete`. Mutations ask
  permission.
- `debug_run`: `analyze`, `logs`, `repro`, `command`, `git`, `bisect`,
  `scan`, `environment`, `dap`, `verify`, `symbolize`, `minidump`. Validates
  inputs before permission.
- `debug_results`: read-only `list`, `show`, `runs`, `run`, `report`,
  `similar`, `reference`, `dap_list`.

## Operator CLI reference

- `atlas debug case new "Title" --severity high --language go --error-file err.txt --component api`
- `atlas debug analyze err.txt --case <id>` / `atlas debug logs app.log --case <id>`
- `atlas debug repro <id> --failure-marker "nil pointer" -- go test ./... -run TestX`
- `atlas debug repro <id> --shell "npm test -- auth" --expected-exit 1 --failure-marker "TypeError"`
- `atlas debug git <id>` / `atlas debug bisect <id> --good v1.2 --bad HEAD -- go test ./... -run TestX`
- `atlas debug scan --case <id>` / `atlas debug environment --case <id>`
- `atlas debug symbolize app.exe 0x1400a6880 --case <id>` / `atlas debug minidump crash.dmp --path dist --case <id>`
- `atlas debug dap list` / `atlas debug dap import <dbg-id> --case <id>`
- `atlas debug evidence add <id> --kind source --summary "..." --excerpt "..."`
- `atlas debug hypothesis add <id> "statement" --prediction "..." --test-plan "..."`
- `atlas debug hypothesis decide <id> h1 --status supported --confidence 80 --summary "..." --evidence E-...`
- `atlas debug rootcause set <id> --summary "..." --mechanism "..." --category nil-deref --file x.go --line 12 --confirmed --evidence E-...`
- `atlas debug fix set <id> --summary "..." --files x.go --applied`
- `atlas debug verify <id> -- go test ./... -run TestX`
- `atlas debug report <id> --format md|html|json --output report.md`
- `atlas debug similar <id>` / `atlas debug reference nil-deref`
- `atlas debug mcp --allow-write --root <workspace>` (MCP tools `debug_case`, `debug_run`)

## Guardrails

- Commands run with a timeout (default 60s, max 300s), output cap and
  redaction; reproduction commands must be safe to run. Do not replay
  destructive production operations to get a repro.
- `git bisect` refuses tracked uncommitted changes (Atlas `.atlas/` state is
  ignored) and an existing bisect; it always resets, but you should still
  mention the checked-out revision range and culprit with its files.
- Bisect only with a deterministic failure predicate that distinguishes the
  bug from setup failures; do not count unrelated crashes as reproduction.
- Evidence excerpts, outputs and source snippets are redacted; still avoid
  pasting unrelated secrets into notes or commands.
- If the mechanism remains unproven, report the narrowest established
  boundary, what was ruled out and the next discriminating experiment.
