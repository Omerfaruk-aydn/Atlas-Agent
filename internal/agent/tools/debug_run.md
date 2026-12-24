Run one bounded diagnostic step in the workspace debug lab and attach its
evidence to a case (auto-creating a case when omitted for analyze, logs, repro,
command, scan, environment, dap). Every run is stored under `.atlas/debug/runs/`
with timing, redacted output, evidence ids and artifacts. Commands are bounded
by timeout and output limits; secrets are redacted before storage.

Actions:
- `symbolize`: resolve addresses against a workspace-relative ELF, PE/COFF or
  Mach-O binary using Atlas's native DWARF and Go pclntab reader (no external
  addr2line/nm/llvm-symbolizer). Provide `file` plus `addresses` (hex
  `0x...`, `module+0x...`, or decimal) and/or `text` containing `0x`
  addresses; set `base` when addresses are runtime addresses from a relocated
  module. Returns resolved function, source file/line/column, inline frames
  and project markers.
- `minidump`: parse a workspace-relative `.dmp` file natively (no external
  minidump_stackwalk/symbol server): extracts system info, exception record,
  modules, threads, stack memory, unwinds the crash thread (frame pointer or
  bounded stack scan) and symbolizes frames whose module binary is in the
  workspace or a `paths` search directory. Produces a bounded trace, analysis,
  hashed evidence, artifact and case links.
- `analyze`: parse inline `text` or a workspace-relative `file` as an error or
  stack trace. Detects Go, JavaScript/TypeScript, Python, Java/Kotlin, .NET,
  Rust, C/C++ (including sanitizers), Ruby and PHP formats; extracts frames,
  marks project frames, attaches bounded source context, matches failure
  signals, computes a stable `B-...` signature and proposes unverified
  hypotheses/next steps.
- `logs`: aggregate log `text` or `file` into severity counts, normalized
  message templates, error groups, minute buckets, correlations (request/trace
  ids), failure signals and a signature. Works with text and JSON-lines logs.
- `repro`: run `argv` (preferred) or `shell` as a reproduction. `expected_exit`
  defaults to any nonzero exit; `failure_marker` must appear in the output for
  the failure to count as reproduced. Records exit code, duration, redacted
  output artifact and analysis.
- `command`: run `argv` or `shell` and capture redacted output, exit code,
  duration and failure analysis without the reproduction verdict.
- `git`: rank suspect commits touching files from the case stack/root cause or
  `paths` (optional `since`) and blame the failing lines. Requires a git repo.
- `bisect`: automated `git bisect` between `good` and `bad` revisions using
  the failure-predicate command (`argv`/`shell`: exit 0 = good, 125 = skip,
  other nonzero = bad). Refuses a dirty tracked working tree (Atlas state files
  are ignored) or an existing bisect; always runs `git bisect reset`.
- `scan`: bounded source scan for high-signal bug patterns (swallowed errors,
  async forEach, mutable default args, blocking-on-Task, unchecked unwrap,
  unsafe C string functions, etc.) with optional `categories` filter. Results
  are advisory leads, never confirmed bugs.
- `environment`: collect OS/arch, git branch/commit/dirty state, installed
  toolchain versions, manifest files and relevant environment variable names
  (values omitted).
- `dap`: import an existing `debug_investigate` investigation by
  `investigation_id` (list them with `debug_results` action `dap_list`):
  observations become hashed evidence, hypotheses and verdicts are carried
  over with their evidence links, and a confirmed root-cause verdict becomes a
  confirmed root cause only when backed by imported observation evidence.
  Live-debugger frames that carry only an instruction pointer are symbolized
  natively against optional `paths` binaries (or a workspace binary target).
- `verify`: run the post-fix reproducer against `case_id` (default expected
  exit 0). Passes only when the exit code matches, `failure_marker` is absent
  and the case's failure signature does not reappear; records verification
  evidence and sets the case status accordingly. Failures reopen a fixed or
  verified case for investigation.

Outputs are Markdown summaries with evidence ids, artifact paths, hashes and
findings; inspect stored state with `debug_results`. Follow the evidence:
record observations first, decide hypotheses with evidence ids, and never claim
a root cause or fix that the stored runs do not support.
