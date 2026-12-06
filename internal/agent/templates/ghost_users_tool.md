Run synthetic "ghost user" persona sub-agents against a web application in a real browser to discover UX, accessibility, layout, copy, performance, and functional bugs with screenshot evidence.

## When to use

- After implementing or modifying a web UI, to test real user flows from multiple perspectives before shipping.
- To audit accessibility (keyboard navigation, screen reader semantics), mobile responsiveness (375x812 touch targets and overflow), copy clarity, latency, and edge-case form handling.

## Safety rules

- **Allowed target URLs only:** Only target a URL that the user's request explicitly names, or a local URL (`localhost`, `127.0.0.1`, or `file://`). Never probe unrelated third-party sites.
- **Allowed schemes:** Only `http://`, `https://`, and `file://` URLs are accepted; all other schemes are refused.
- **No real credentials or payments:** Persona agents are instructed to use obvious synthetic test data only and to stop immediately before any real payment, purchase, account deletion, or irreversible action. Never pass real secrets or credentials in goals or persona descriptions.
- **Read-only workspace isolation:** Persona agents only have access to the `browser` tool and read-only workspace inspection tools. They cannot edit files or run shell commands.

## Built-in personas

When `personas` is omitted, a default set of `["novice", "impatient", "keyboard_only", "mobile"]` runs.

- `novice` (1280x800): Reads every label literally, hesitates on ambiguous controls, checks onboarding, copy clarity, and error messages.
- `impatient` (1440x900): Skims pages, double-clicks CTAs, hits Back/refresh mid-flow, and measures load and interaction latency.
- `keyboard_only` (1280x800): Navigates strictly with keyboard (`Tab`, `Shift+Tab`, `Enter`, `Space`, arrows, `Escape`); checks focus rings, skip links, and keyboard traps.
- `screen_reader` (1280x800): Navigates via the accessibility tree; checks accessible names, `<label>` associations, `alt` text, heading hierarchy, landmarks, and live regions.
- `mobile` (375x812, touch): Emulates a mobile viewport; checks touch target sizes (<44px), horizontal overflow, clipping, and zoom restrictions.
- `adversarial` (1280x800): Probes forms and inputs with empty values, very long strings, Unicode/RTL, emoji, HTML/script strings, negative/extreme numbers, and rapid double submits.
- `custom: <description>`: Run a custom persona described after `custom:` (for example `"custom: colorblind finance analyst comparing pricing tiers"`).

## Parameters

- `url` (required): Target `http://`, `https://`, or `file://` URL.
- `personas` (optional): List of built-in persona names and/or `"custom: <description>"` entries (max 8).
- `goals` (optional): User tasks each persona should attempt (e.g. `["sign up", "find pricing"]`). When empty, each persona explores the main flows.
- `max_steps_per_persona` (optional): Step budget per persona sub-agent (default 40, range 5-100).
- `viewport` (optional): Override `{width, height, mobile, device_scale_factor}` for all personas instead of each persona's default viewport.
- `background` (optional): Run asynchronously and return a background run ID immediately; check progress, collect results, or cancel with `agent_result`.

## Outputs

- Screenshots captured by each persona are saved under `.atlas/ghost-users/<run-id>/<persona>/`.
- Deduplicated, severity-sorted reports are written to `.atlas/ghost-users/<run-id>/report.md` and `.atlas/ghost-users/<run-id>/report.json`.
- The tool returns a compact summary with severity counts, per-persona outcomes, top findings, and the report file paths.
