# Desktop settings

The desktop app exposes the settings requested by the Antigravity-style
settings screen. The screen is split into three groups and is searchable from
the sidebar.

## Preferences

- **General** – interface language.
- **Appearance** – colour theme and motion.
- **Chat** – turn folding, thinking rows and automatic summarisation.
- **Notifications** – separate switches for finished runs, permission
  requests and questions, a minimum run duration, the system notification
  sound and a test notification. Preferences live in `prefs.json` and are
  applied by the main process.
- **Keyboard shortcuts** – existing shortcut editor.
- **Import** – conversations from other agents (see below).

## Chat import

Local sources are discovered on the server under the current user's home
directory:

| Source | Location | Format |
| --- | --- | --- |
| Claude Code | `~/.claude/projects` | `*.jsonl` |
| Codex CLI | `~/.codex/sessions` | `*.jsonl` |
| Gemini CLI | `~/.gemini/tmp/**/chats` | `*.json` |

Exported files are detected from their contents and can be chosen from the
desktop file dialog (`conversations.json` or `*.jsonl`, up to 32 MB):

- Claude / Claude Desktop data export (`chat_messages` array)
- ChatGPT data export (`mapping` conversation tree)
- Atlas export (`format: "atlas.export"`, or an array of sessions)
- Claude Code JSONL and Codex rollout JSONL

Each imported conversation becomes a normal Atlas session tagged
`imported` and `imported:<source>`. Tool-only turns and subagent sidechains
are skipped; user and assistant prose is preserved in order. The original
files are never modified.

API (through the server and gateway):

- `GET /api/workspaces/{id}/import/sources`
- `GET /api/workspaces/{id}/import/conversations?source=claude-code`
- `POST /api/workspaces/{id}/import` with `{source, ids}`
- `POST /api/workspaces/{id}/import/upload` with `{filename, content}`

## Agent

- **Models & usage** – model roles, provider accounts and workspace usage
  totals (`GET /api/workspaces/{id}/usage`).
- **Permissions** – permission modes, computer control (`/computer-use`) and
  the session/agent mode picker. Changing modes while a run is active is
  rejected by the server.
- **Browser** – search engine, password saving and address autofill; browsing
  data clearing and browser import dialogs; embedded passwords, addresses,
  history and extensions management.
- **Agents** – list, create, customise and delete sub-agents through
  `GET/POST /api/workspaces/{id}/agents` and `DELETE .../agents/{name}`;
  project and user scopes are supported. The access section documents that
  sub-agents never inherit the plan or Living Specs ledgers and explicit
  grants stay read-only.
- **Customizations** – MCP server list with live states, enable/disable,
  add/edit/delete, OAuth authorization flow and tool refresh; skills browser
  with content viewer; language server status with start/stop controls.
- **Environments** – OS, runtime, server and workspace paths, detected
  toolchains (`envprobe`), the toolchain-detection option
  (`options.harness.environment`) and daemon status.
- **Remote control** – existing pairing flow.

## System

- **Projects** – current folder, git branch/dirtiness, data directory,
  project config presence, recent projects, project model/session-mode
  overrides (`scope: "workspace"`) and project instructions/initialization.
- **Running** – background shell jobs with live output and stop control;
  daemon/Mission Control status, queue stats, jobs with pause/resume/retry,
  cancel, delete, result and log tail.
- **Developer** – app/core/Electron/server versions, gateway connection,
  paths, debug logging flags and diagnostics copy/save (credentials and CSRF
  tokens are excluded).
- **Account** – provider account list with primary/disable/remove actions and
  local workspace information.
- **About** – existing version summary.

## Main-process additions

The desktop bridge adds `window.atlas.pickFile({ title, extensions })` for
bounded text file import (32 MB), passes `silent` to native notifications and
reports `userData` and `logs` paths in `appInfo()`.
