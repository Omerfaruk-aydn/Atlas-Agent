# Swarm

`/swarm <task>` turns the current session into a coordinator (`@lead`) that
runs the task with parallel worker agents on a shared team board. The
coordinator plans, assigns disjoint files, collects results, has the
integrated result verified, and reports. It does not edit files or run project
commands itself.

It differs from [orchestrator mode](orchestrator-mode.md) in scope: the
orchestrator is a session mode you keep on, a swarm is one task you start and
stop.

## Using it

| Surface | Start | Status | Stop |
| --- | --- | --- | --- |
| Terminal (TUI) | `/swarm <task>` | `/swarm` or `/swarm status` | `/swarm stop` (or `off`, `clear`, `none`) |
| Web UI | `/swarm <task>` in the composer, or the Swarm dialog | Swarm dialog | Stop in the dialog, or `/swarm stop` |
| Desktop app | `/swarm <task>`, or the Swarm side panel | Swarm panel | Stop in the panel |
| HTTP API | `POST /v1/workspaces/{id}/agent/sessions/{sid}/swarm` with `{"task": "..."}` | `GET` on the same path | `POST` with `{"task": ""}` |

Stopping cancels every running worker and the coordinator's turn.

The status shows the task, the roster, every worker (author or verifier, its
state, run time, idle time and a verifier's verdict), the last board posts,
stall alerts, the worker limit and, when a cap is set, the budget.

## How a swarm works

1. **Size the task.** Work that does not split into independent slices runs
   with one author and one verifier; questions run with one read-only worker.
2. **Spec first.** The coordinator posts a `[spec]` on the board: goal,
   acceptance commands, shared interfaces and rules. Later `[interface]` and
   `[decision]` posts follow the same way. Tagged posts wake every member.
3. **Plan.** The coordinator writes `todos` with `depends_on`; when an item's
   dependencies are done, it is listed as ready in the coordinator's
   `<swarm_state>` block and started at once.
4. **Workers.** Each worker gets a short brief. A shared context block is
   prepended for it: the swarm task, the pinned board posts and a project
   overview computed once per swarm. The block is identical for every worker,
   so provider prompt caching can reuse it.
5. **Results.** Authors answer in JSON (`status`, `summary`, `files_changed`,
   `commands_run`, `risks`, `commit_message`, ...), verifiers with `verdict`,
   `checks_run` and `findings`.
6. **Verification in two stages** after the last author finished: a cheap
   `test` verifier runs the full build, lint and tests on the integrated tree,
   then, for non-trivial changes, a `review` verifier checks design and edge
   cases.
7. **Finish.** The coordinator posts `[done]` and reports what each worker
   delivered, the checks and their results, open findings and risks, and a
   proposed list of semantic commits. It never commits without permission.

While waiting on workers with `agent_result`, the coordinator also wakes when
a worker addresses `@lead` on the board.

## Reliability

- **Model fallback.** A worker that fails before doing any work because of a
  model or provider error (model not supported, auth, plan, quota, rate
  limit, 4xx) is retried once at once on another model. Its answer starts
  with `Retried on <model> after <error>`.
- **Escalation.** An assignment that failed `escalate_after` times runs on
  `escalate_model` next time.
- **Stall watchdog.** A worker that shows no progress (no streamed output, no
  tool call started or finished, no step) for `stall_minutes` is cancelled
  and reported on the board and in `<swarm_state>`. Inside a single tool
  call, such as a long build, it gets three times as long.
- **Adaptive worker limit.** The limit starts at 4 and moves between 2 and 8:
  down by one after a rate-limit failure, up by one after three successes in
  a row. `max_workers` fixes it instead.
- **Completion checks.** The `swarm_integration` gate sends the coordinator
  back when no verifier with a passing verdict ran after the last author
  finished (twice at most, then the gap is reported). The `swarm_finish`
  gate skips the remaining review rounds once a passing verifier covered the
  final state and the lead posted `[done]` after it. Both can be switched off
  with `harness.disabled_gates`.

## Settings

All settings are optional, under `options.swarm`:

```json
{
  "options": {
    "swarm": {
      "worker_model": "small",
      "verifier_model": "large",
      "escalate_model": "large",
      "escalate_after": 2,
      "budget_usd": 5,
      "budget_tokens": 3000000,
      "max_workers": 0,
      "stall_minutes": 10
    }
  }
}
```

| Setting | Meaning | Default |
| --- | --- | --- |
| `worker_model` | Model role or reference authors run on (`small`, `large` or a role name) | the specialist's own model; the coordinator's model when its role has none |
| `verifier_model` | Model role or reference `quality_only` verifiers run on | the specialist's own model |
| `escalate_model` | Stronger model an assignment moves to after repeated failures | `large` |
| `escalate_after` | Failures of one assignment before it escalates; negative turns it off | 2 |
| `budget_usd` | Spend cap for the whole swarm (coordinator and every worker) | no cap |
| `budget_tokens` | Token cap for the whole swarm: input, cache writes and output; cache reads are not counted | no cap |
| `max_workers` | Fixed worker limit, 1 to 8 | adaptive, 2 to 8 |
| `stall_minutes` | Minutes without progress before a worker is cancelled; negative turns it off | 10 |

A budget counts only what the swarm spent after it started, and survives a
restart. At 80% of a cap the coordinator is told to wrap up; at 100% no new
worker may start. Subscription plans bill no per-call cost, so on them use
`budget_tokens`.

Model options apply to named specialists (`agent_name`), which is how the
coordinator starts workers.

## Red team

Red/blue swarms add adversarial `"red"` workers between implementation and
final verification. A red worker attacks the code the authors just wrote using
mutation testing, fuzzing (native `go test -fuzz` with a short `-fuzztime` for
Go, or property/random tests for other languages), and adversarial inputs
(empty, huge, unicode, negative, nil, concurrency).

A red worker is mechanically restricted from editing product code: write,
edit, multiedit and patch tool calls are refused on any path outside test
files and fuzz corpora (`*_test.go`, `testdata/`, `*.test.*`, `*.spec.*`,
`__tests__/`, `test_*.py`, `*_test.py`, `tests/`, `src/test/`,
`fuzz/corpus/`), as well as any path escaping the workspace. Every real defect
is delivered as a failing test in the working tree plus structured JSON
(`verdict: "clean" | "findings"`, `findings[]`, `survived_mutants`).

### Configuration

In `atlas.json` under `options.swarm.red_team`:

```json
{
  "options": {
    "swarm": {
      "worker_model": "small",
      "verifier_model": "large",
      "red_team": {
        "enabled": true,
        "model": "large",
        "max_rounds": 2,
        "techniques": ["mutation", "fuzz", "adversarial"]
      }
    }
  }
}
```

If you configure your project with `atlasrc` (which has no `option swarm`
builtin yet), keep a small `atlas.json` alongside `atlasrc` with the
`options.swarm.red_team` block above — ATLAS-AGENT discovers and deep-merges
both files automatically:

```bash
# atlasrc (models, providers, hooks, general options)
model large anthropic claude-sonnet-4-5
# Place options.swarm.red_team in atlas.json next to atlasrc; both are merged.
```

| Setting | Meaning | Default |
| --- | --- | --- |
| `red_team.enabled` | Enable red/blue rounds before final verification | `false` |
| `red_team.model` | Model role or reference for red workers (`small`, `large`, or role name) | `verifier_model`, then the specialist's own model |
| `red_team.max_rounds` | Maximum red-to-blue fix rounds before allowing open findings in `[done]` | `2` |
| `red_team.techniques` | Subset of `["mutation", "fuzz", "adversarial"]` | all three |

### Red/blue loop

1. Author workers finish their slices and are integrated.
2. `@lead` starts a red worker (`red_team=true`, `run_in_background=true`).
3. If the red worker returns `verdict: "findings"`, `@lead` assigns each
   finding to an author (blue) worker to fix the bug and make the failing
   red-team test pass without deleting, skipping, or weakening it.
4. `@lead` runs another red worker, repeating until `verdict: "clean"` or
   `max_rounds` rounds have completed.
5. `@lead` runs the verifier stages on the final tree and posts `[done]`.

### Completion gate rule

When `options.swarm.red_team.enabled` is `true`, `swarmCompletionGate`
enforces two rules before `[done]` is accepted (can be disabled with
`harness.disabled_gates: ["swarm_red_team"]`):

1. **No deleted or skipped red-team tests.** Every `path::name` reported in
   any red worker's `findings[].test` must still exist in the workspace and
   must not be skipped/ignored (`t.Skip`, `test.skip`, `@pytest.mark.skip`,
   `#[ignore]`, `@Disabled`/`@Ignore`).
2. **Clean red run or documented max rounds.** Either a red worker started at
   or after the last author finished and returned `verdict: "clean"`, **or**
   at least `max_rounds` red workers completed and the lead's `[done]` board
   post (at or after the latest red worker finished) contains `open` and lists
   every remaining finding ID (for example `[done] Verified; open: RT-1, RT-2`).
