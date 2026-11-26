# Verification: the evidence that makes 3D work done

## 1. What Atlas checks

In a 3D session Atlas tracks two things after the last change to the page:

- a `window.__atlas3d.report()` result seen in a tool output (browser eval,
  or a script that prints it) with `"ok": true`. Return the report object
  unchanged, or spread it into a larger object; a summary you build from its
  fields loses the `atlas3d` marker and does not count;
- at least two screenshots of the scene.

Missing or failing evidence keeps the work open, and the independent reviewer
sees the latest screenshots with a 3D rubric. Advisory warnings
(`detail`, `exposure`, `tone_mapping`, `canvas_texture_color`) do not fail the
report; read them anyway, they usually point at the next improvement.

## 2. Evidence matrix

Write the matrix from the brief before capturing. One row per state the
request implies; each row names how to reach it and what must be visible.

| State | How | Must be visible |
|---|---|---|
| start | `setState({ t: 0 })` | empty land or first roads, no unbuilt parts |
| growing | `setState({ t: 60 })` | roads plus rising buildings |
| finished day | `setState({ t: 300, tod: 12 })` | dense core, falloff to edge, cars |
| night | `setState({ tod: 23 })` | lit windows, street lamps, readable forms |
| close-up | `setState({ view: 'street' })` | proportions next to cars, detail |

Capture each row (eval `setState`, then screenshot). Re-run the report in the
state that exercises the most checks.

## 3. Project checks worth writing

Turn every testable clause of the request into a check passed to
`installAtlas3D({ checks })`; return `true` or `{ ok, detail }`.

- Determinism: build the layout twice from one seed and compare a hash.
- Growth: counts at `t=0` are below counts at a later `t`.
- Night: average emissive intensity of window materials at night above a value.
- Ground contact: no object's bounding box `min.y` more than 0.05 m from its
  support; nothing below the ground plane.
- Overlap: no two buildings' footprints intersect (axis-aligned check on the
  plan is enough).
- Controls: pause stops the simulation clock; 4x advances it four times faster.
- Budget: specific per-project limits through `budget`.

A check reads plan data or scene state; it never re-implements the feature.

## 4. Critique questions (ask of every screenshot)

- Silhouette: do the main forms read as flat dark shapes? Is there a hierarchy
  (hero, mid, background)?
- Proportion: compared with a car, person or door, are sizes believable?
- Variation: visible differences in height, colour and detail; no clone army.
- Light: a key direction, a softer fill, shadows that ground objects; colours
  neither washed out nor crushed; warm against cool.
- Atmosphere: horizon seamless, fog depth without hiding emptiness.
- Completeness: every element the request names is visible in some state.
- Defects: z-fighting, black or white materials, stretched textures, floating
  or sunk objects, clipped UI, overlapping labels.

Answer yes or no with a concrete reason; every "no" becomes a fix with a
before/after capture of the same state. Keep the better version.

## 5. Pixel metrics

The report includes `pixels`: `lumStd` (below about 3 is blank), `entropy`
(colour variety in 4-bit buckets; below about 3 bits is flat or sparse),
`dominant` (share of the most common colour; above 0.6 is flat), `edgeDensity`
(below about 0.03 is empty or primitive), `contrast` (p95-p5 luminance; below
about 40 means fog or darkness flattens the image). They are hints: never add
clutter just to move a number, and always look at the image.

## 6. Headless capture notes

- Headless Chrome renders WebGL with SwiftShader at a fraction of GPU speed;
  keep pixel ratio 1 and the budget in `references/polish.md` section 12.
- Wait for `window.__atlas3d.ready` (three frames after install) before the
  first report; after `setState` the hook renders one frame synchronously.
- With a long build-up animation, expose `?static=1` or `setState({ t })` so a
  capture does not wait for real time.
