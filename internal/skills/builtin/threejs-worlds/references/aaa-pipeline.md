# AAA / Film & Game-Grade 3D Pipeline

Use this pipeline whenever the user asks for ultra-realistic, film-grade,
photorealistic, playable, physics-driven, or showroom-quality 3D scenes and
hero models (vehicles/SUVs, architecture, creatures, characters, detailed
mechanical assemblies).

## 1. No artificial line-count ceiling — use modular ES architecture

Never compromise silhouette accuracy, real openings, panel seams, interior
depth, PBR micro-detail, lighting, or physics just to fit everything into a
single compact `index.html`. When genuine geometric and physical detail calls
for it, organize the project into clean, editable ES modules so even very large
builds (5,000–50,000+ lines) stay maintainable and never suffer partial writes
or broken inline edits:

```text
index.html              # Minimal shell, importmap (pinned three@0.187.0), canvas
src/
  main.js               # Entry point, render loop, URL params (?view=, ?pass=, ?t=)
  studio.js             # Camera, OrbitControls, calibrated PMREM/HDRI & lights, floor
  materials.js          # Shared PBR / MeshPhysicalMaterial roles & procedural maps
  geometry.js           # Safe builders (bevelBox, lathe, panel, tube, loft with guards)
  physics.js            # Rapier fixed-timestep world, colliders & vehicle/rigid dynamics
  postprocessing.js     # Multisampled HalfFloat EffectComposer (GTAO, Bloom, SMAA, Output)
  qa.js                 # window.__atlas3d harness (checks, views, clay/lookdev toggle)
  models/
    hero.js             # Primary hero assembly (or GLTFLoader + normalization boundary)
    interior.js         # Cabin/interior detail, seats, dash, instruments (if visible)
    environment.js      # Ground, backdrop, props, instanced scatter
```

