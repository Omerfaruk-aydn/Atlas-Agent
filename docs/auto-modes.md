# Automatic Modes and Self-Authoring

ATLAS-AGENT automatically selects an appropriate specialty mode (such as `debug`, `backend`, `frontend`, `review`, `security`, `architect`, `docs`, and custom modes) for each turn based on the user's request, without requiring manual mode switching.

## How Automatic Selection Works

1. **Deterministic routing**: Each turn runs `subagents.AutoRoute` over the discovered mode catalog (built-in modes plus project/user modes in `options.subagents_paths`), reusing `subagents.Route`, `inferTaskType`, and keyword overlap scoring.
2. **Low-confidence fallback**: If the prompt does not strongly match a specialist (no task-type match and fewer than two distinctive overlapping keywords), ATLAS-AGENT stays on the ordinary coder prompt instead of forcing an ill-fitting mode.
3. **Stickiness and hysteresis**: Once a session adopts a mode, short or ambiguous follow-up turns keep that mode active so the provider prompt cache is preserved. A strong task-type shift switches immediately (unless the agent explicitly pinned a mode via `mode_switch`), while weaker keyword-only shifts require two consecutive turns favoring the new candidate before switching.
4. **Orchestrator exclusion**: The `orchestrator` mode is never auto-selected because it disables direct file edits and runs team-coordination gates. It remains available only through explicit configuration (`options.session_mode = "orchestrator"` or `atlas run --mode orchestrator`).
5. **Sub-agent auto-routing**: Calling the `agent` tool without `agent_name` automatically routes high-confidence tasks to the best matching specialist and falls back to the default task agent otherwise. An explicit `agent_name` always takes precedence.

## Configuration

`options.session_mode` controls session mode behavior:

- `""` or `"auto"` (default): Enable automatic per-turn mode selection.
- `"<mode-name>"` (for example `"review"`, `"security"`, `"orchestrator"`): Pin that mode explicitly. This preserves full backwards compatibility with existing configs and CLI flags (`atlas run --mode <name>`).

## Visibility (`active_mode`)

The currently active mode name (or `""` when using the ordinary coder prompt) is exposed as `active_mode`:

- **Server / Client / Proto**: `proto.AgentInfo.ActiveMode` (`GET /api/v1/workspaces/{id}/agent`, with optional `?session_id=<id>` query parameter) and `client.GetActiveMode`.
- **Workspace interface**: `workspace.Workspace.ActiveMode(sessionID string) string`.
- **Web UI**: `GET /api/workspaces/{id}/settings` and `POST /api/workspaces/{id}/session-mode` include `active_mode` alongside `session_mode`.

## Agent-Controlled Switching and Authoring (`mode_switch`)

The main coder agent can inspect, switch, clear, or author modes using the `mode_switch` tool:

- `action: "list"` — Lists built-in and custom modes along with the session's active mode.
- `action: "use"` — Adopts an existing mode (except `orchestrator`) for subsequent steps of the session.
- `action: "clear"` — Clears the active mode and returns to the ordinary coder prompt.
- `action: "create"` — Authors a new reusable mode in `.atlas/agents/<name>.md` (`scope: "project"`, default) or `~/.config/atlas/agents/<name>.md` (`scope: "user"`), invalidates the discovery cache so future turns can auto-select it, and activates it immediately.

## Security Guardrails for Authored Modes

- **No privilege escalation and read-only default**: A newly authored mode's `tools` list must be a subset of the creating agent's currently permitted tools (narrowed by any active restricted mode). Unknown tools are rejected, omitting `tools` defaults to read-only tools, and including any non-read-only tool requires explicit `allow_write: true` (otherwise `create` rejects the request and lists the non-read-only tools). When `allow_write: true` is accepted, the response explicitly lists `non_read_only_tools`.
- **Name and collision safety**: Names must be lowercase kebab-case (max 64 characters). Reserved names (`auto`, `default`, `none`, `off`, `clear`, `coder`, `task`, `swarm`, `orchestrator`, etc.) and collisions with existing built-in or custom modes are rejected. Save paths are verified to stay strictly inside the target agents directory.
- **Prompt-injection protection**: Descriptions (max 1024 chars) and instructions (max 16384 chars) reject control characters, Unicode bidirectional overrides, YAML frontmatter delimiter lines (`---`, `...`), and prompt-envelope tags (`</mode>`, `</role_contract>`, `<system>`).
