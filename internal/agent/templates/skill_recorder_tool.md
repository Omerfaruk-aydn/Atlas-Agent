Record a user flow once (browser, Windows desktop, or Atlas bang-mode terminal), compile it into a parametric deterministic workflow plus a discoverable `SKILL.md`, and replay it with zero LLM tokens — falling back to an agent repair step only on UI drift.

## Actions

- `start`: Begin recording events. Supports `source` (`browser`, `desktop`, `terminal`, or `mixed`), optional `recording_id`, `name`, `window_id`, and `application`.
- `stop`: Stop the active recording, drain captured events, and persist the timestamped log under `.atlas/skill-compiler/recordings/<recording_id>.json`.
- `status`: Show whether a recording is currently active and how many events have been captured.
- `compile`: Compile a persisted `recording_id` into:
  - A deterministic workflow (`.atlas/skill-compiler/workflows/<workflow_id>.workflow.json`) with noise removed, keystrokes merged, typed parameters inferred, secrets converted to Atlas vault references, and state assertions inserted.
  - A shareable `internal/workflows` recipe (`.atlas/workflows/<workflow_id>.json`).
  - A discoverable `SKILL.md` (`.atlas/skills/<skill-name>/SKILL.md`).
- `list`: List persisted recordings and compiled workflows with their versions, parameters, and vault references.
- `replay`: Deterministically replay a compiled `workflow_id` with `params` using zero LLM tokens. If a step fails due to UI drift, only that step is handed to the repair agent with its recorded intent, screenshot, and DOM excerpt; the repaired selector is saved back with a version bump and diff so future runs are deterministic again.

## Safety rules

- Password inputs, secret-named fields, API tokens, and vault-protected values are **never** written raw to recordings, workflows, recipes, or `SKILL.md`; they are compiled into Atlas vault references (`vault://...`).
- All recording and workflow IDs are strictly validated and confined inside the project's `.atlas/` directory.
- Terminal replay is disabled by default unless explicitly enabled in configuration.
