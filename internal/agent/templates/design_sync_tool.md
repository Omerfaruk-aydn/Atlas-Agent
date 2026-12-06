Two-way sync between an Atlas Design Studio file (`.atlas/design/files/<name>.json`) and live web source code (plain HTML/CSS or React JSX/TSX + CSS), plus the Chromium-backed Pixel Contract Guard.

Actions:
- `link`: Map design nodes (`data-atlas-id` or generated class names) to source files (`files`) and optionally associate a running `app_url`. Rejects unsupported frameworks (such as `.vue`, `.svelte`, `.scss`) without modifying them.
- `status`: Report link state (`unlinked`, `synced`, `canvas_ahead`, `code_ahead`, `conflict`), conflicts, stored pixel contracts, and the latest contract check result.
- `push_canvas`: Apply canvas property edits (text, color, spacing, size, font, layout) to linked source files as minimal, formatted patches. Refuses to overwrite uncommitted user edits unless `force=true`.
- `pull_code`: Re-parse linked source files and reflect code changes back into the design document.
- `approve_contract`: Render the approved design state (or live `app_url` when `from_app=true`) in headless Chromium at the requested viewports (default desktop 1440x900 and mobile 390x844) and store PNG baselines under `.atlas/design/contracts/`.
- `check_contract`: Render the running app at the approved viewports in headless Chromium, run a perceptual CIEDE2000 diff with anti-aliasing tolerance, write diff PNGs, and return evaluator-friendly JSON with per-region percentages and pass/fail status.
