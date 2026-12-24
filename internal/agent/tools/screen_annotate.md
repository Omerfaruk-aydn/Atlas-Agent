Built-in Atlas tool: draw a non-interactive guide overlay on the screen while explaining or demonstrating something to the user. The overlay is click-through, never takes focus or blocks input, and normally stays out of screen captures; it is not a click target and cannot select elements.

<when_to_use>
- The user asks you to show, point out, circle, underline or label something on screen, or asks "where is it" about a visible desktop item.
- Use it to teach a workflow or highlight a region the user should inspect, especially while handing control back to the user.
- Prefer `screen_annotate` over clicking or using `screen_mark` when the goal is only to show, not to act. Use `computer` to inspect the real screen first when you need exact coordinates.
- `state` checks whether the overlay is visible; `hide` clears it; `show` replaces the whole overlay; an empty `annotations` list also hides it.
</when_to_use>

<how_to_draw>
- Coordinates are virtual-screen physical pixels in the same space as `computer` screenshots and `cursor_position`: (0, 0) is the top-left of the full virtual-screen capture and the bottom-right edge is at `screen_size` width and height. Monitor observations report `x`/`y` in native desktop coordinates; subtract the returned `screen_origin` to convert them to screenshot coordinates.
- If a screenshot was downscaled, multiply image coordinates by the returned scale factor before passing them here.
- `annotations` is a list of up to 32 shapes:
  - `spotlight`: top-left `x`, `y` plus `width`, `height`; dims the rest of the desktop and cuts out a softly feathered rounded region around the target. Optional `corner_radius` rounds the cutout (default 24) and `fill` sets the dim color (default `#00000080`).
  - `badge`: center `x`, `y` plus short `text` (for example `1`, `2`, `A`); draws a circular numbered marker. `radius` sets its size (default 18), `color` its fill.
  - `arrow`: start `x`, `y` plus `end_x`, `end_y`; the arrowhead points at the end point. Stop the tip just short of the target edge instead of covering it.
  - `line`: start `x`, `y` plus `end_x`, `end_y`.
  - `underline`: start `x`, `y` plus `end_x`, `end_y`; thicker default stroke for marking text.
  - `circle`: center `x`, `y` plus `radius`; optional `fill` for a translucent highlight.
  - `rect`: top-left `x`, `y` plus `width`, `height`; optional `fill` and `corner_radius` (0 uses a balanced default).
  - `text`: top-left `x`, `y` plus `text` (newlines create multiple lines) and optional `font_size` (default 24). Text renders on a dark glass backing panel with a colored accent bar.
- Common fields: `color` (default red `#ff3b30`), `stroke_width` (default 4, underline 6), `fill` only for circle/rect/spotlight, `font_size` for text. Colors accept `#RGB`, `#RRGGBB`, `#RRGGBBAA`, or named colors: red, green, blue, yellow, orange, cyan, magenta, white, black.
- Use `auto_hide_ms` when the annotation is transient, for example 5000 or 8000 ms while the user follows steps. Omit it to keep the overlay until replaced, hidden, or the session ends.
- Keep labels short; text is drawn with a dark backing box for readability.
</how_to_draw>

<guide_style>
Compose the overlay like a polished product walkthrough, not a pile of shapes:
- Pick one accent color for the whole guide (yellow `#ffd60a` for attention, blue `#0a84ff` for information, green `#34c759` for success, orange `#ff9f0a` for caution, red only for errors). Keep `stroke_width` at 4-6 and label `font_size` at 22-28.
- Use `spotlight` once to focus the area being discussed, then place a small number of precise elements inside or beside it. Dimming the rest of the screen is usually stronger than drawing many circles.
- For multi-step instructions use `badge` markers `1`, `2`, `3` and place a short `text` label 14-22 pixels to the right of each badge. Cap guides at about 3-5 steps.
- Space labels at least 16 pixels from the virtual-screen edges and away from the target so they never cover what they explain. Point arrows at the target with the tip about 8-12 pixels outside its outline.
- Keep the total annotation count low (often 2-6) and remove stale overlays with `hide` or by showing a replacement once the step is done.
- Keep `auto_hide_ms` around 8000-15000 for short explanations and longer only when the user must follow several steps.
</guide_style>

<rules>
- The overlay does not perform actions. Never claim it clicked, typed or changed an application.
- Validate coordinates against a fresh screenshot or `screen_size` before drawing; shapes must fully fit the virtual screen and invalid shapes are rejected before anything is shown.
- Asking to show a non-empty overlay requires user permission; hide and state do not.
</rules>

Example: `{"action":"show","auto_hide_ms":12000,"annotations":[{"type":"spotlight","x":760,"y":190,"width":300,"height":130,"corner_radius":26,"fill":"#0b122066"},{"type":"badge","x":150,"y":170,"radius":24,"text":"1","color":"#ffd60a"},{"type":"text","x":190,"y":140,"text":"Click Export first\nThen choose CSV format","font_size":24,"color":"white"},{"type":"arrow","x":600,"y":300,"end_x":840,"end_y":250,"color":"yellow","stroke_width":6}]}`
