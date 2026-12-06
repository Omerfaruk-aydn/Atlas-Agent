# Invariant Forge

Invariant Forge derives invariants for the functions you changed, turns them into
property-based tests, and proves the tests are meaningful with mutation testing.
A generated test is kept only if it kills mutants of the changed code that the
existing tests did not kill. The result is measurably stronger tests, reported as
a mutation score delta.

It is exposed to the agent as the `invariant_forge` tool. The engine lives in
`internal/invariantforge` and has no dependency on the agent.

## What it does

1. **Change detection.** Changed functions come from `git diff -U0` of the working
   tree against a base revision (default `HEAD`). Untracked files count as fully
   changed. Hunks are mapped to function declarations; the Go code graph
   (`internal/codegraph`) adds the in-package callers of each function.
   Alternatively, name functions explicitly (`Name`, `Recv.Name` or
   `path/file.go:Name`).
2. **Invariant derivation.** Deterministic heuristics first, then proposals written
   by the agent (see below).
3. **Generation.** Test files are written next to the code, in the language's
   own style. Existing files are never overwritten.
4. **Mutation validation.** The changed functions are mutated in a disposable copy
   of the project. The forge keeps the smallest set of generated tests that kill
   mutants the existing tests miss.

## Heuristic invariants

| Invariant | Triggered by | Property |
|---|---|---|
| round trip | encode/decode, marshal/unmarshal, serialize/deserialize, compress/decompress, pack/unpack, encrypt/decrypt, escape/unescape, quote/unquote, format/parse, dump/load, wrap/unwrap, to/from (types must line up) | `Decode(Encode(x)) == x` |
| idempotent | `T -> T` named normalize, clean, canonical, trim, sort, dedup, lower, upper, sanitize, abs, clamp, round, ... | `f(f(x)) == f(x)` |
| monotonic | numeric `-> ` numeric named clamp, level, bucket, scale, floor, ceil, round, cap, limit, rank, ... | `a <= b  =>  f(a) <= f(b)` |
| length relation | slice/string in and out. Filter, dedup, truncate, take: not greater. Map, reverse, sort, copy: equal. Pad, join, repeat, append: not smaller | `len(f(x)) <=, ==, >= len(x)` |
| sorted output | result slice, named sort, order, rank, asc, desc, top, ... (also in-place `Sort*(xs)`) | output ordered, and a permutation of the input for sort/order |
| commutative | `(T, T) -> R` named add, sum, mul, max, min, gcd, merge, union, and, or, ... | `f(a, b) == f(b, a)` |
| no panic / no exception | any function whose parameters can be generated | the call does not panic or raise |

Heuristics are name-gated on purpose: a property that is false for the function's
real contract only produces noise. When one is wrong anyway, validation catches it
(it fails on the original code, see Findings).

Supported parameter types. Go: integers, floats, `string`, `bool`, `byte`, `rune`,
slices of those, and local named types over them. Python: `int`, `float`, `str`,
`bytes`, `bool`, `list[int|float|str]`. TypeScript: `number`, `string`,
`boolean`, `number[]`, `string[]`.

## Generated tests

**Go** (`<file>_forge_test.go`, same package): for every invariant a check function
holding the property, a `TestForge_<ID>` that runs 400 seeded random inputs, and a
`FuzzForge_<ID>` native fuzz target with seeds (run it with
`go test -fuzz FuzzForge_<ID>`). Names are checked against the package scope and
suffixed on collision.

**Python** (`test_<module>_forge.py`): hypothesis `@given` tests named
`test_forge_<ID>`. Requires `hypothesis` and `pytest`.

**TypeScript** (`<file>.forge.test.ts`): fast-check properties titled
`forge <ID>`. Used only when `package.json` depends on `fast-check` and on `vitest`
or `jest`.

If the destination file already exists, a numeric suffix is used
(`codec_forge2_test.go`). Files are created with exclusive-create semantics, so a
concurrent writer cannot be overwritten either.

## Agent-proposed invariants

The agent writes invariants the heuristics cannot guess. The forge never trusts
them; it validates:

- The code parses, declares only `TestForge*` / `FuzzForge*` functions (plus
  `forge*` helpers), has the right signatures, does not collide with existing
  names and does not import `os/exec`, `syscall` or `unsafe`.
- It calls the function under test (otherwise: *vacuous: never calls the function
  under test*).
- It compiles and passes on the original code. A property that fails on the original
  is not installed; it is reported as a **finding** (a bug, or a wrong invariant).
- It kills at least one mutant. A property that holds for every mutant is rejected as
  *vacuous*; one that only kills mutants already killed (by existing tests or by
  earlier forge tests) is rejected as *redundant*.

## Mutation operators

Restricted to the changed functions, deterministic, and sampled round-robin over
operators up to `max_mutants_per_function`:

| Operator | Examples |
|---|---|
| `arithmetic` | `+` and `-`, `*` and `/`, `%` to `*` |
| `comparison` | `<` to `>=`, `==` to `!=` |
| `boolean` | `&&` and `\|\|`, `true` and `false`, removing `!` |
| `return_value` | returned number to `0`, string to `""`, bool negated, pointer/slice/map/error to `nil` |
| `boundary` | `<` to `<=`, integer constant `n` to `n+1` and `n-1`, character literal to the next character |
| `statement_deletion` | call statements, assignments, `x++` (never for-loop clauses) |

Go mutants are generated from the AST. Python and TypeScript use a scanner that
skips strings and comments. Mutants that do not compile are counted as
`invalid_mutants` and excluded from the score. A mutant that makes tests time out
counts as killed. Some survivors are equivalent mutants (no observable change), so
the score is a lower bound.

