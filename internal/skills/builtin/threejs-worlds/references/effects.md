# Named effects: the crafting cookbook (three r187)

Generic polish requests produce generic scenes. The reference method is
simple and strict: **name the effect and tell the renderer exactly where it
belongs**. "Make it realistic" changes nothing; "displacement mapping carving
deep cracks into the red cliff faces behind the waterfall" changes the cliff.
Every visual claim below is an `effect + placement + visible result` triple.

Build each chosen effect as a small function inside the page module (there is
no helper file). Tag the effect's root `Object3D` — or a child mesh whose
material carries the effect — with `mesh.userData.atlasFx = '<effect_name>'`
(for example `'procedural_wood'`, `'displacement'`, `'planar_reflection'`),
so the QA check in section 6 can find it, confirm its material/geometry and
test that it is inside the camera frustum. Drive every animated effect from
the same seeded simulation clock (`?t=` / `setState({ t })`).

```js
// Typical page setup (all helpers written inline in this module).
const wood = proceduralSurface('wood', seed, 512);      // { map, normalMap, roughnessMap }
const fxWood = new THREE.MeshStandardMaterial({ ...wood, roughness: 0.8 });
const deck = new THREE.Mesh(boxGeo(4, 0.12, 2.4, 0.02), fxWood);
deck.userData.atlasFx = 'procedural_wood';
const cliff = displacedCliff({ width: 14, height: 9, amp: 0.65, seed: 4, seg: 96 });
cliff.userData.atlasFx = 'displacement';
// QA: checks.effects = () => verifyTags(scene, camera, 'atlasFx', ['procedural_wood', 'displacement', 'planar_reflection'])
```

## 1. The two-pass prompt method

1. **Composition pass: name the places and parts.** One sentence for the
   scene, then exact nouns for every structure that should exist (see
   `references/elements.md` for the vocabulary and sizes): "a mountain market
   square with public steps, a pocket park, timber houses with gable roofs,
   dormers and bay windows, a stone arcade carrying the tram track, a stepped
   cascade feeding a wildlife pond, drift planting along the shore."
2. **Close-up pass: "Now look closer."** Name the surface and optical systems
   with their placement: "brick offset and mortar width on the arcade stonework;
   clear coat on the tram roof; contact shadows under market stalls; foam wake
   behind the ducks; planar reflection in the pond; volumetric light streaming
   through the valley."
3. **Choose only effects that serve the thesis.** A night harbour wants
   emissive windows, bloom, bioluminescence and planar water. A noon city
   wants clearcoat, contact shadows and cloud shadows. Do not stack every
   effect; mark 5-10 hero effects with a location each.
4. **Finish each layer before starting the next** (forms -> surfaces -> light
   -> water/FX) and verify the same camera before and after.

Weak vs strong phrasing:

| Weak | Strong (effect + placement + result) |
|---|---|
| "Realistic water" | "Planar reflection mirrored in the harbour basin; flow-map ripples and foam drift around the hull" |
| "Nice rocks" | "Displacement mapping carving deep cracks into the cliff faces on both sides of the falls; moss splatting in the upward-facing crevices" |
| "Detailed walls" | "Peeling teal paint over timber planks on the tavern walls, exposing wood grain at the edges" |
| "Good lighting" | "Warm emissive lanterns under the porch eaves with bloom; soft PCSS shadows from the railing across the deck" |
| "Fancy sky" | "Atmospheric scattering turning the horizon rose gold behind the clock tower" |

## 2. Surface and material effects

