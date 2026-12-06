Tune Atlas's own harness for this repository, measured on this repository's recorded work, and manage the result.

The tuner mines the repository's failure corpus (requests that ended with unmet checks or findings, each with the commit and checks needed to replay it) into replayable tasks. It A/B tests a bounded set of real configuration variants (gates on or off, red-green flow, tool deferral, router thresholds, evaluator rounds, and similar) against the current settings on those tasks, in disposable copies. It never runs against the live working tree. A variant is adopted only when it wins significantly without lowering the success rate (or is clearly cheaper at equal success) and the win repeats on a fresh confirmation run. Adoption writes `.atlas/tuned.json`, which the configuration loader applies; every adoption is logged and reversible.

## Actions

- `status`: configuration, schedule, corpus size, the tuned profile in force, pending proposal. Spends nothing.
- `run`: start a tuning run. It spends real model tokens inside the configured budget (tokens, money, wall time), so only run it when the user asked for tuning. By default it runs in the background and returns an id; check or wait with `agent_result`. Set `wait: true` to block until it finishes. A run that finds a confirmed winner keeps it as a pending proposal unless `adopt: true` is set.
- `history`: the log of every adoption and rollback with the knob-by-knob diff and the evidence.
- `adopt`: apply the pending proposal from the last run. Refused if the profile changed since the proposal was made.
- `rollback`: undo the most recent adoption that has not been undone. Pass `revision` to restore a specific revision from `history`, or `none` to clear every tuned override.

## Rules

- Needs a configured model (`harness_autotune.model`) and `harness_autotune.allow_tools`; without them a run cannot produce meaningful results and says so.
- Fewer than the minimum number of valid corpus tasks means no run happens and nothing is spent. Say so instead of retrying.
- Knobs set explicitly in `atlas.json` or `.atlas.json`, and the `pinned` list, are never changed.
- Report the numbers from the tool result (success rate, cost and latency change, how many tasks improved or worsened, budget spent). Do not claim a win that the report does not show.
- Use `adopt` and `rollback` only on the user's request. They change the project's effective configuration.
