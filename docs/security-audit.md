# Security audit with proofs

`atlas-agent security audit [path]` audits a project you own. Its one rule:
a finding is **confirmed** only when a proof test in your project fails,
repeatably, for the reason the finding states. Everything else is reported
as **unconfirmed** and is never shown as confirmed.

Only audit code you own or are authorized to test. Proof tests are ordinary
tests in your project's language that run locally; the agent is instructed
to use in-process calls and temporary directories and never to touch the
network or paths outside the temporary directory. Review proof files like
any other code.

## Usage

```
atlas-agent security audit                # threat model, agent discovery, verify proofs
atlas-agent security audit ./internal/api # limit discovery to a directory
atlas-agent security audit --fix          # fix confirmed findings, re-verify
atlas-agent security audit --no-agent     # no model: re-verify the manifest, report static leads
atlas-agent security audit --json --fail-on high
```

Flags: `--fix`, `--no-agent`, `--skip-deps` (skip govulncheck), `--json`,
`--fail-on <severity>` (non-zero exit while a confirmed finding at or above
that severity is open; unconfirmed leads never fail the gate), `--model`,
`--proof-timeout`.

Agent passes run as `atlas-agent run --role security` child processes, so
they use your configured models and permission mode. The `security` role
and the `security_verify` tool are also available in normal sessions.

## How it works

1. **Threat model.** A deterministic per-language scan lists entry points
   (HTTP, CLI, env, files, deserialization), sinks (exec, SQL, file writes,
   outbound requests, dynamic eval, templates), trust boundaries and hotspot
   files for Go, Python, JavaScript/TypeScript, Ruby, PHP, Java/Kotlin, Rust,
   C#, Swift, Dart, Elixir, Zig, Solidity, Lua, Bash, C, C++, Scala,
   Groovy, F#, Visual Basic, Perl, R, Julia, PowerShell, Erlang, Clojure,
   Nim, Crystal, Haskell, HTML and CSS. Saved to
   `.atlas/security/threat-model.json`.
2. **Discovery.** The security agent reads the hotspots and, for each
   vulnerability, writes a proof test in the same language as the vulnerable
   code plus `.atlas/security/findings.json` with CWE, severity, attack path
   and remediation. The discovery prompt also includes the top code-review
   security playbooks ranked from recorded outcomes by the workspace playbook
   library (`security_playbook` / `atlas security playbook`); playbooks are
   guidance, never proof.
3. **Verification.** For every finding the proof must be a test file of a
   supported language inside the project, declare the named test, not fail
   unconditionally, compile/run with the project toolchain, fail on both of
   two runs, and mention `[<ID>]` in its failure output. Any status or
   evidence written in the manifest is discarded.

| Language | Proof file | `proof.test` | Runner |
| --- | --- | --- | --- |
| Go | `*_test.go` | `TestSecurityProof_<ID>` | `go test` |
| Python | `test_*.py` / `*_test.py` | function name or `Class::method` | built-in harness or pytest / unittest |
| JavaScript/TypeScript | `*.test.*` / `*.spec.*` | exact test title | `node --test`, Jest or Vitest (project-local) |
| Ruby | `*_test.rb` / `*_spec.rb` | method or example title | Minitest or RSpec |
| PHP | `*Test.php` | method name | PHPUnit |
| Java/Kotlin | `*Test.java` / `*Test.kt` | method or `Class#method` | Maven Surefire or Gradle |
| Rust | `tests/*.rs` | function name with `#[test]` | `cargo test --test` |
| C# | `*Test.cs` / `*Tests.cs` | method or `Class.method` | `dotnet test` |
| Swift | `*Test.swift` / `*Tests.swift` | method or `Class.method` | `swift test --filter` |
| Dart | `*_test.dart` | exact test title | `dart test` / `flutter test` |
| Elixir | `*_test.exs` | exact test title | `mix test path:line` |
| Zig | `*_test.zig` / `*Test.zig` | exact test title | `zig test --test-filter` |
| Solidity | `*Test.sol` / `*.t.sol` | function or `Contract::function` | `forge test --match-test` |
| Lua | `*_spec.lua` / `*_test.lua` | exact test title | `busted --filter` |
| Bash | `*.bats` | exact test title | `bats --filter` |
| C/C++ | `*_test.c` / `*Test.c` / `*_test.cpp` (etc.) | function, `Suite.name` or title | `ctest -R` (after `cmake --build`) or `meson test` |
| Scala | `*Spec.scala` / `*Test.scala` | exact title or method | `sbt testOnly` / Maven / Gradle |
| Groovy | `*Spec.groovy` / `*Test.groovy` | exact title or method | Gradle / Maven |
| F# | `*Test.fs` / `*Tests.fs` | method or `Namespace.Class.method` | `dotnet test --filter` |
| Visual Basic | `*Test.vb` / `*Tests.vb` | method or `Namespace.Class.method` | `dotnet test --filter` |
| Perl | `*.t` | subtest title or function | `prove -v` |
| R | `test-*.R` / `test_*.R` | exact `test_that` title | `testthat::test_file` via `Rscript` |
| Julia | `test_*.jl` / `*_test.jl` | exact `@testset` title | `julia --project=.` |
| PowerShell | `*.Tests.ps1` | exact Pester `It` title | `Invoke-Pester` (Pester 5 or 4, `pwsh`/`powershell`) |
| Erlang | `*_tests.erl` / `*_test.erl` | EUnit function name | `rebar3 eunit --module=` |
| Clojure | `*_test.clj` / `*_test.cljc` | deftest name or `ns/name` | `lein test :only` |
| Nim | `test_*.nim` / `*_test.nim` | exact `test` title | `nim c -r` |
| Crystal | `*_spec.cr` | exact `it` title | `crystal spec --example` |
| Haskell | `*Spec.hs` / `*Test.hs` | exact Hspec/Tasty title | `cabal test` / `stack test` |
| HTML/CSS | JS/TS test file: `*.spec.ts` / `*.test.ts` / `*.test.js` / `*.cy.ts` (never the `.html`/`.css` file itself) | exact test title | Playwright, Cypress, Vitest/Jest (jsdom), `node:test` |
4. **Other leads.** Existing static analysis (`security_scan`) and
   dependency advisories (govulncheck via `depaudit`) are added as
   unconfirmed findings, with CWE ids (CWE-798, 327, 295, 89, 78, 1395).
   A missing govulncheck is stated in the report, not hidden.