| Effect | Place it on | Build (write this function) | Verify |
|---|---|---|---|
| **Procedural texture** (wood grain, bark, moss, stone, asphalt) | Walls, decks, trunks, roofs; every large near-camera surface | `proceduralSurface(kind, seed, size = 512)` -> `{ map, normalMap, roughnessMap }`: draw a seeded height field on an offscreen canvas (hash/value-noise + 4-5 octave fbm; stretch along the grain axis; add knots/warp), derive an RGBA colour map from it (`colorSpace = SRGBColorSpace`), derive a Sobel normal map from the height (`NoColorSpace`, `repeat = 1`), and a roughness map from the same height (low = smooth). Set `wrapS/wrapT = RepeatWrapping`, repeat 1-4 by world size. | Grain runs along the plank length; roughness varies under one light; no tiling seam in the hero view. |
| **Tile colour variation** | Shingle roofs, terracotta tiles, paving | `shingleSurface({ rows, cols, colors: [4-6 close shades], seed })`: draw staggered tiles on a canvas, each tile a palette colour with brightness +/- 8-18% and a darker lower lip; derive normal/roughness from the drawn lip height. Repeat to roof size. | Adjacent tiles differ; no single flat roof colour, no rainbow. |
| **Brick offset + mortar width** | Stone arcade, chimneys, piers, retaining walls | `brickSurface({ rows, cols, offset: 0.5, mortar: 0.05-0.07, seed })`: every odd course shifted half a brick, per-brick tone from a 3-5 colour palette, mortar drawn lighter/rougher with recessed normal from the height field. | Joints stagger, mortar reads as recessed (normal map + lighter rough mortar). |
| **Peeling paint** | Painted timber walls, shutters, boats | `peelingPaintSurface({ wood, paint, peel: 0.28-0.4, seed })`: wood-grain base, then paint layer with noisy threshold mask; paint roughness ~0.44, exposed wood roughness ~0.88; normal map drops at peel edges. | Exposed wood appears in patches and edges, not uniform noise; paint catches soft sheen. |
| **PBR + clear coat / roughness** | Coins, gold trim, tram body, ceramics, glass | `MeshStandardMaterial` / `MeshPhysicalMaterial`; metals need `scene.environment` (your PMREM sky). `clearcoat: 0.8-1.0`, `clearcoatRoughness: 0.04-0.12` for lacquer/paint; roughness 0.08-0.2 for polished metal, 0.7-0.95 for masonry. | A crisp specular streak on the clearcoat surface; roughness changes visible between materials; no black metal (environment present). |
| **Texture splatting** | Cliff crevices, path edges, shaded side of rocks | `splatMoss(mesh, { color, strength: 0.8, slope: 0.25 })`: add a `color` vertex attribute; for each vertex mix a moss colour where `normal.y` is high (up-facing) or in crevices (`normal`/height noise below a threshold); convert the mesh material (cloned!) to `vertexColors: true`. Needs a dense mesh. | Moss follows upward ledges and pockets, not a uniform green wash; dense enough vertices for smooth edges. |
| **Interior mapping** | Window panes of taverns/houses | `interiorWindowMaterial({ roomsX, roomsY, depth: 0.4, lit: 0.72 })`: a `ShaderMaterial` (or `onBeforeCompile`) on window quads that intersects the camera ray with a virtual room box behind each pane, sampling a canvas room texture (wall colour, warm lamp, furniture rectangle); blend a night-lit gradient. Use 2-4 variants. | Rooms appear behind glass at oblique angles; lit fraction matches time of day; no stretched window UVs. |

## 3. Geometry, vegetation and decals

| Effect | Place it on | Build (write this function) | Verify |
|---|---|---|---|
| **Displacement mapping** | Cliffs, rock walls, terrain shoulders, sandbars | `displacedCliff({ width, height, amp: 0.4-0.7, seed, seg: 64-128 })` -> `PlaneGeometry(width, height, seg, seg)`; displace z by ridged fbm (`1 - |noise|`) plus a vertical crack term (dark narrow valleys); `computeVertexNormals()`. Use a subdivided mesh, never a 1-segment quad. | Silhouette breaks up; cracks catch grazing light; no flat wall with only a bump map. |
| **Alpha-mask foliage** | Ferns, fronds, vines, hanging leaves | `foliageCards({ kind: 'frond' \| 'fern' \| 'leaf' \| 'vine', cards: 2-3, seed })`: canvas alpha cutout drawn with seeded leaf shapes; material `alphaTest: 0.42`, `side: THREE.DoubleSide`, `transparent: false` (avoids sort halos), `castShadow: true`; cross 2-3 arched planes so it has volume from every angle. | Leaflet silhouettes read against sky and rock; alpha edges crisp; cards cross so they have volume from every angle. |
| **Fractal trees** | Mid-ground and background tree lines; hero specimen trees | `fractalTree({ height: 8-12, trunkRadius: 0.3-0.45, depth: 4-5, splits: 2-3, seed })`: recursive tapered cylinders/merged tubes (reduced radius per depth) and leaf cards at tips; merge branch geometry into one mesh per tree or instance copies for a forest. | Branches split into smaller branches, crown is not a single cone/sphere; trunk tapers; canopy has gaps. |
| **Decal projection** | Sail emblem, hull lettering, sign, painted wall mark | `projectDecal(targetMesh, texture, position, normal, size)`: use `DecalGeometry` from `three/addons/geometries/DecalGeometry.js`; material `polygonOffset: true, polygonOffsetFactor: -4`, `transparent: true`; keep it just off the surface. | Emblem wraps over the curved surface and follows its folds; no floating flat plane in front of the sail. |

## 4. Light, atmosphere and grounding