Keep `three` and `three/addons/` pinned to **one exact version** (`0.187.0`
matches Atlas's bundled reference compatibility). Never mix `r187` and `r188`
APIs or use `@latest`.

## 2. 3-Tier Hero Asset Gate (before geometry)

Never hand-write raw JS vertex-buffer or loft math for cars, SUVs, characters,
creatures or complex organic/hard-surface heroes when Tier 1 or 2 is available.
Respect user constraints and verify each source's license and attribution.

### Tier 1 ? Real assets first

Search `assets_3d` with `action: "search", source: "all"` for a fitting
artist-authored GLB, Poly Haven studio/outdoor HDRI and 4K ambientCG or Poly
Haven PBR maps. Candidates include `threejs:ferrari`, `khronos:CarConcept`,
`khronos:CesiumMilkTruck`, `threejs:CollisionWorld`, `polyhaven:*`, and
`sketchfab:*`; check availability and license, not all are CC0. Download and
always run `action: "inspect"` on each GLB/glTF before binding: use the exact
node names, detected roles, dimensions and `needs_draco`. A Sketchfab download
may require `SKETCHFAB_API_TOKEN`. Do not invent nodes or claim an asset exists.

### Tier 2 ? Live Blender authoring

For a bespoke SUV, coupe, prop or assembly not satisfied by an existing asset,
check `blender` with `action: "status"` or start a blend session. When present,
use `vehicles.build_luxury_suv(...)` or `prokit.*`; inspect with `blender`
`action: "look"` in clay and zebra modes, audit with
`vehicles.audit_vehicle_assembly(info)` and `verify_3d`, and export using
`vehicles.export_vehicle_glb(path, info)` for GLB and manifest. Inspect the
export and use `references/glb-rapier-vehicle.md` for Three.js and Rapier.

### Tier 3 ? High-density separate-panel procedural fallback

Only use this tier if no matching GLB exists and Blender is unavailable. Tell
the user when Blender or `SKETCHFAB_API_TOKEN` could unlock higher fidelity.

When neither Blender nor an external `.glb` source is available, build the hero
as **separate, clean, water-tight panels** — never a single giant loft ring
function that collapses at windshields or arches:

- **Vehicles / SUVs:** Separate modules or builders for:
  - `chassis/underbody` (sills, rocker panels, floor pan, skid plates)
  - `hood & front fenders` (beveled/swept panels with real panel gap seams)
  - `wheel arch flares` (extruded/swept arcs tightly matching wheel OD + clearance)
  - `cabin greenhouse` (explicit A/B/C/D pillars, roof cap, rails, recessed
    dark tinted glass panes with black ceramic frit borders — never degenerate
    3-point loft rings)
  - `front & rear bumpers` (recessed grille openings with real vertical/mesh
    slats, projector headlight housings + DRL light guides, tail-light bar)
  - `interior silhouette` (dash, steering wheel, seats visible through glass)
  - `wheels` (lathed tire profile with sidewall bevels + tread normal map,
    multi-spoke alloy rim, ventilated brake rotor, painted caliper, lug nuts)
- Guard every custom `loft()` / sweep helper against degenerate rings (zero-
  radius or mismatched point counts must assert/normalize before indexing) and
  recompute smooth/split normals explicitly.

## 3. Real-Time Physics Standard (Rapier / Vehicle Dynamics)

Whenever physics, driving, suspension, collisions, or playable game feel is
requested (or implied by film/game realism), load `threejs-physics` and
integrate Rapier (`@dimforge/rapier3d-compat` or `RapierPhysics`):

- Use a **fixed-timestep accumulator** (`dt = 1 / 60`, clamped frame delta)
  with visual transform interpolation between steps so motion stays smooth and
  deterministic at any refresh rate.
- For vehicles/SUVs: wire a 4-wheel raycast suspension controller (spring
  stiffness, damping, suspension travel, steering angle on front wheels, spin
  on all 4 wheels, chassis roll/pitch transfer, ground friction & brakes) with
  keyboard controls (`WASD` / arrows, `Space` brake, `R` reset) and clean
  collider separation from high-poly render meshes.
- Keep physics colliders aligned in real meters (`Box3.min.y = 0` ground plane,
  wheel center height = tire radius + resting compression).

## 4. Film & Showroom Lookdev Rules (avoiding common artifacts)

- **Floor reflections:** Never drop a raw full-strength planar `Reflector` on
  a showroom floor without edge fade/roughness blending — it produces a harsh
  bright grey horizontal band across the horizon. Prefer calibrated soft
  contact shadows + roughness-mapped PBR floor + restrained PMREM/HDRI
  reflections (or a radial-faded, tone-matched blurred reflection pass).
- **Lighting & environment:** Use a real `.hdr` via `HDRLoader` (when
  available) or a baked gradient/softbox dome via `PMREMGenerator.fromScene()`.
  Never use `RoomEnvironment` outdoors. Drive shadows with a single primary
  `DirectionalLight` (`THREE.PCFShadowMap` + `shadow.radius`), cool
  `HemisphereLight` fill, and rim lighting. Use `scene.environmentIntensity`
  instead of per-material `.envMapIntensity` in r187.
- **Post-processing (r187):** Use a multisampled HalfFloat `WebGLRenderTarget`
  (`samples: 4`) with `EffectComposer`: `RenderPass` → `GTAOPass` (or
  `N8AOPass`) → restrained `UnrealBloomPass` (`threshold: 0.85–1.0`,
  `strength: 0.20–0.40`) → `SMAAPass` → `OutputPass`. Never access
  `THREE.GTAOPass` — import addons explicitly from `three/addons/...`.
- **PBR depth:** Every hero surface uses `MeshStandardMaterial` or
  `MeshPhysicalMaterial` with calibrated `roughness`, `metalness`, `clearcoat`,
  and procedural or CC0 `normalMap` / `roughnessMap` / `aoMap` scaled in real
  meters.

## 5. Mandatory 2-Stage Gate with Isolated `visual-qa` Subagent

Do not polish broken geometry with paint, bloom, or post-processing.

1. **Stage 1 — Clay Pass (`?pass=clay`):**
   - Temporarily override all non-glass/non-emissive surfaces with a neutral
     matte grey material (`#8c9096`, `roughness: 0.85`).
   - Capture `hero`, `front`, `side`, `rear`, `top`, and `close-up` views.
   - Delegate visual inspection to the **`visual-qa` subagent** (never dump
     raw screenshots directly into a text-only coding session). Fix silhouette,
     proportions, wheel-arch fitment, missing panels, and openings until
     `visual-qa` returns **PASS**.
2. **Stage 2 — Lookdev & Physics Pass (`?pass=final`):**
   - Enable full PBR materials, HDRI/PMREM lighting, floor reflections,
     post-processing, and Rapier physics.
   - Re-run `window.__atlas3d.report()` and delegate final multi-angle
     inspection (plus close-up wheel/glass/lighting shots) to **`visual-qa`**.
   - Iterate on the worst visible defect first until `visual-qa` confirms zero
     blocking defects.
