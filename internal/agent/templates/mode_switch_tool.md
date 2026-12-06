Inspect, switch, clear, or author specialty modes for the current session.

Atlas selects an appropriate specialty mode automatically based on the user's request. Use this tool when you want to inspect the mode catalog, intentionally adopt a different specialty for the next steps of this session, return to the ordinary coder prompt, or create a new reusable mode when no existing mode fits a recurring specialized workflow.

## Actions

- `list`: List all available built-in and custom modes with their names, descriptions, and whether one is currently active in this session.
- `use`: Wear an existing mode for subsequent steps of this session. Provide `name` and a concise `reason`. The `orchestrator` mode requires explicit user configuration and cannot be activated via `mode_switch`.
- `clear`: Clear the active mode and return to the ordinary coder prompt. Provide an optional `reason`.
- `create`: Author and immediately activate a new custom mode definition saved as Markdown with YAML frontmatter.
  - `name` (required): lowercase kebab-case identifier (letters, digits, single hyphens, max 64 chars). Cannot collide with any existing built-in or custom mode, nor use reserved names (`auto`, `default`, `none`, `off`, `clear`, `coder`, `task`, `swarm`, `orchestrator`).
  - `description` (required): concise description (max 1024 chars) used for automatic routing on future turns.
  - `instructions` (required): Markdown guidance for the mode (max 16384 chars). Must not contain control characters, YAML frontmatter delimiters (`---`), or prompt-envelope closing tags (`</mode>`, `</role_contract>`, `<system>`).
  - `tools` (optional): subset of tools you are currently permitted to use. Unknown tools or tools outside your current permissions are rejected. Defaults to read-only tools when omitted.
  - `allow_write` (optional, default `false`): must be set to `true` when `tools` includes any non-read-only tool; otherwise `create` rejects the call and lists the non-read-only tools. Even with `allow_write: true`, tools remain bounded by your current permissions.
  - `preferred_skills` (optional): up to 8 kebab-case skill names to prefer when this mode is active.
  - `scope` (optional): `project` (default, saved in `.atlas/agents/<name>.md`) or `user` (saved in `~/.config/atlas/agents/<name>.md`).

## Notes

- When the user explicitly pinned `options.session_mode` in configuration or via `--mode`, `use` and `clear` report that the user's explicit mode remains in effect.
- Newly created modes immediately invalidate the discovery cache so they participate in automatic mode selection on subsequent turns.