| Effect | Place it on | Build (write this function) | Verify |
|---|---|---|---|
| **Atmospheric scattering sky** | Sky dome and horizon haze | `createSky({ topColor, horizonColor, groundColor, sunDir, glow: 1 })`: an inverted sphere (`BackSide`, `fog: false`) with a shader mixing zenith -> horizon gradient (3-6 stops), horizon stop slightly below the horizon, plus a sun glow `pow(max(dot(dir, sunDir), 0), 8-32)`. Animate palette through the time-of-day table. Set fog colour = horizon colour. | Horizon glows warm and blends into fog without a seam; sun halo sits on the light direction; zenith stays saturated blue/purple. |
| **Sky PMREM environment** | `scene.environment` for every PBR material | `skyEnvironment(renderer, skyMaterial)`: make a tiny scene with the same sky (plus a bright sun disc/ground tint), `new THREE.PMREMGenerator(renderer).fromScene(skyScene, 0, 0.1, 100)`, assign `.texture` to `scene.environment`, dispose the generator. Update when time of day changes. Never use `RoomEnvironment` outdoors. | Metals and glass show sky-coloured reflections; no grey studio box; no black metal. |
| **Soft shadows (PCSS-style)** | Railing across deck, arcade arches, tree canopies | `renderer.shadowMap.type = THREE.PCFShadowMap`; key light `shadow.radius = 2-4`; `fitShadow(light, sceneOrGroup)`: compute `Box3` over shadow casters/receivers (skip sky, water, clouds) and set `light.shadow.camera` left/right/top/bottom/near/far to the bounds plus margin; `shadow.mapSize` 1024-2048; `shadow.bias = -0.0005..-0.002`, `normalBias = 0.02-0.05`. | Visible penumbra at shadow edges; small objects close to supports cast grounding shadows. |
| **Ambient occlusion (GTAO)** | Corners under porches, roof-wall junctions, masonry recesses | `EffectComposer` + `RenderPass` + `GTAOPass` (from `three/addons/postprocessing/GTAOPass.js`; set `output = GTAOPass.OUTPUT.Default`, `updateGtaoMaterial({ radius, distanceExponent, thickness, scale })`, `updatePdMaterial({ lumaPhi, depthPhi, normalPhi, radius, radiusExponent, rings, samples })`) + bloom + `OutputPass`. Avoid stacking AO above ~1.2 scale. | Contact seams darken subtly; crevices read deeper without dirty grey halos. |
| **Contact shadows** | Stalls, crates, rocks, furniture on flat ground | `contactShadow({ width, depth, opacity: 0.35-0.55 })`: a plane 6 mm above ground with a radial gradient alpha canvas (black centre, transparent edge), `transparent: true`, `depthWrite: false`, `polygonOffset`; keep under 0.3 m props. | Every grounded prop has a dark contact pool; nothing looks pasted on. |
| **Emissive + bloom** | Lanterns, lit windows, tavern signs, tram headlights | `emissiveMat(color, intensity: 2.5-4)`: `MeshStandardMaterial` with `emissive`, `emissiveIntensity`, dark base colour. `UnrealBloomPass(new Vector2(w, h), strength: 0.25-0.4, radius: 0.4, threshold: 0.88-1.02)` + `OutputPass`. Scale by night factor. Never use emissive quads for distant skyline windows — bake them dim into a textured silhouette instead. | Only nearby lights bloom; frame does not glow globally; no white cards floating in the sky; forms stay readable at night (`toneMappingExposure` 0.7-0.9). |
| **Volumetric light** | Valley haze, window shafts, under arcade | `volumetricCone({ from, to, radiusTop, radiusBottom, color, intensity: 0.25-0.4 })`: open cone/cylinder mesh aligned from -> to with additive `ShaderMaterial` whose alpha fades with height and view angle (`abs(dot(normal, viewDir))`), `depthWrite: false`, `side: DoubleSide`; pair with `FogExp2` matching horizon. Use 1-3 hero shafts. | Light shafts are soft-edged and directional; they reveal depth instead of whiting out the scene. |
| **Cloud shadows** | Ground and roofs in open landscape | `cloudShadowPlane({ width, depth, coverage: 0.35-0.5, strength: 0.22-0.3, edgeFade: 0.22 })`: plane just above ground (larger than visible ground so its border is off-camera) with a `ShaderMaterial` sampling scrolling fbm noise; multiply scene brightness via dark translucent alpha; fade alpha near plane edges. | Large soft dark patches drift over ground; no visible rectangular plane border; objects stay crisp above the plane. |
| **Aerial perspective** | Distant mountains and city layers | Horizon-coloured fog (density low), plus desaturating distant material palette; keep `fog.far` beyond camera distance to hero. | Far ridges fade toward sky colour; foreground keeps contrast. |

