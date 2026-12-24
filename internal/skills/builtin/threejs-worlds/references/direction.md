# Direction: reference reading, camera, composition and the quality bar

A scene fails most often before the first shader: wrong proportions, a
camera at a default position, or a vague brief. This file fixes the
direction decisions before and during the build.

## 1. Decoding a reference image

When the user supplies a photo, concept, painting or film still (or names
a real place/object), translate the image into a physical plan first:

1. Inspect the full frame at native resolution, then zoomed crops (3-4x)
   region by region.
2. Write an element table: what each form physically is, its material, how
   it was made (carved / applied / assembled / grown), its scale cues, what
   it touches, and whether it continues off-frame.
3. Decode lighting from evidence: cast-shadow direction and length, lit
   versus shaded faces, specular bisector position, sky glow, light patches
   through openings. Do not guess a "mood" light that contradicts shadows.
4. Cross-check every reading against perspective, scale, contact and
   structural logic; revise readings that fail.
5. Classify the target: photographic, stylized/illustrated, or
   surreal/liminal, and state where deliberate deviations from physics live.
6. Flag impossible or inconsistent areas (AI artifacts) and define the
   plausible refined version you will actually build.
7. Name the **2-5 signature elements** that make the image recognisable and
   build them as designed structures rather than generic placeholders.
8. Keep the reference beside every capture while refining; re-read the
   image rather than memory when a region drifts.

Precedence when cues conflict: explicit user instructions > spatial and
physical integrity > clear reference evidence > plausible invention for
silent areas. Style lives in shading, light and grade, never in broken
geometry: walls stay plumb, floors level, circles round. The frame is a
window onto a larger world: elements cut by the border continue past it,
and off-frame/silent regions are designed from load, light entry and
fabrication logic, not left empty or filled with random clutter.

## 2. Composition and art direction

- **Thesis:** one sentence on the look; one dominant hue family, one accent,
  a ground set, written as hex values. Low saturation on large surfaces,
  saturation on small accents. Do not let every object be the same glossy
  plastic in a different colour; separate roles by roughness/metalness too.
- **Depth layers:** foreground frame (plant/rock/arch/cable), hero middle
  (shop/square/tram/cabin), far background (skyline/ridges/sky haze).
  Establish one dominant focal element plus 2-3 supporting landmarks and an
  eye path from entry to focal point.
- **Scale cues:** real dimensions in metres next to familiar objects (door
  2.1 m, person 1.7 m, car 4.5 m, lane 3.5 m, floor 3.0-3.4 m). Put a known
  object next to the subject in one verification view when scale is in
  doubt.
- **Break up large surfaces:** no giant uninterrupted wall facing the hero
  camera: add base course, panel seams, pipes, posters, inset doors/windows,
  trim, gutters, signs, props, and let materials vary. Ground is never one
  flat colour: paving pattern, transition strips, tufts, puddles, contact
  shadows.
- **Restraint:** choose 5-8 hero effects that serve the thesis, not every
  effect at once. Do not add unrequested HUD/title cards/chrome; URL
  parameters drive captures. Keep clutter out of the hero frame.
- **Variation with reason:** repeated objects differ 8-18% in scale, tint
  and rotation, with hero objects unique. Variation follows a distribution
  (clumping, falloff from a centre) rather than uniform noise on a grid.
- **Object craft:** silhouette -> construction -> surface. Silhouette-
  changing details are geometry (roofs, eaves, joints, handles, rims,
  recesses), not textures. Joins are intentional: continuous skin vs
  layered covering vs separate articulated parts. Local finish changes live
  where handling, weather or contact explains them (worn edges, grime in
  crevices, moss on up-facing surfaces, wet dark bases near water, soot
  above lamps).
- **A deliberately minimal scene can score high** when composition, material
  choices and lighting are finished; density alone is not quality. Do not
  add props just to raise a pixel metric.

## 3. Camera direction

Treat the camera as an authored shot, not a default viewport:

- **Lens:** prefer a normal lens for hero views (about 35-55 mm equivalent
  on a 36 mm sensor, roughly 27-40° vertical FOV). Very wide FOV (> 70°
  vertical) exaggerates near edges, cramps interiors and makes models look
  toy-like. Use wide only when the space demands it, with level verticals
  and real distances.
- **Solve distance from subject size:** for a subject of height `h` filling
  fraction `f` of frame height with vertical FOV `phi`, distance `d ≈
  h / (2 * f * tan(phi / 2))`. Do not park the camera at `(0, 0, 5)` and
  shrink the subject.
- Lock the hero FOV and position once chosen; adjust composition through
  camera position/target, not by drifting focal length every iteration.
- **Level and eye height:** street-level views use a natural eye height
  (~1.5-1.7 m) or low dramatic angles with clear intent; verticals stay
  vertical. Show horizon/eye line deliberately. Portrait/narrow windows
  need a wider vertical FOV (or camera pull-back) so the subject is not
  cropped; test both 1280×760 and a tall/narrow viewport.
