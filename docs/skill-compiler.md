# Watch Me Once: Skill Compiler

The Skill Compiler lets you perform a browser, Windows desktop, or Atlas bang-mode terminal flow once by hand and compile it into a parametric, deterministic workflow plus a discoverable `SKILL.md` that replays with **zero LLM tokens**.

If the target UI changes later (UI drift), only the failing step is handed to the agent with the recorded intent, a screenshot, and a DOM excerpt. Once repaired, the new selector is written back to the workflow with a version bump and diff so future runs are deterministic again.

## Supported Surfaces

- **Browser** (`source: "browser"`): Injects a lightweight DOM event recorder into the active Atlas browser session (via `Eval` and `Page.addScriptToEvaluateOnNewDocument`) capturing navigations, clicks, inputs, selects, form submits, and special keys with an ordered selector fallback chain (`data-testid` -> `role + accessible name` -> `aria-label` -> `id` -> `name` -> `text` -> `CSS`).
- **Windows Desktop** (`source: "desktop"`): Captures Windows UI Automation (UIA) element paths (`application`, `window_title`, `automation_id`, `role`, `name`, `element_path`) using the existing `internal/computer` automation backend.
- **Terminal** (`source: "terminal"`): Captures bang-mode shell commands persisted as `message.ShellCommand` entries in the current Atlas session between `start` and `stop`. Terminal replay is disabled by default and requires `allow_terminal_replay: true` in configuration.

## How to Use

Use the `skill_recorder` tool:

1. **Start recording**:
   ```json
   {"action": "start", "source": "browser", "name": "create-invoice"}
   ```
2. **Perform the flow once by hand** in the browser (or desktop window). Check progress any time with:
   ```json
   {"action": "status"}
   ```
3. **Stop recording**:
   ```json
   {"action": "stop"}
   ```
   Events are saved under `.atlas/skill-compiler/recordings/<recording_id>.json`.
4. **Compile the recording**:
   ```json
   {"action": "compile", "recording_id": "rec-20261204-202208", "workflow_id": "create-invoice"}
   ```
   Compilation performs:
   - **Noise removal**: drops `hover`, `mousemove`, `mouseover`, `scroll`, `focus`, `blur`, duplicate navigations, and redundant pre-fill clicks.
   - **Keystroke merging**: collapses consecutive `input` and character `keydown` (including `Backspace`) events on the same field into a single `fill` step.
   - **Parameter inference**: detects emails, dates, integers, currency amounts, IDs, and user text and turns them into typed `internal/workflows.Parameter` entries with `${param_name}` placeholders.
   - **Secret protection**: converts password inputs, secret-named fields, API keys, JWTs, and vault-protected values into `vault_fill` steps referencing `vault://<origin>/<credential-id>`.
   - **Verification steps**: inserts URL, title, and element-visibility wait/assert steps.
   - **Outputs**:
     - `.atlas/skill-compiler/workflows/<id>.workflow.json` (deterministic replay plan + version snapshots `.v<N>.json` and diffs `.v<N>.diff.json`)
     - `.atlas/workflows/<id>.json` (shareable `internal/workflows.Recipe`)
     - `.atlas/skills/<skill-name>/SKILL.md` (discoverable via `internal/skills`)
5. **Replay deterministically (zero LLM tokens)**:
   ```json
   {"action": "replay", "workflow_id": "create-invoice", "params": {"email": "billing@acme.test", "quantity": "5"}}
   ```
6. **List recordings and compiled workflows**:
   ```json
   {"action": "list"}
   ```

## Configuration

`SkillCompilerOptions` (defined in `internal/config/skill_compiler.go`):

| Option | Default | Description |
| --- | --- | --- |
| `enabled` | `true` | Enables the `skill_recorder` tool. |
| `storage_dir` | `.atlas/skill-compiler` | Project-relative directory for recordings, workflows, snapshots, diffs, and repair screenshots. |
| `workflows_dir` | `.atlas/workflows` | Project-relative directory for `internal/workflows.Recipe` JSON files. |
| `skills_dir` | `.atlas/skills` | Project-relative directory for generated `SKILL.md` directories. |
| `allow_terminal_replay` | `false` | Allows deterministic execution of recorded terminal commands. |
| `auto_repair_on_drift` | `true` | Hands failed steps to the repair agent on UI drift and persists a versioned diff. |
| `max_steps_per_workflow` | `64` | Maximum compiled steps per workflow. |
| `step_timeout_ms` | `10000` | Default per-step replay timeout in milliseconds. |

## Safety & Limits

- **No raw secrets on disk**: Password fields (`type="password"`, UIA `password: true`), secret-named fields (`password`, `token`, `api_key`, `secret`, `cvv`, `ssn`), secret-shaped values (`sk-...`, `ghp_...`, `AKIA...`, JWTs), and values registered in `internal/vault` are redacted immediately during recording and compiled into Atlas vault references.
- **Sensitive-session screenshots**: When `vault.Sensitive(sessionID)` is active, drift-repair screenshots are suppressed and DOM excerpts are redacted via `vault.Redact`.
- **Path containment**: Recording and workflow IDs must match `^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`. All storage paths are validated to stay inside the project root and symlinks are refused.
- **Cross-origin browser recording**: In-page `sessionStorage` buffering preserves events across same-origin navigations; cross-origin navigations require draining or CDP script re-injection.
