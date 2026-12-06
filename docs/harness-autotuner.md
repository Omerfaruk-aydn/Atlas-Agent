# Harness auto-tuner

Atlas can tune its own harness for one repository. It looks at the requests that went badly in that repository, replays them
in disposable copies under different harness settings, and keeps a setting only when the evidence says it is better. Off by
default.

## What it does

1. **Corpus.** The tuner takes the failure corpus of the repository (requests that ended with unmet checks or unresolved
   findings; each case records the request, a git commit and the checks that judged it). Each case becomes a replayable bench
   task: the project as it was before the request, the request as the prompt, the checks as the judge. A task is kept only if
   its check fails on the starting files, every time, so it measures real work. Replays are built from git objects into
   `<data_dir>/harness/tune/suite`; the live working tree is never read for execution or written to. The sandbox location is
   checked not to be, or contain, the working tree.
2. **Variants.** A bounded search over real configuration knobs: first one factor at a time, then pairs of the most promising
   single changes. Knobs: disabling gates (`gate.evaluator`, `gate.contract`, `gate.advisor`, `gate.goal_judge`,
   `gate.escalator`, `gate.victory_audit`, `gate.open_issues`), `harness.red_green`, `harness.victory_audit`,
   `harness.evaluator_repair`, context and masking options, `harness.no_progress_steps`, `harness.observation_keep_recent`,
   `defer_tool_schemas`, `evaluator.max_rounds` and the router thresholds (only when a fast model exists). Every variant is
   validated against the real config types before any model runs. Knobs you set in `atlas.json` or `.atlas.json`, and the ones
   in `pinned`, are never touched. Less-tested knobs go first, so successive weekly runs cover the whole catalog.
3. **Evaluation.** Each variant runs paired against the current settings on the same tasks, with repeats, interleaved attempt
   by attempt, through the existing evaluation engine (`atlas eval improve`): success rate, cost, tokens, latency, a paired
   sign test and a bootstrap interval over tasks. The tuner adds no statistics of its own.
4. **Decision.** A variant is eligible only when
   - it is significantly better (sign test and interval agree) and its success rate is not lower; or
   - success is statistically tied, it is at least `min_savings_percent` cheaper per run (tokens when no cost is reported), it
     is not worse on more tasks than it is better, the lower bound of its score difference is within 10 points, and it is not
     more than 50 percent slower.

   Fewer than 6 paired tasks or fewer than 3 valid runs per task is "insufficient", never adopted. A lower success rate always
   blocks adoption, whatever else improved.
5. **Confirmation.** Screening many variants invites a lucky winner, so the best eligible variant is run once more on fresh
   attempts and must be eligible again. Only then is it adopted (or kept as a pending proposal).
6. **Adoption.** The winner is written to `.atlas/tuned.json`; every adoption and rollback is appended to
   `.atlas/tuned.history.jsonl` with the knob-by-knob diff, the report id and the evidence.

## Budget

A run stops the moment any limit is crossed, including in the middle of an evaluation (a partial evaluation is discarded, never
used). Limits: `max_tokens` (default 2,000,000), `max_cost_usd` (5), `max_minutes` (120), `max_variants` (8, pairs included),
`max_pairs` (2). Before each evaluation the remaining budget is checked against the observed cost per run, with room reserved
for the confirmation run. The report states what was spent and what stopped the run.

## Use

Tool `harness_tune` (actions):

- `status`: configuration, next scheduled run, corpus size, the tuned profile, a pending proposal.
- `run`: start a run (background by default; `wait: true` to block; `adopt: true` to write a confirmed winner at once).
  Budget arguments can only lower the configured budget.
- `history`: every adoption and rollback with diffs and evidence.
- `adopt`: apply the pending proposal. Refused if the profile changed since.
- `rollback`: undo the latest adoption not yet undone; repeat to walk back. `revision: "<id>"` restores a state from `history`,
  `revision: "none"` clears every tuned override.

`run`, `adopt` and `rollback` ask for permission. Rolling back is also possible by hand: deleting `.atlas/tuned.json` returns the
project to exactly its configured behaviour.

## Configuration

```json
{
  "options": {
    "harness_autotune": {
      "enabled": true,
      "model": "provider/model",
      "allow_tools": true,
      "interval_days": 7,
      "auto_adopt": true,
      "repeats": 3,
      "min_tasks": 6,
      "max_tasks": 12,
      "max_variants": 8,
      "max_pairs": 2,
      "max_tokens": 2000000,
      "max_cost_usd": 5,
      "max_minutes": 120,
      "min_savings_percent": 10,
      "knobs": [],
      "pinned": []
    }
  }
}
```

- `enabled` turns on the weekly schedule. The scheduler starts a run when it is due and Atlas is idle; a run that did not
  complete is retried after a day at the earliest. With `auto_adopt` false, scheduled runs only leave a pending proposal.
- `model` is required. `allow_tools` must be true for meaningful results: the agent has to edit and run commands inside the
  disposable copies. Those commands still run on this machine.
- Without enough valid tasks (`min_tasks`, at least 6) nothing is run and nothing is spent.

## How the tuned profile applies

`.atlas/tuned.json` is a config file the loader merges below the project's own `atlas.json`, `.atlas.json` and atlasrc, so
anything you set explicitly wins. It holds `overrides` (the source of truth) and a derived `options` object.

## Limits

- Results hold for the configured model, this corpus and these repeats. A changed model can change the best settings.
- The corpus is the failure corpus: it measures hard, previously failing work, not the average request. Cases without a commit
  or checks cannot be replayed and are skipped. The check of a mined task is known to fail at the start, not to be passable.
- Hidden tests derived from a case's end state were not written by a person.
- Settings made in an atlasrc script are not visible to the auto-pinning; list them in `pinned`.
- A knob reset returns to its documented default, not to a value your global configuration may set.
- Evaluation runs real model calls; small corpora make most variants "insufficient" by design.