## Safety

- Mutants only exist in a temporary copy of the project (for Go: `go.mod`, `go.sum`
  and the main-module packages the tests depend on; for other languages a filtered
  copy). The copy is removed on success, error, panic and cancellation. The original
  tree is never mutated, so there is nothing to restore.
- The project tree only receives the final new test files, created exclusively and
  listed in `.atlas/invariants/<id>/installed.json`.
- Every run is time-bounded (`timeout_seconds`, default 300; each test run 30 s).
  When the budget runs out the report has `status: "partial"` and skipped mutants
  are counted in `skipped_mutants`.
- `validate` executes the project's tests many times and asks for permission in the
  agent. `analyze`, `generate` and `report` only write under `.atlas/invariants/`.
- `validate` refuses to run when a function's source file changed since `analyze`.
- If the existing tests are already red, no score is computed and a warning
  explains why.

## Tool: `invariant_forge`

| Parameter | Used by | Meaning |
|---|---|---|
| `action` | all | `analyze`, `generate`, `validate`, `report` |
| `id` | generate, validate, report | run id from `analyze` (`report` defaults to the latest) |
| `base`, `paths`, `functions` | analyze | what to analyze |
| `proposals` | generate | `{function, name, description, code, imports}` |
| `max_functions`, `max_mutants_per_function`, `timeout_seconds` | all | bounds (8, 24, 300) |
| `dry_run` | validate | score but install nothing |

Typical flow: `analyze`, optionally `generate` with proposals, then `validate`.
Surviving mutants in the validate result show where a hand-written proposal would
add the most.

## Reports and the stable JSON shape

Each run lives in `.atlas/invariants/<id>/`:

- `state.json`: run state (used between actions).
- `staged/`: the rendered candidate files (after `generate`).
- `report.json`, `report.md`: the latest report.
- `installed.json`: test files installed into the project.

`report.json` is the interface for other tools (for example a proof-carrying pull
request). `schema_version` is bumped only on breaking changes.

```json
{
  "schema_version": 1,
  "id": "20261204-153012-4ca9",
  "root": "/abs/project",
  "base": "HEAD",
  "status": "validated",
  "started_at": "2026-12-04T15:30:12Z",
  "duration_ms": 41873,
  "functions": [
    {
      "function": "Encode",
      "file": "codec/codec.go",
      "language": "go",
      "signature": "func Encode(s string) string",
      "start_line": 6,
      "end_line": 22,
      "callers": ["EncodeAll (codec/all.go)"],
      "invariants": [
        {
          "id": "EncodeDecodeRoundTrip",
          "kind": "round_trip",
          "description": "Decode(Encode(x)) == x",
          "source": "heuristic",
          "status": "kept",
          "reason": "kills mutants the existing tests did not kill",
          "tests": ["TestForge_EncodeDecodeRoundTrip", "FuzzForge_EncodeDecodeRoundTrip"]
        }
      ],
      "tests_added": [
        {
          "name": "TestForge_EncodeDecodeRoundTrip",
          "file": "codec/codec_forge_test.go",
          "invariant_id": "EncodeDecodeRoundTrip",
          "kind": "property",
          "new_kills": 4
        }
      ],
      "mutants_total": 12,
      "killed_before": 7,
      "killed_after": 11,
      "invalid_mutants": 1,
      "skipped_mutants": 0,
      "survived": [
        { "id": "a1b2c3d4", "line": 14, "operator": "boundary", "description": "replace character 'n' with 'o'" }
      ],
      "score_before": 0.5833,
      "score_after": 0.9167,
      "score_delta": 0.3334
    }
  ],
  "summary": {
    "functions": 1, "invariants": 3, "tests_added": 2, "tests_rejected": 2,
    "mutants_total": 12, "killed_before": 7, "killed_after": 11,
    "score_before": 0.5833, "score_after": 0.9167, "score_delta": 0.3334
  },
  "findings": [
    { "function": "SortedCopy", "invariant_id": "SortedCopySorted", "description": "...", "output": "..." }
  ],
  "warnings": []
}
```

Field notes:

- `invariants[].status`: `candidate` (analyzed or generated, not yet validated),
  `kept` or `rejected`. `reason` explains a rejection: does not compile, fails on
  the original code, vacuous, redundant, no mutants, invalid proposal, time budget.
- `tests_added[].new_kills` is the number of previously surviving mutants that test
  newly kills when it is selected.
- `killed_*` count killed mutants among `mutants_total` valid mutants. `survived`
  lists the mutants still alive after the added tests.
- Scores are fractions in `[0, 1]`, rounded to four decimals.
- `status` is `analyzed`, `generated`, `validated` or `partial`.
- `findings` are properties that fail on the original code.

Go API for consumers: `invariantforge.LoadReport(root, id)`,
`invariantforge.ListRuns(root)` and the `Report` type.

## Limits

- Existing tests are taken from the same Go package (or the whole Python/TypeScript
  project). Tests in other Go packages that would also kill a mutant are not seen, so
  `killed_before` can be understated.
- Go generation handles functions and methods on zero-value receivers; generic
  functions are mutated but no tests are generated for them.
- Python and TypeScript need their tooling installed (`pytest` and `hypothesis`;
  `vitest` or `jest` and `fast-check`). TypeScript validation runs in a copy under
  `.atlas/invariants/<id>/` so `node_modules` resolves from the project root.
- Mutation testing runs the package tests once per mutant. Keep
  `max_mutants_per_function` low on slow suites.
