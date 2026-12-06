# Ghost Users (`ghost_users`)

Ghost Users spawns synthetic persona sub-agents that drive your web application in a real browser and report UX, accessibility, layout, copy, performance, and functional bugs with screenshot evidence.

## Availability & Isolation

- Registered on the `coder` agent only when the `browser` tool is enabled and allowed.
- Each persona runs as an isolated sub-agent in parallel (bounded by `max_concurrent_sub_agents`) and is tracked in the shared background-runs registry so status, waiting, and cancellation work through `agent_result`.
- **Strict read-only workspace isolation:** Persona sub-agents are restricted by code-level tool filtering to `browser` plus read-only workspace inspection tools (`view`, `glob`, `grep`, `ls`, `inspect_file`, `image_compare`, `lsp_symbols`, `lsp_definition`, `lsp_references`, `git_status`, `git_diff`, `git_log`). They never receive `edit`, `multiedit`, `write`, `bash`, MCP, or delegation tools.

## Safety Rules

- **Target URL restriction:** Only `http://`, `https://`, and `file://` URLs are accepted. Only target a URL explicitly named by the user, or a local URL (`localhost`, `127.0.0.1`, or `file://`).
- **No real credentials or payments:** Persona prompts enforce using obvious synthetic test data only (`ghost.tester@example.com`, `TestPass123!`) and stopping immediately before any real payment, purchase, account deletion, or irreversible action.

## Parameters

| Parameter | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `url` | `string` | Yes | — | Target `http://`, `https://`, or `file://` URL. |
| `personas` | `string[]` | No | `["novice", "impatient", "keyboard_only", "mobile"]` | Built-in persona names and/or `"custom: <description>"` entries (max 8). |
| `goals` | `string[]` | No | Exploratory | Tasks each persona should attempt (e.g. `["sign up", "find pricing"]`). When omitted, personas explore the primary flows. |
| `max_steps_per_persona` | `integer` | No | `40` | Step budget per persona sub-agent (range `5`–`100`). |
| `viewport` | `object` | No | Per-persona default | Optional override `{width, height, mobile, device_scale_factor}` applied to all personas. |
| `background` | `boolean` | No | `false` | Run asynchronously and return a background run ID immediately; check status, wait, or cancel via `agent_result`. |

## Built-in Personas

| Persona | Default Viewport | Focus |
| --- | --- | --- |
| `novice` | `1280x800` | Reads labels literally, hesitates on ambiguous controls, checks onboarding, copy clarity, and error messages. |
| `impatient` | `1440x900` | Skims pages, double-clicks CTAs, uses Back/refresh mid-flow, and measures page load and interaction latency. |
| `keyboard_only` | `1280x800` | Uses keyboard only (`Tab`, `Shift+Tab`, `Enter`, `Space`, arrows, `Escape`); checks focus rings, skip links, and keyboard traps. |
| `screen_reader` | `1280x800` | Uses the accessibility tree (`snapshot`, `observe`, `find`); checks labels, `alt` text, headings, landmarks, and live regions. |
| `mobile` | `375x812` (mobile, 3x DPR) | Checks touch target sizes (`<44px`), horizontal overflow, clipping, and zoom restrictions. |
| `adversarial` | `1280x800` | Probes inputs with empty values, 500+ char strings, Unicode/RTL, emoji, HTML/script strings, negative/extreme numbers, and double submits. |
| `custom: <description>` | `1280x800` | Adopts the supplied description as the persona's behavioral profile. |

## Report Format & Artifacts

All artifacts are written under `<workdir>/.atlas/ghost-users/<run-id>/`:

```text
.atlas/ghost-users/<run-id>/
  report.md
  report.json
  <persona>/
    shot-001.png
    shot-002.png
```

- **Screenshots:** Every screenshot returned by a persona's `browser` tool is automatically saved under `<run-id>/<persona>/shot-NNN.png`.
- **Deduplication & ordering:** Findings across personas are merged when they share the same normalized URL and selector, or have matching/highly similar titles (Jaccard similarity ≥ 0.65). Merged findings keep the highest severity, record all personas that hit the issue, retain all unique screenshot links, and are sorted by severity (`blocker` → `major` → `minor` → `polish`), then affected persona count, category, and title.
- **`report.md`:** Run metadata, severity breakdown, per-persona summary table, and detailed findings with numbered steps, expected vs. actual behavior, and relative screenshot links.
- **`report.json`:** Machine-readable JSON containing `run_id`, `url`, `started_at`, `finished_at`, `goals`, `summary`, `personas[]`, and `findings[]`.

## Example

```json
{
  "url": "http://127.0.0.1:3000",
  "personas": [
    "novice",
    "keyboard_only",
    "screen_reader",
    "mobile",
    "custom: colorblind analyst comparing pricing plans"
  ],
  "goals": [
    "find pricing",
    "create a free test account"
  ],
  "max_steps_per_persona": 35
}
```

To run asynchronously while continuing other work:

```json
{
  "url": "http://127.0.0.1:3000",
  "background": true
}
```

Then collect the final report or stop the run with `agent_result`:

```json
{
  "id": "agent-1234abcd",
  "wait": true
}
```
