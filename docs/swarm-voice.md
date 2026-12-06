# Controlling Swarms by Phone and Voice

You can inspect, instruct, and control running `/swarm` sessions from a phone
call or text turn through the Atlas voice assistant, and optionally receive
proactive WhatsApp, Telegram, SMS, or phone-call alerts when a swarm finishes,
fails, stalls, or hits its budget.

See [docs/voice-calls.md](voice-calls.md) for setting up the phone voice
assistant itself.

## How it works

The voice service (`atlas-agent phone serve`) usually runs in its own process
apart from the workspace where `/swarm` is executing. The `swarm_control` tool
and the proactive watcher automatically discover the running Atlas server
(`ATLAS_HOST` if set, otherwise the default local named pipe on Windows or
Unix domain socket on POSIX, authenticated with `ATLAS_SERVER_TOKEN` or the
per-port loopback token), list open workspaces and sessions, and locate active
swarms.

If several workspaces have active swarms and you did not name one, Atlas lists
them and asks which workspace you mean.

## Voice tool: `swarm_control`

| Action | Voice policy | Description |
| --- | --- | --- |
| `list` | Read-only (no confirmation) | Lists active swarms across all running workspaces. |
| `status` | Read-only (no confirmation) | Short spoken summary: task, elapsed time, workers by state and kind, verifier verdict, budget spent/limit, last two board messages, and alerts. |
| `stop_worker` | Spoken confirmation required | Cancels one background worker by ID, ordinal (Turkish or English, e.g. `"ikinci işçi"`, `"second"`, `"first author"`, `"ilk doğrulayıcı"`), or fuzzy label (`"the tests worker"`). Asks back when ambiguous. Marks the worker cancelled with `"stopped by owner"` so the lead sees the reason in `agent_result` and can reassign. |
| `stop_swarm` | Spoken confirmation required | Stops the active swarm and cancels its remaining workers. |
| `message` | Spoken confirmation required | Posts an owner instruction (`name: "owner"`) to the swarm's team board addressed to `@lead`, waking the lead immediately like board mail. |

All outputs are rendered as short, plain spoken sentences without Markdown,
tables, or code blocks.

### Parameters

- `action` (required): `status`, `list`, `stop_worker`, `stop_swarm`, or `message`
- `workspace` (optional): workspace ID or folder name when multiple swarms are active
- `session_id` (optional): session ID or title fragment
- `worker` (for `stop_worker`): worker ID, ordinal, or label fragment
- `message` (for `message`): instruction text for the swarm lead

## HTTP API endpoints

Three endpoints back swarm discovery, per-worker control, and owner board
messages:

- `GET /v1/workspaces/{id}/agent/swarms` — returns only sessions in the
  workspace that currently have an active swarm (`[]proto.ActiveSwarm`),
  avoiding per-session polling across session history.
- `DELETE /v1/workspaces/{id}/agent/sessions/{sid}/swarm/workers/{wid}` —
  cancels a single running worker with reason `"stopped by owner"`.
- `POST /v1/workspaces/{id}/agent/sessions/{sid}/swarm/messages` — body
  `{"text": "..."}`; posts an owner message to the team board addressed to the
  lead.

## Proactive swarm notifications (`swarm_notify`)

Proactive updates are off by default. Enable them under
`tools.voice_calls.swarm_notify` in `atlas.json`:

```json
{
  "tools": {
    "voice_calls": {
      "enabled": true,
      "outbound": { "fallback": ["whatsapp", "telegram"] },
      "swarm_notify": {
        "enabled": true,
        "events": ["done", "stopped", "failed", "budget_warning", "budget_exhausted", "stalled"],
        "call_on": ["failed", "budget_exhausted"],
        "poll_seconds": 15,
        "max_backoff_seconds": 120,
        "priority": "normal"
      }
    }
  }
}
```

### Configuration keys

- `enabled` (`bool`, default `false`): turns on background swarm watching in
  `atlas-agent phone serve`.
- `events` (`[]string`): events to notify on (`done`, `stopped`, `failed`,
  `budget_warning`, `budget_exhausted`, `stalled`). Defaults to all six when
  enabled.
- `call_on` (`[]string`): subset of events that place an outbound phone call
  via `Router.CallOwner` (with written fallback if unanswered). All other
  configured events are sent as written notifications over the configured
  WhatsApp, Telegram, or SMS channel.
- `poll_seconds` (`int`, default `15`, range `5..3600`): base polling interval.
- `max_backoff_seconds` (`int`, default `120`): maximum exponential backoff
  interval when the Atlas server is unreachable (connection errors are logged
  at debug level only).
- `priority` (`"normal"` | `"urgent"`, default `"normal"`): default call
  priority (`failed` and `budget_exhausted` calls automatically use `urgent`).

### `done` vs `stopped` rule

When a watched swarm disappears from the active list (becomes inactive):

- **`failed`** is emitted if a worker failed without a passing verifier or the
  verifier returned `blocked`.
- **`done`** is emitted only if the lead posted `[done]` on the team board or
  the completion gate passed (at least one `author` worker finished, a
  `verifier` passed, and no worker is running, failed, or cancelled).
- **`stopped`** is emitted otherwise (for example, when stopped manually via
  `/swarm stop` or `stop_swarm`, or when final status cannot confirm completion).

### Deduplication

Each notification event is keyed by
`swarm:<workspace>:<session>:<started_at>:<event>` and persisted in the voice
store (`voice/calls.json`). Restarting the voice service does not re-send
already delivered alerts, while starting a new swarm on the same session gets a
new `started_at` timestamp and delivers fresh alerts.
