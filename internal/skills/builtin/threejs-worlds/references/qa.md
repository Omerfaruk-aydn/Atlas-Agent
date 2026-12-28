# Verification: the evidence that makes 3D work done

## 1. What Atlas checks

In a 3D session Atlas tracks two things after the last change to the page:

- a `window.__atlas3d.report()` result seen in a tool output (browser eval,
  or a script that prints it) with `"ok": true`. Return the report object
  unchanged, or spread it into a larger object; a summary you build from its
  fields loses the `atlas3d` marker and does not count;
- at least two screenshots of the scene.

Missing or failing evidence keeps the work open, and the independent reviewer
sees the latest screenshots with a 3D rubric. The report also fails when a
full-screen loading/splash overlay still covers the canvas, when exposure or
clipping is out of range, and when draw calls exceed the 320-call cap or an
explicit triangle budget is exceeded. Measurements include composer and
reflection passes. Triangle counts are reported without a default limit;
preserve any budget the user actually specifies. Advisory
warnings (`detail`, `tone_mapping`, `canvas_texture_color`, `budget_override`)
do not fail the report; read them anyway, they usually point at the next
improvement.

## 1b. The inline QA hook (write this yourself)

There is no hook file to copy: put a compact version of this in the page's
module script and call `installAtlas3D({...})` after the scene is built. Adapt
names and checks to the page; keep the report shape exactly.

