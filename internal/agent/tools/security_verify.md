Verify the proof tests behind security findings in the audit manifest (`.atlas/security/findings.json`).

Each finding names a proof test in the user's own project. The proof language is inferred from the proof file: Go, Python, JavaScript/TypeScript, Ruby, PHP, Java/Kotlin, Rust, C#, Swift, Dart, Elixir, Zig, Solidity, Lua, Bash, C/C++, Scala, Groovy, F#, Visual Basic, Perl, R, Julia, PowerShell, Erlang, Clojure, Nim, Crystal, Haskell and HTML/CSS (via Playwright, Cypress or DOM tests in JS/TS) are supported. The tool validates the finding and proof source, runs the proof twice, and reports a status:

- `confirmed`: the proof runs, fails on every run, and its failure output names the finding id in square brackets, for example `t.Errorf("[V1] ...")`, `assert cond, "[V1] ..."` or `raise "[V1] ..."`.
- `unconfirmed`: anything else, with the reason (no proof, unsupported language, wrong test file naming, test not declared, does not compile or run, missing toolchain, passes, skipped, flaky, fails for an unrelated reason, fails unconditionally, file outside the project).

Supported proof conventions:
- Go: `*_test.go`, `Test...` function, run with `go test`.
- Python: `test_*.py` / `*_test.py`, plain `test_*` function (built-in harness) or `Class::method` / pytest.
- JavaScript/TypeScript: `*.test.*` / `*.spec.*`, test title from `node:test`, Jest or Vitest.
- Ruby: `*_test.rb` (Minitest) or `*_spec.rb` (RSpec).
- PHP: `*Test.php` (PHPUnit).
- Java/Kotlin: `*Test.java` / `*Test.kt` (Maven or Gradle, JUnit).
- Rust: `tests/*.rs` Cargo integration test with `#[test]`.
- C#: `*Test.cs` / `*Tests.cs` (`dotnet test`).
- Swift: `*Test.swift` / `*Tests.swift` (`swift test --filter`, SwiftPM).
- Dart: `*_test.dart`, exact test title (`dart test` or `flutter test`).
- Elixir: `*_test.exs`, exact ExUnit test title (`mix test path:line`).
- Zig: `*_test.zig` / `*Test.zig`, exact test title (`zig test --test-filter`).
- Solidity: `*Test.sol` / `*.t.sol` (`forge test --match-test`, Foundry).
- Lua: `*_spec.lua` / `*_test.lua`, exact busted test title.
- Bash: `*.bats`, exact `@test` title (`bats --filter`).
- C/C++: `*_test.c` / `*_test.cpp` (or `*Test.*`), function, GTest `Suite.name` or Catch2 title; configured CMake/CTest or Meson build directory (the runner rebuilds first).
- Scala: `*Spec.scala` / `*Test.scala` (ScalaTest title or JUnit method; sbt/Maven/Gradle).
- Groovy: `*Spec.groovy` / `*Test.groovy` (Spock title or JUnit method; Gradle/Maven).
- F#: `*Test.fs` / `*Tests.fs` (`dotnet test --filter`).
- Visual Basic: `*Test.vb` / `*Tests.vb` (`dotnet test --filter`).
- Perl: `*.t` (subtest title or function name; `prove -v`).
- R: `test-*.R` / `test_*.R`, exact `test_that` title (`testthat` via `Rscript`).
- Julia: `test_*.jl` / `*_test.jl`, exact `@testset` title (`julia --project=.`).
- PowerShell: `*.Tests.ps1`, exact Pester `It` title (`Invoke-Pester`, Pester 5/4).
- Erlang: `*_tests.erl` / `*_test.erl`, EUnit function name (`rebar3 eunit`).
- Clojure: `*_test.clj` / `*_test.cljc`, deftest name or `ns/name` with an `(ns ...)` form (`lein test :only`).
- Nim: `test_*.nim` / `*_test.nim`, exact `test` title (`nim c -r`).
- Crystal: `*_spec.cr`, exact `it` title (`crystal spec --example`).
- Haskell: `*Spec.hs` / `*Test.hs`, exact Hspec/Tasty title (`cabal test` or `stack test`).
- HTML/CSS: no `.html`/`.css` proof file; prove with a JS/TS browser or DOM test (`*.spec.ts` Playwright with `--grep`, `*.cy.ts` Cypress, or `*.test.ts`/`*.test.js` Vitest/Jest/jsdom) and point `proof.file` at it.

Use it while writing proofs to check a proof fails for the right reason before reporting the finding. The status is always computed from the test result; any status written into the manifest is ignored. Never describe a finding as confirmed unless this tool says so.

Parameters: `finding_id` limits the check to one finding; `manifest` overrides the manifest path.
