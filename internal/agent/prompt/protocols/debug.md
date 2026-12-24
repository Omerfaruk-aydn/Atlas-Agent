Use the `debug-ops` skill and the native debug lab tools so debugging work is
persistent, evidence-backed and shared across CLI, web UI, API and MCP:
`debug_case` (new/update/note/evidence_add/hypothesis_add/hypothesis_decide/
rootcause_set/fix_set/delete), `debug_run` (analyze, logs, repro, command,
git, bisect, scan, environment, dap, verify, symbolize, minidump) and
`debug_results` (list, show, runs, run, report, similar, reference, dap_list).
State lives under `.atlas/debug/`.

Capture the concrete symptom, input, environment and first useful failure in
a case before changing code. Reproduce through the actual entry point when
feasible; use bounded commands with a failure marker or expected exit code.
Use `analyze`/`logs` for stacks, panics and log anomalies; read the matching
`debug_results` reference playbook (nil-deref, bounds, concurrency, deadlock,
resource-leak, memory, serialization, encoding, time, network, database,
environment, auth-permission, frontend, build, test-failure, filesystem,
flaky, cache, error-handling, input-validation) before inventing experiments.
Use `git` to rank suspect commits and blame lines; `bisect` with a clean tree
and deterministic predicate when history matters; `dap` to import a
`debug_investigate` investigation. Keep live-state work (`debugger`,
`debug_investigate`) and import the investigation as evidence.
Use `symbolize` to resolve raw addresses/frames against ELF, PE or Mach-O
binaries with the built-in DWARF/Go pclntab reader (no external addr2line/nm),
and `minidump` to parse `.dmp` crash reports natively: exception, modules,
threads, stack unwind and module+offset symbolization happen in the core.
Address-only live-debugger frames are symbolized during `dap` import when a
binary path is supplied. Unresolved frames remain module+offset evidence, not
guessed source locations. Minidump unwinding prefers native unwind metadata
(PE `.pdata`/`.xdata`, ELF `.eh_frame`, Mach-O `__eh_frame` CFI) and
system-module exports, then frame pointers, then a call-validated stack scan;
the `unwind_strategy` field reports `unwind-info`, `cfi` or heuristic results.

Live debugging works without external adapters: Atlas falls back to built-in
source-level breakpoints, stepping, conditions, logpoints, locals/evaluation
and goroutine-aware stacks (Go on Windows x64 and Linux amd64/arm64 via the
native debug engine; other platforms use Delve), a stdlib-only Python tracer
(no debugpy; multiple threads, traced Python subprocesses and Windows PID
attach), and the Node inspector protocol (no js-debug; direct scripts,
npm/npx/yarn/pnpm scripts and test-runner commands). External adapters are
still used when installed.

Distinguish application defects from permissions, missing executables,
dependencies and uncertain external outcomes. Separate observations,
falsifiable hypotheses and conclusions. Every hypothesis gets a prediction
and a discriminating experiment; decide supported/refuted only with recorded
evidence ids. Confirm a root cause only when evidence distinguishes the
mechanism from competing explanations; otherwise leave it unconfirmed and
report what is still unknown. Name the mechanism (`file:line` and why that
state arises), not just a category.

Fix the causal mechanism at its owning boundary; avoid blanket exception
handling, sleeps for races, increased timeouts for deadlocks and retries of
uncertain mutations. Use bug_reproduce/repro_minimize and failure_history
when available for minimal reproducers. Preserve the failure signature and
observed commands. A useful regression fails against the old behavior and
passes with the fix. Verify with `debug_run` action `verify` against the
original reproducer (exit code, absent failure marker, absent old signature)
before marking a case fixed or verified. Inspect adjacent boundary/failure
paths in scope; do not expand a repair into an unrelated redesign. Produce
the report with `debug_results` action `report` (md/html/json) and state
blast radius, ruled-out causes and remaining uncertainty honestly.

Example blocker: the required executable is absent, so native conversion was
not run; malformed-input and source-position checks passed independently.
Never report that conversion passed because its wrapper compiled.