## 5. Water and dynamic effects

| Effect | Place it on | Build (write this function) | Verify |
|---|---|---|---|
| **Planar reflection** | Harbour basin, pond, canal, wet plaza | `planarWater({ width, depth, y, resolution: 512, opacity: 0.84, ellipse: true, edgeFade: 0.14 })`: either `Reflector` from `three/addons/objects/Reflector.js` (pass a custom shader that perturbs the projected UV with animated wave normals) or a manual mirror camera (reflect camera across `y`, render to a `WebGLRenderTarget`, project UV in the shader with perturbation, reuse shadow maps). Use a water-time clock, not wall time. Fade alpha near the ellipse/edge (`smoothstep`) so a pond blends into its shore. For harbours `ellipse: false, edgeFade: 0`. Never cover it with a second opaque water plane. | Ship/houses mirror upside-down with ripple distortion; shore has soft edges, submerged caustics/sand show through; reflection updates with camera; no console errors. |
| **Flow map + foam** | Rivers, waterfall base, shoreline, drains | Extend `planarWater` with `flowDir`, `flowStrength`, `flowPeriod: 4`, `foamAmount`: two-phase UV advection (`uv + flowDir * phase` for phase 0/1 blended by `sin` triangle wave) sampling a noise/wave texture; foam = thresholded noise along the flow, gathered on ridges/shore. Optional RG flow texture for bending around rocks. | Ripples and foam streaks follow the current, not one rigid sliding sheet; foam gathers on ridges and shore. |
| **Caustics** | Shallow sand/rock below water surface | `causticsPlane({ width, depth, y, scale: 0.8-1.2, intensity: 0.45-0.7, ellipse: true })`: additive plane over the seabed with a shader computing two layered ripple patterns and taking `pow(1 - abs(sin(...)), 4-8)` to get bright web lines; fade alpha at the ellipse edge. | Moving bright web lines cross the sand; intensity stays subtle, never a flat cyan plane. |
| **Bioluminescence** | Ripples around hull, night cove, magic pool | `bioluminescence({ width, depth, y, color: 0x58f0ff, intensity: 1.0-1.4 })`: additive plane/points sampling animated fbm filaments, brightness modulated by a ripple field; pair with low night exposure. | Glow follows ripple crests around the hull, not a uniform neon rectangle; dark water remains dark. |
| **Particle mist / spray** | Under waterfalls, around rapids, dust in sunlight | `mistParticles({ count: 350-600, origin, width, height, speed, opacity: 0.25-0.4 })`: one `Points` with a soft circular alpha texture (`depthWrite: false`, `transparent`), GPGPU-free: positions advanced in the vertex shader from per-point seed + `uTime` (modulo height), size attenuated by distance and clamped so close particles stay a wisp, not a white ball. | Plume hugs the fall base, drifts slowly, never opaque white blocks; budget still passes. |
| **Fireflies / forest motes** | Drifting over a clearing, forest path or night garden | `fireflies({ count: 60-140, origin, width, depth, height, color: 0xffd27a, speed: 0.3-0.5 })`: additive `Points` with soft dot sprite, per-point phase for sinusoidal drift and twinkle; update `uTime` from `t`. | Warm motes drift and twinkle in the light shafts; sparse, not confetti; visible depth separation. |
| **Impact ripples** | Around boulders, ducks, fountain jets | `impactRipples({ radius: 0.4-0.8, rings: 2, opacity: 0.2-0.35 })` on the water surface (or as a normal-perturbation term inside the water shader): soft irregular elliptical rings whose radius expands and alpha fades with `t`; give each water patch its OWN ring uniform array so puddles do not share one state. Prefer perturbing water normal/reflection over painted rings; never place 4 bright concentric circles of similar size. | Soft irregular rings expand and fade around the object; reads as disturbed water, not white target decals. |
| **Foam wake** | Trailing ducks, boats, swimmers | `foamWake({ length: 3-5, width: 1-1.4 })` oriented behind the mover: V-shaped alpha texture (canvas or shader) with scrolling streak noise, alpha fading toward the tail; attach to the moving group so it turns with it. | V-shaped foam trail behind the mover, streaks scroll backward, fades at tail. |

## 6. Effect QA

Tag every hero effect (`userData.atlasFx`) and every named element
(`userData.atlasElement`), then add one check per required group and expose a
close-up view for each. There is no `fx.verify`/`el.verify` to import: write a
small frustum-aware verifier like `verifyTags` in `references/qa.md` section
1b, and add an optional material/geometry assertion per effect:

```js
const requiredFx = ['displacement', 'peeling_paint', 'alpha_mask', 'fractal_tree',
  'planar_reflection', 'flow_map', 'caustics', 'atmospheric_scattering',
  'volumetric_light', 'emissive'];
installAtlas3D({ THREE, renderer, scene, camera, checks: {
  effects: () => {
    const base = verifyTags(scene, camera, 'atlasFx', requiredFx);
    if (base !== true) return base;
    const ok = !!findTagged(scene, 'atlasFx', 'planar_reflection')?.material?.uniforms;
    return ok ? true : { ok: false, detail: 'planar_reflection has no shader material' };
  },
  elements: () => verifyTags(scene, camera, 'atlasElement', ['gable_roof', 'stone_arcade', 'stepped_cascade']),
}});
```

- A tag check passes only while the effect is attached to a visible object
  (or to a material on a visible mesh). Testing `Frustum.intersectsBox(box)`
  against the live camera also requires at least one visible instance inside
  the camera frustum, so an off-screen or hidden effect fails. If a helper
  returned a material, make sure a mesh using it is in the scene and tagged.
- Capture at least one **wide establishing shot** and one **close-up** per
  hero effect group (the waterfall base, the tavern window wall, the water
  around the ship). A named effect that is invisible in every capture is not
  done.
- Ask of each close-up: is the surface micro-detail visible at this distance
  (grain, mortar, peeling edges, leaflets); does light react to it (specular,
  shadow, caustics, glow); does it obey its placement (moss only up-facing,
  foam only trailing, bloom only on emitters)?
- Performance ladder when headless Chrome is slow: drop planar water
  resolution to 256, particle count to 250, segments to 48, shadow map to 1024,
  and disable cloud shadows first. Never remove geometry to buy budget; remove
  overdraw and over-tessellation instead.
- Update every animated effect from the same deterministic `?t=` /
  `setState({ t })` simulation time so captures are reproducible:
  `water.update(t); caustics.update(t); mist.mat.uniforms.uTime.value = t;`

### Two-pass naming: elements first, then named effects

A toy-set result comes from vague nouns and vague polish. Two explicit passes
fix it, because the renderer only builds what you can name and place:

- **Pass 1, composition:** name every structure and its layer (foreground
  frame / hero middle / far background). Use the concrete vocabulary and real
  sizes in `references/elements.md`: market square, public steps, pocket park,
  gable roof, dormer, bay window, arcade, balustrade, loggia, tram stop,
  transit shelter, catenary street lighting, stepped cascade, wildlife pond,
  bubbling boulder, drift planting, layered planting, specimen tree.
- **Pass 2, "Now look closer":** name the surface and optical effect **and the
  exact surface or region it belongs to**. Never write "make it realistic";
  write "displacement mapping carving deep cracks into the cliff faces behind
  the waterfall", "peeling teal paint over timber on the tavern wall", "planar
  reflection in the harbour basin with flow-map foam trailing the hull",
  "emissive lanterns with bloom under the porch eaves". Choose 5-8 hero
  effects that serve the thesis, not every recipe at once. An effect that reads
  as a decal or a floating light card is worse than no effect: keep ripple
  rings soft and faint, bake distant windows into dark building silhouettes
  (not glowing quads in the sky), and keep bloom threshold high (0.85-0.92)
  with strength <= 0.4 so only small emissive accents bloom.
- `references/effects.md` catalogs each effect with its placement, build
  recipe and acceptance check: procedural texture, tile colour variation,
  brick offset/mortar, peeling paint, PBR/clearcoat, texture splatting,
  interior mapping, displacement, alpha-mask foliage, fractal trees, decals,
  atmospheric scattering, soft shadows, GTAO/contact shadows, emissive+bloom,
  volumetric light, cloud shadows, aerial perspective, planar reflection, flow
  map, caustics, bioluminescence, mist particles, impact ripples, foam wake.
- Implement each chosen effect as a small function in the page from its
  recipe, and tag its root object (or owning material's mesh)
  `userData.atlasFx = '<effect_name>'` (for example `'displacement'`,
  `'peeling_paint'`, `'planar_reflection'`). `userData.atlasElement =
  '<element_name>'` does the same for named architecture/landscape parts
  (`gable_roof`, `stone_arcade`, `stepped_cascade`). Your QA check then proves
  each tagged object is present, visible and inside the camera frustum (see
  sections 4-5). Drive every effect's animation from the same seeded
  simulation clock (`?t=` / `setState({ t })`) so captures are reproducible.