```js
function installAtlas3D({ THREE, renderer, scene, camera, render, setState, checks = {}, budget = {} }) {
  const errors = [];
  addEventListener('error', (e) => errors.push(String(e.message || e.error)));
  const onerror = console.error;
  console.error = (...a) => { errors.push(a.join(' ')); onerror.apply(console, a); };
  const cam = () => (typeof camera === 'function' ? camera() : camera);
  const draw = () => {
    renderer.info.autoReset = false; renderer.info.reset();
    (render || (() => renderer.render(scene, cam())))();
  };
  const overlay = () => {
    const c = renderer.domElement.getBoundingClientRect();
    for (const el of document.querySelectorAll('body *')) {
      if (el === renderer.domElement || el.contains(renderer.domElement) || /^(SCRIPT|STYLE)$/.test(el.tagName)) continue;
      const r = el.getBoundingClientRect();
      if (r.width * r.height < 0.5 * c.width * c.height) continue;
      const s = getComputedStyle(el);
      if (s.display !== 'none' && s.visibility !== 'hidden' && +s.opacity > 0.05) return el.id || el.className || el.tagName;
    }
    return '';
  };
  const metrics = () => { // call right after draw(): reads the back buffer synchronously
    const gl = renderer.getContext(), w = gl.drawingBufferWidth, h = gl.drawingBufferHeight;
    const px = new Uint8Array(w * h * 4); gl.readPixels(0, 0, w, h, gl.RGBA, gl.UNSIGNED_BYTE, px);
    const step = Math.max(1, Math.floor(Math.sqrt((w * h) / 24000)));
    const lums = [], buckets = new Map(); let edge = 0, n = 0, prev = 0;
    for (let y = 0; y < h; y += step) for (let x = 0; x < w; x += step) {
      const i = (y * w + x) * 4, l = 0.2126 * px[i] + 0.7152 * px[i + 1] + 0.0722 * px[i + 2];
      lums.push(l); const key = (px[i] >> 4) << 8 | (px[i + 1] >> 4) << 4 | (px[i + 2] >> 4);
      buckets.set(key, (buckets.get(key) || 0) + 1); if (prev && Math.abs(l - prev) > 12) edge++; prev = l; n++;
    }
    const mean = lums.reduce((a, b) => a + b, 0) / n;
    const lumStd = Math.sqrt(lums.reduce((a, b) => a + (b - mean) ** 2, 0) / n);
    const sorted = [...lums].sort((a, b) => a - b);
    let entropy = 0; for (const v of buckets.values()) { const p = v / n; entropy -= p * Math.log2(p); }
    return { lumStd, entropy, dominant: Math.max(...buckets.values()) / n, edgeDensity: edge / n,
      contrast: sorted[Math.floor(n * 0.95)] - sorted[Math.floor(n * 0.05)] };
  };
  const report = () => {
    draw();
    const failed = [], details = {}, warnings = [];
    const fail = (k, d) => { failed.push(k); if (d) details[k] = String(d).slice(0, 240); };
    const m = metrics();
    if (m.lumStd < 3) fail('nonblank', 'canvas is blank or near-blank');
    let bad = '';
    scene.traverse((o) => { const p = o.geometry && o.geometry.attributes && o.geometry.attributes.position;
      if (!bad && p) for (let i = 0; i < p.array.length; i++) if (!Number.isFinite(p.array[i])) { bad = o.name || o.type; break; } });
    if (bad) fail('geometry_nan', bad);
    const fr = new THREE.Frustum().setFromProjectionMatrix(
      new THREE.Matrix4().multiplyMatrices(cam().projectionMatrix, cam().matrixWorldInverse));
    const sph = new THREE.Sphere(); let seen = 0;
    scene.traverseVisible((o) => { if (seen || !o.isMesh || !o.geometry) return;
      if (!o.geometry.boundingSphere) o.geometry.computeBoundingSphere();
      if (o.geometry.boundingSphere && fr.intersectsSphere(sph.copy(o.geometry.boundingSphere).applyMatrix4(o.matrixWorld))) seen++; });
    if (!seen) fail('in_view', 'no mesh inside camera frustum');
    if (errors.length) fail('console_errors', errors[0]);
    if (renderer.outputColorSpace !== THREE.SRGBColorSpace || renderer.toneMapping === THREE.NoToneMapping) fail('colour_pipeline');
    let lit = !!scene.environment;
    scene.traverse((o) => { if (o.isLight && o.intensity > 0) lit = true; });
    if (!lit) fail('lighting', 'no light or environment');
    const cv = renderer.domElement, cw = cv.clientWidth, ch = cv.clientHeight;
    if (!cw || !ch || Math.abs(cw - cv.width / renderer.getPixelRatio()) > 2 || Math.abs(ch - cv.height / renderer.getPixelRatio()) > 2) fail('viewport_fit');
    const ov = overlay(); if (ov) fail('overlay_cleared', ov);
    const r = renderer.info.render;
    const cap = Math.min(320, budget.calls ?? 320);
    if (r.calls > cap) fail('budget', `${r.calls} calls over ${cap}`);
    if (budget.triangles != null && (!Number.isFinite(budget.triangles) || budget.triangles < 0 || r.triangles > budget.triangles)) fail('triangle_budget', `${r.triangles} tris over ${budget.triangles}`);
    for (const [name, fn] of Object.entries(checks)) {
      try { const out = fn(); if (out !== true && !(out && out.ok)) fail(name, out && out.detail); }
      catch (e) { fail(name, e.message || e); }
    }
    return { atlas3d: 1, ok: failed.length === 0, failed, details, warnings,
      renderer: { calls: r.calls, triangles: r.triangles }, pixels: m };
  };
  const ready = (async () => {
    for (let i = 0; i < 3; i++) { draw(); await new Promise((res) => requestAnimationFrame(res)); }
    for (let i = 0; i < 150 && overlay(); i++) await new Promise((res) => setTimeout(res, 100));
    return !overlay();
  })();
  window.__atlas3d = { ready, report,
    setState: (s) => { if (setState) setState(s); draw(); return report(); } };
}
```

Call it once the scene and its first frame exist:

```js
installAtlas3D({ THREE, renderer, scene, camera,
  render: () => composer ? composer.render() : renderer.render(scene, camera),
  setState: (s) => { /* apply only the keys present: s.seed, s.time, s.view, ... */ },
  checks: {
    sameSeedSameWorld: () => { /* hash two seeded builds and compare */ },
    effects: () => verifyTags(scene, camera, 'atlasFx',
      ['displacement', 'planar_reflection', 'flow_map']),
  },
});
```

