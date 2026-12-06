# Two-Way Design Canvas <-> Live Code Sync & Pixel Contract Guard

Atlas Design Studio documents (`.atlas/design/files/<name>.json`) can be linked directly to live web application source code for bidirectional editing, paired with a Chromium-backed **Pixel Contract Guard** that detects visual drift beyond a perceptual tolerance.

## Supported Frameworks

| Framework | Supported Extensions | Element Identity |
| --- | --- | --- |
| Plain HTML + CSS | `.html`, `.htm`, `.css` | `data-atlas-id="<node-id>"` (primary) or generated `.name-<node-id>` class |
| React JSX / TSX + CSS | `.jsx`, `.tsx`, `.css` | `data-atlas-id="<node-id>"` (primary) or generated `.name-<node-id>` `className` |

Unsupported file types (such as `.vue`, `.svelte`, `.astro`, `.scss`, `.less`, or CSS-in-JS files) are explicitly reported with `ErrUnsupportedFramework` and **never silently modified or corrupted**. Mixing HTML and React markup files in the same link is also rejected.

## Architecture

- **Single Design Model**: Reuses `internal/design` (`design.Doc`, `design.Node`, `design.Store`, `design.GenerateCode`) with no second model.
- **Mapping Manifest**: Stored per design file at `.atlas/design/sync/<design-name>.json`, recording node-to-element mappings (`NodeID`, `MarkupFile`, `StyleFile`, `Selector`, `AttributeID`), file SHA-256 base hashes, `DesignRev`, `SyncRevision`, and `LastOrigin`.
- **Canvas -> Code (`push_canvas`)**:
  - Uses token-aware CSS and HTML/JSX/TSX lexers (`internal/designsync/css_patch.go`, `markup_patch.go`) that preserve comments, indentation, line endings, TypeScript types, and JSX arrow-function handlers.
  - Applies minimal byte-span edits for text, colors (`color`, `background`), dimensions (`width`, `height`), typography (`font-family`, `font-size`, `font-weight`, `font-style`, `line-height`, `letter-spacing`, `text-align`), radius, opacity, and flex layout (`display`, `flex-direction`, `gap`, `padding`, `justify-content`, `align-items`).
  - **Conflict Detection**: Before writing, each target file's SHA-256 hash is compared against `BaseHashes`. If uncommitted user edits changed the file since the last sync, `push_canvas` refuses to overwrite and returns `ErrConflict` with per-property conflict details unless `force=true` is explicitly passed.
- **Code -> Canvas (`pull_code`) & Watcher**:
  - Re-parses linked markup and CSS files and updates only changed properties on mapped `design.Node`s.
  - `designsync.Watcher` prevents feedback loops using origin tagging (`canvas` vs `code`), monotonic `SyncRevision`, and content-hash suppression so a push never echoes back as a pull and vice versa.
- **Pixel Contract Guard (`approve_contract`, `check_contract`)**:
  - Stores approved baselines per page and viewport under `.atlas/design/contracts/<design>/<page>/<viewport>/` (`contract.json`, `baseline.png`, `last_actual.png`, `last_diff.png`, and `last_check.json`).
  - Renders pages in headless Chromium via `internal/browser` using `Session.Screenshot`, which invokes `suspendActivityForCapture()` so the activity overlay never pollutes pixel captures.
  - Runs a **CIEDE2000 perceptual diff** with Vysniauskas-style **anti-aliasing edge tolerance**, per-region grid breakdown, and a highlighted PNG diff image.

## Agent Tool: `design_sync`

| Action | Description |
| --- | --- |
| `link` | Link a design file to HTML/JSX/TSX and CSS files and optional `app_url`. |
| `status` | Inspect link state (`unlinked`, `synced`, `canvas_ahead`, `code_ahead`, `conflict`), conflicts, contracts, and last check. |
| `push_canvas` | Apply canvas edits to linked source code (supports `dry_run` and `force`). |
| `pull_code` | Pull source code changes back into the design document. |
| `approve_contract` | Capture and store approved baselines per viewport (default `desktop` 1440×900, `mobile` 390×844). |
| `check_contract` | Render `app_url` in Chromium, compare against approved baselines, and return evaluator-friendly JSON. |

## Configuration (`DesignSyncOptions`)

Defined in `internal/config/design_sync.go`:

- `enabled` (bool, default `true`)
- `watch_interval_ms` (int, `100..10000`, default `250`)
- `max_diff_percent` (float, `0..100`, default `0.5`)
- `max_region_diff_percent` (float, `0..100`, default `2.0`)
- `pixel_delta_e` (float, `0.1..50`, default `2.5`)
- `ignore_anti_aliasing` (bool, default `true`)
- `region_grid` (int, `1..16`, default `4`)

## Desktop UI (Atlas Design Studio)

- **Toolbar Sync Indicator**: Shows live sync and contract status (`Not linked`, `Synced`, `Canvas ahead`, `Code ahead`, `Sync conflict`, `Contract failed`).
- **Sync & Pixel Contract Panel**: Displays mapped node count, revision, Push/Pull/Check Contract actions, conflict list, per-viewport diff percentages, failing regions, and diff image preview.

## Safety & Limits

- All source file paths and contract artifact paths are strictly constrained to the project root (no path traversal).
- Artifact serving (`/design/sync/artifact`) only serves `.png` files inside `.atlas/design/contracts/`.
- Unsupported frameworks and concurrent conflicting edits are never silently overwritten.
- Complex dynamic runtime expressions (e.g., computed JSX expressions `{items.map(...)}` or CSS custom properties resolved dynamically at runtime) are left untouched rather than overwritten.