5. **Fix (`--fix`).** The baseline Go suite and every non-Go language suite
   present in the project are recorded, the agent fixes the confirmed
   findings, then each proof must be byte-identical (hash checked), now pass,
   and no previously passing test in any recorded suite may fail. Otherwise
   the finding is `fix_failed`. Proofs remain as regression tests.

## Output

`.atlas/security/report.md` and `report.json`, also printed. Sections:
confirmed, fix failed, fixed, unconfirmed (marked NOT demonstrated), then
trust boundaries and limits. Findings are ranked by status then severity.

## Limits

- Proofs are verified for Go, Python, JavaScript/TypeScript, Ruby, PHP,
  Java/Kotlin, Rust, C#, Swift, Dart, Elixir, Zig, Solidity, Lua, Bash, C,
  C++, Scala, Groovy, F#, Visual Basic, Perl, R, Julia, PowerShell, Erlang,
  Clojure, Nim, Crystal, Haskell and HTML/CSS when the corresponding toolchain
  (and, for JavaScript/TypeScript and HTML/CSS, the project's local test
  framework) is available. HTML/CSS findings are proven with a browser or DOM
  test in JavaScript/TypeScript: Playwright `*.spec.ts`, Cypress `*.cy.ts`, or
  Vitest/Jest/jsdom `*.test.ts`/`*.test.js`. Point `proof.file` at that test
  file; a `.html`/`.css` file is not a proof file and is rejected with a hint.
  Languages with no standard test runner stay unconfirmed and the report says
  so.
- C/C++ proofs and suites need an already configured build directory
  (`build/CTestTestfile.cmake` for CMake, or `build/meson-private` for
  Meson). The runner rebuilds with `cmake --build` before `ctest`; Meson
  rebuilds itself. Erlang requires `rebar.config`, Clojure requires
  `project.clj`, Clojure proof files must declare an `(ns ...)` form, and
  Elixir/Clojure/PowerShell suites/proofs run the containing module, class or
  test file and rely on the finding marker to tie a failure to the finding.
- Threat-model signals are pattern matches, not data-flow analysis.
- A proof that fails for the right reason shows the weakness exists; it
  does not size the real-world impact.
- Playbook generation rejects destructive or remote-execution guidance.
  Active dynamic tests still require `allow_active` in the workspace scope
  plus user permission for each run; static proofs run locally in the
  project and need no network.

## Reviewer model fallback

Playbook drafting and on-demand audits use the configured evaluator
reviewer when one exists. If no reviewer is configured, or its provider
rejects the model, the session model and then the configured fallback chain
are tried; the working model is adopted for later reviews so generation
works with zero extra configuration.

## Related security workflow

The code audit shares its learning layer with the dynamic security tools:

- **Adaptive playbooks.** `security_playbook` / `atlas security playbook`
  ranks built-in and workspace playbooks with UCB1 over recorded outcomes,
  records feedback (or credits triage `playbook` attribution once), suggests
  refinements and new playbooks for uncovered CWEs, and drafts candidates
  through the reviewer model that must pass deterministic evaluation (schema,
  safety lint, novelty, suggestion alignment) before promotion. Custom
  versions are archived for rollback; the selection benchmark is available
  with `atlas security playbook benchmark`.
- **Engagement plan.** `security_opplan` / `atlas security opplan` keeps
  phase-ordered objectives (recon, mapping, testing, validation, reporting)
  with prerequisites, rules-of-engagement status and expiry warnings,
  progress and next actions in `.atlas/security/opplan.json`.
- **Attack chains.** `security_results` action `chains` / `atlas security
  chains` derives confirmed asset → finding → weakness → impact chains,
  asset/impact correlations and per-asset blast radius.
- **Hardening.** Scopes can carry `authorized_by` / `expires_at` (expired
  windows block every check), active actions are written to the redacted
  `.atlas/security/audit.log`, and the workspace/process kill switch blocks
  runs, validation and proxied requests immediately (`atlas security
  kill-switch on|off`, `.atlas/security/KILL`, `ATLAS_SECURITY_KILL_SWITCH`).
- **Specialist roles.** `security-recon`, `security-mapper`,
  `security-tester`, `security-validator` and `security-reporter` are built-in
  subagents with restricted tool sets for each phase.
- **Desktop UI.** Settings → Security exposes the plan, playbook selection
  and feedback, candidates, attack chains, audit log and kill switch.