A tagged-object verifier (effects and elements both stamp their own
`userData` key — see `references/effects.md` section 6 and
`references/elements.md`):

```js
function verifyTags(scene, camera, key, names) {
  const fr = new THREE.Frustum().setFromProjectionMatrix(
    new THREE.Matrix4().multiplyMatrices(camera.projectionMatrix, camera.matrixWorldInverse));
  const found = new Set(); const box = new THREE.Box3();
  scene.traverseVisible((o) => {
    if (o.userData && names.includes(o.userData[key]) && fr.intersectsBox(box.setFromObject(o))) found.add(o.userData[key]);
  });
  const missing = names.filter((n) => !found.has(n));
  return missing.length ? { ok: false, detail: 'not visible: ' + missing.join(', ') } : true;
}
```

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
| effect close-up | `setState({ view: 'window' })` / `'falls'` / `'pond'` | named micro-detail: grain, mortar, leaflet cutouts, cracks, foam, reflection, glow |

Capture each row (eval `setState`, then screenshot). Re-run the report in the
state that exercises the most checks. Every hero effect from the brief needs
at least one close-up where it is clearly readable; add its name to the
`effects` check (`verifyTags(scene, camera, 'atlasFx', required)` or your
own frustum-aware check) and return the passing report unchanged.

Run the report at a common capture viewport (1280x760) as well as whatever
size you develop on. If named elements or effects fail `in_view` on a
narrower aspect, fix the capture camera/FOV or check elements per declared
view instead of weakening the check; keep renderer calls at least ~10%
below your declared budget in every view. Passing checks never replace
looking at the pictures: read every captured screenshot and critique it
with `references/direction.md` section 4; diagnostic captures worth taking
when something looks off are single-sided clay (catches flipped winding),
sun-only clay, no-post baseline and wireframe.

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
- Budget: specify a triangle limit only when the project requires one; the
  hook still clamps draw calls at 320.
- On-screen heroes: a frustum-aware tag walk like `verifyTags` above for
  `userData.atlasFx` and `userData.atlasElement` (an effect behind the camera
  or hidden must fail).

A check reads plan data or scene state; it never re-implements the feature.
A check that compares two PRNG calls or always returns true is noise and
hides real defects.

## 4. Critique questions (ask of every screenshot)

- Silhouette: do the main forms read as flat dark shapes? Is there a hierarchy
  (hero, mid, background)?
- Proportion: compared with a car, person or door, are sizes believable?
- Variation: visible differences in height, colour and detail; no clone army.
- Light: a key direction, a softer fill, shadows that ground objects; colours
  neither washed out nor crushed; warm against cool.
- Atmosphere: horizon seamless, fog depth without hiding emptiness; aerial
  perspective separates distant layers.
- Named effects: is each hero effect attached to the surface it was named for
  and readable in its close-up (procedural grain, tile variation, peeling
  paint, displacement cracks, splatted moss, alpha leaflets, decal wrapping,
  clearcoat streak, caustics, planar reflection, flow foam, bioluminescent
  ripples, mist, volumetric shafts, cloud shadows)?
- Completeness: every element the request names is visible in some state,
  including the named architecture and landscape vocabulary.
- Defects: z-fighting, black or white materials, stretched textures, floating
  or sunk objects, clipped UI, overlapping labels, blown-out emissives,
  unrequested HUD/overlay chrome, glow/fog used to hide flat or missing
  geometry.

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
- Wait for `window.__atlas3d.ready` (three frames after install and no
  full-screen overlay left) before the first report; after `setState` the hook
  renders one frame synchronously. Never capture a screenshot while a
  loading/splash element is still fading out.
- With a long build-up animation, expose `?static=1` or `setState({ t })` so a
  capture does not wait for real time.
- Remove any loading overlay completely once the first frame is drawn; an
  overlay that stays semi-transparent fails `overlay_cleared` and ruins shots.