- **Named vantages as data:** define `{ pos, target, fov }` for each view
  (`?view=` or `setState({ view })`) instead of ad-hoc orbiting. Verify
  each view frames its named hero (project key points to NDC and confirm
  they are inside the frustum and not hidden by geometry with a raycaster).
- `OrbitControls`: damping on, `minDistance`/`maxDistance`,
  `minPolarAngle`/`maxPolarAngle` just short of horizontal/vertical
  extremes; `enablePan` only when needed; `touch-action: none` on canvas.
- View transitions: interpolate position with `lerp`/`slerp` in one stage
  (no stacked transition + follow smoother); honour `prefers-reduced-motion`
  and `?static=1` by jumping instead of animating.
- Tight `near`/`far` planes for depth precision; update
  `camera.updateProjectionMatrix()` whenever aspect/FOV change.
- Required elements must be visible in the view that claims them. If a QA
  check verifies all named elements against a hero frustum, test it at the
  common capture viewport and aspect (for example 1280×760), not only on a
  wide monitor; widen FOV, pull back, or verify per-view lists instead of
  letting the report fail when the window narrows.

## 4. Visual validation and quality bar

### Evidence, not vibes

- Fix deterministic inputs first: seed, camera/view, `?t=`/time, viewport
  size, DPR 1 in headless captures.
- Capture a state matrix: wide establishing shot, close-up of each hero
  effect group, night/day or other time states, and at least one orbit or
  alternate angle. A single hero still cannot prove motion, build-up,
  night lighting, reflections or micro-detail.
- Animated work needs an unpaused motion check (contact, transitions,
  reduced-motion fallback), not only paused stills.
- Useful diagnostic captures while diagnosing, not as deliverables: single-
  sided clay (hides no flipped faces), sun-only clay, pre-grade, no-post
  baseline, wireframe/normals for geometry defects.
- State checks prove behaviour; a person must still look at the picture.
  Passing checks with a black hero on black or a tangled layout is a
  failure. Read every screenshot you capture.

### Scorecard (0 = placeholder, 1 = basic styled, 2 = premium, 3 = showcase)

| Category | 1 looks like | 2 looks like | 3 looks like |
|---|---|---|---|
| Art direction | theme is mostly colour + fog | theme drives forms, materials, lighting | distinct identity in every surface |
| Hero subject | primitive with glow or one detail | authored silhouette, trim, layered parts | memorable layered model with rich surface response |
| Supporting cast | generic blocks | readable role-specific forms and materials | varied family with authored transitions |
| World/environment | sparse repeated blocks | layered prop kit, foreground/mid/background, scale cues | dense authored world that stays readable |
| Materials | flat colour or plastic | shared roles, procedural maps, trim, wear | cohesive material language, measured resources |
| Lighting/render | fog/bloom as the style | intentional tone mapping, key/fill, contact, depth | cinematic but readable, disciplined post |
| Effects/motion | generic particles/glow blobs | event-driven, placed, legible silhouettes | layered anticipation/impact/aftermath, depth-aware |
| UI (if requested) | generic cards | coherent states, responsive, readable | cohesive hierarchy and transitions |
| Performance evidence | "seems fine" | renderer counts, viewport captures, budget notes | before/after metrics and named bottleneck |

Required for "premium": every category >= 2, average >= 2.3, renderer
diagnostics reported after the last graphics change. Any of these is an
automatic failure regardless of the score:

- screenshot dominated by unrefined placeholders or unjustified empty space;
- hero is a primitive placeholder plus glow; duplicate roles are
  indistinguishable without design reason;
- fog, darkness, bloom or particles stand in for missing geometry;
- UI overlaps the hero subject or clips/breaks at target viewports;
- no active capture of the main state, or no renderer diagnostics;
- reference-match works only in one flattering light while the material
  looks flat under neutral light.

Measured hints from the report: `lumStd` below ~3 (blank), `entropy` below
~3 bits (sparse/flat), `dominant` above ~0.6 (flat), `edgeDensity` below
~0.03-0.04 (primitive/empty), `contrast` below ~40-60 (fog/dark
compression). A clean minimal scene may legitimately measure low: explain
it instead of adding noise.

### Critique loop

Ask yes/no of every capture: silhouette readable? proportion believable
against a known object? variation present? key/fill/shadow present and
coherent? colours neither washed nor crushed? horizon seamless? every named
element visible? every hero effect visible on its intended surface, in its
close-up? no z-fighting, black materials, stretched textures, floating or
sunk objects, blown-out emissives, or unrequested chrome? Answer with a
concrete reason; turn every "no" into a fix, recapture the exact same
state, keep the better version, and repeat until no material finding
remains. One real improvement round after the first complete scene is the
minimum.
