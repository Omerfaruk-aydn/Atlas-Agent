Find, derive, and check invariants for changed or specified functions, generate property-based/fuzz tests, and prove whether existing and new tests catch regressions via mutation testing. Prefer this tool over writing invariant or property tests by hand: it runs every candidate in an isolated copy against real mutants, flags violated invariants on the original code as findings, and installs only tests that kill new mutants (reported as a mutation score delta).

## When to use

- Whenever asked to find, derive, check, or verify invariants or properties of a function, or to check whether existing tests would catch regressions.
- After changing or adding functions, to harden them with property-based or fuzz tests that catch real defects instead of tests that merely execute lines.
- Before opening a pull request, to attach evidence of test strength (the JSON report is stable and machine-readable).

## Workflow

1. `analyze`: detects changed functions from `git diff` against `base` (default `HEAD`, untracked files count as fully changed) or from the explicit `functions` list, derives candidate invariants, and returns a run `id`. Writes only under `.atlas/invariants/<id>/`.
2. `generate` (optional): pass `id` and your own `proposals`. You write invariants the heuristics cannot guess (for example "the result never contains the separator" or "Parse(Format(x)) preserves ordering"). The forge only validates them. Staged test files appear under `.atlas/invariants/<id>/staged/`. Nothing is written into the project yet.
3. `validate`: mutates the changed functions in a throwaway copy of the project, runs the existing tests plus the candidates against every mutant, keeps the smallest set of tests that kill new mutants, and installs those next to the code. Existing files are never overwritten (a numeric suffix is used instead).
4. `report`: returns the stored report for `id` (or the latest run).

## Heuristic invariants

Round trip (`Decode(Encode(x)) == x`, for encode/decode, marshal/unmarshal, compress/decompress, pack/unpack, escape/unescape, quote/unquote, format/parse and similar pairs), idempotence (`f(f(x)) == f(x)` for normalize, clean, sort, dedup and similar names), monotonicity (clamp, level, round and similar), length relations (filter and truncate never grow; map and reverse preserve length; pad and join never shrink), sorted output that is a permutation of the input, commutativity (add, max, merge, union and similar), and no panic on arbitrary input.

Languages: Go (native `testing.F` fuzz targets plus seeded random-loop tests), Python (hypothesis, pytest) and TypeScript (fast-check with vitest or jest, only when the project depends on them).

## Writing proposals

A proposal is `{function, name, description, code, imports}`.

- Go: `code` holds `TestForge...(t *testing.T)` or `FuzzForge...(f *testing.F)` functions, plus optional helpers named `forge...`. Do not include a package clause or imports; list import paths in `imports` (`testing` is added for you). The code must call the function under test. `os/exec`, `syscall` and `unsafe` are refused.
- Python: pytest functions named `test_forge_*` using hypothesis; the import of the function is added for you.
- TypeScript: `test('forge <name>', ...)` calls; the import of the function is added for you.

A proposal is rejected when it does not compile, fails on the original code (this is reported as a finding: either a real bug or a wrong invariant), never calls the function, holds for every mutant (vacuous), or only kills mutants that existing tests already kill (redundant).

## Result shape

Every function in the report has `invariants[]`, `tests_added[]`, `mutants_total`, `killed_before`, `killed_after` and `survived[]` (plus `score_before`, `score_after`, `score_delta`). `survived[]` lists the mutants no test killed, with line, operator and description: use them to write a better proposal.

## Parameters

- `action` (required): `analyze`, `generate`, `validate` or `report`.
- `id`: run id returned by `analyze`; required for `generate` and `validate`.
- `base`, `paths`, `functions`: change selection (`analyze`). `functions` entries are `Name`, `Recv.Name` or `path/file.go:Name`.
- `proposals`: agent-written invariants (`generate`).
- `max_functions` (default 8), `max_mutants_per_function` (default 24), `timeout_seconds` (default 300): bounds. A run that hits the time budget reports `status: "partial"` and skipped mutants.
- `dry_run` (`validate`): validate and score but install nothing into the project.

## Safety and limits

- Mutants only ever exist in a temporary copy of the project, removed however the run ends (error, panic or cancellation). The project tree only receives the final new test files.
- `validate` runs the project's tests many times and needs permission.
- Existing tests are taken from the same package (Go) or project (Python, TypeScript). If they do not pass on the original code, no score is computed and a warning is returned.
- Some surviving mutants are equivalent (the change cannot alter behavior); the score is a lower bound.
