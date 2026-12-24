# Terrains, vegetation, water and atmosphere (three r187)

Use this when the scene is an outdoor world, landscape, garden, coast or
city edge. The principles also apply at small scale (a planter, a puddle, a
mossy kerb).

## 1. Terrain, rock and ground contact

- **Geology first:** identify the landform (rounded granite, jointed
  limestone blocks, bedded sandstone, basalt, slate, dunes, snowfield).
  Cliffs and boulders are built from joint sets, bedding ledges, prisms,
  overhangs and terraces, not smooth spheres or noise cones with rock
  texture painted on.
- **Matched displacement and shading:** displace rock/terrain geometry with
  the same triplanar axes, scale and offset as the base colour, normal and
  roughness maps, so cracks in colour line up with cracks in geometry.
  Vertex density must resolve the nearest fractures; flat planes cannot.
- **Distance tiers:** near (0-100 m, real geometry and detail), mid
  (displaced meshes + material blends), far (lower-detail structural
  generators, not blobs or flat mountain cards) and horizon. Ground, sea or
  cloud fields run continuously past every visible horizon; never let sky
  leak under a far ridge or show the cut-off edge of a ground plane from
  any view, including high orbit.
- **Material blending:** mix multi-scale layers (1x, cliff-scale ~0.1x,
  macro variation) with slope-, shelter- and height-driven masks: snow on
  up-facing sheltered slopes (not vertical cliffs), moss on up-facing
  crevices, wet/dark band 0.3-0.8 m above the waterline, sand/pebbles at
  shores. Avoid stretched planar UVs on steep faces (triplanar/slope-aware
  projection).
- **Dunes:** sharp winding crests, slip faces around 30-34°, wind ripples,
  self-shadowing; not soft noise lumps.
- **Building-ground junctions:** cut level terraces into slopes and add
  plinths, foundations or retaining walls. Never let terrain slice through
  walls or leave a bare decal ring around building feet; run soil and
  ground cover cleanly up to the wall base.
- **Ground contact:** sink posts/trees a few centimetres into the ground,
  give buildings a base course or plinth, and add contact shadows/AO at
  feet. Check every object's lowest point from a low vantage; floating and
  sunk objects are the most common geometry failure.

## 2. Vegetation and planting

- **Species archetypes, not clones:** conifer (conical tiers), deciduous
  (branching crown), palm/bamboo (segmented culms + fronds), shrubs (multi-
  stem clusters), groundcover tufts. Each has its own silhouette and
  density; never reuse one cone for the whole forest.
- **Growth hierarchy:** trunk -> main branches -> twigs -> leaf clusters.
  Build branches as tapered tubes along curves or merged cylinders, not
  single cones; leaf clusters are alpha cards or small instanced plates
  with `alphaTest`, `DoubleSide`, `castShadow`. Keep `transparent: false`
  for cutouts to avoid sorting halos.
- **Foliage cards need volume:** 2-3 crossed/arched cards for ferns and
  fronds; bamboo and reeds use thin tapered culms with leaf clusters, never
  one sparse billboard (looks like green paper).
- **Layered planting bands:** groundcover 0.2-0.5 m -> shrubs 0.8-1.8 m ->
  understorey 2-4 m -> canopy 7-14 m, decreasing density upward, 2-3
  species colours per band. Instance the bulk; hand-place hero specimen
  trees. Scatter with clumping, exclusion masks, slope/water constraints
  and density falloff, not a uniform grid.
- **Wind and motion:** patch vertex sway in the vertex shader driven by a
  shared `uTime`/`uWind` clock, scaled by height, and apply the same patch
  to `customDepthMaterial` so moving leaves cast matching shadows (see
  `references/shaders.md`). Keep trunks planted; do not move collidable
  geometry.
- **Forests and LOD:** merge branches per tree or use instancing; 2-3 tree
  variants per region with seeded scale 0.8-1.25, rotation and slight tint;
  distant trees use lower-detail structural variants or impostors, never
  lumpy blobs.
- **Fallen leaves, moss, flowers:** small instanced cards or vertex splat;
  keep density highest near trunks/shaded edges.

## 3. Water optics and dynamics

- **Waves:** define wave bands (analytic sines, Gerstner, or a noise/FFT
  height field); evaluate displacement and derive the normal analytically
  from the same waves so highlights and foam agree with the shape. For a
  normal-only surface (cheap ground puddle), scroll two normal maps at
  different speeds/directions and keep roughness low (0.05-0.2).
- **Reflection:** planar reflection via `Reflector` (custom shader
  perturbing projected UVs with animated normals) or a manual mirrored
  camera into a `WebGLRenderTarget`. Reflect only the visible scene; for
  performance, skip particles/sky from the reflection pass and use
  256-512 px targets. Reflections update with camera movement every frame.
  For cheap non-planar water, use the sky environment + Fresnel.
- **Refraction/colour:** use a side-aware Fresnel mix between reflection
  and refracted/attenuated colour; shallow water shows the bed (sand,
  pebbles, caustics) through the surface; deep water darkens with
  attenuation colour/distance. Avoid a flat opaque cyan plane and avoid
  covering the reflective surface with a second opaque plane.
- **Edges:** fade alpha at the ellipse/shore (`edgeFade`, soft alpha
  gradient) so ponds blend into the shore; never leave a square plane edge
  visible. Darken and slick the 0.3-0.8 m wet band on adjacent rock/sand.
- **Foam and glints:** derive from the shared wave/crest metric (or flow
  advection) rather than a scrolling texture unrelated to the waves; gather
  foam on shorelines, rocks and falls; streak tails behind movers.
- **Caustics:** animated additive network on the submerged bed; derive from
  the same surface normals/refracted rays where possible, fade with depth
  and respect shadows; never a uniform scrolling texture over the whole
  floor or a flat cyan sheet.
- **Ripples:** soft, irregular, low-alpha expanding rings or normal
  perturbations around objects, rain drops and fountains; each puddle owns
  its ring state (no shared uniform array), and rings fade. Better to
  perturb the water normal/reflection than to paint bright concentric
  decals on the ground.
- **Falls, fountains, mist:** vertical waterfall ribbons with additive
  streak shader + velocity stretch, splash crown/particles where water
  meets water, GPU mist particles at the base (soft sprites, DPR-scaled,
  clamped close-range size). Bounded particle counts (250-600).
- **Rain:** combine falling streaks/points, wet-surface darkening and lower
  roughness, puddles with ripples, occasional splashes, and optional mist.
  Rain should obey wind and depth/scale.
- **Bioluminescence:** additive filaments/sparks tied to ripple crests
  around the hull/shore, not a uniform neon rectangle; dark water stays
  dark.

## 4. Sky, atmosphere and weather

- **One sky model:** gradient or atmospheric-scattering sky dome shared by
  the visible sky, fog, sun direction and environment map. `Fog` colour
  equals the horizon colour at every time of day; exponential fog reads
  more naturally than linear for depth. Avoid fog that hides the subject.
- **Aerial perspective:** distant ridges/layers desaturate and shift
  toward the sky colour; keep foreground contrast. Backlit, front-lit and
  side-lit ranges step back in value.
- **Sun / sky / environment:** a bright sun disc and wide aureole in the
  sky, a single shadow-casting `DirectionalLight` for lighting, and
  `scene.environment` baked from the sky through PMREM (refresh when the
  light preset changes, ~every 6th frame during blends). Do not let the
  environment act as a second sun; remove solar energy from HDRI fill.
- **Volumetric light:** 1-3 hero shafts with soft-edged additive cones
  aligned to their light, fading with height and view angle; fog matching
  the horizon. Bounded boxes/volumes only, never an unbounded world volume.
- **Clouds:** either layered sky shader clouds or stylised cloud sprites/
  planes; cloud shadows use one soft, edge-faded plane just above the
  ground, larger than the visible ground so borders stay off-camera,
  scrolling with time and drifting noise. No visible rectangular edges.
- **Time of day:** one keyframe table drives sky stops, fog colour/density,
  sun/moon direction, sun+/hemisphere colours/intensities, environment
  intensity, exposure, bloom strength/threshold, night factor and window
  emissive. Interpolate between neighbouring keys and derive the sun
  position from elevation/azimuth. Golden hour and night usually look more
  authored than flat noon; spend more of the cycle on them.

## 5. World layout, growth and time

- **Determinism:** one seeded PRNG drives layout, scatter and animation;
  expose `?seed=`, `?t=`, `?tod=`, `?static=1`, `?view=`. Same seed must
  give byte-identical layout (hash it in the QA check); two different seeds
  must visibly vary.
- **City blocks:** road hierarchy with real lane widths (3.2-3.6 m), curbs
  (0.15 m), sidewalks 2-4 m, parcels with setbacks and building footprints
  that do not overlap; buildings have base/body/crown and material roles.
  Height/density falloff from a centre or along a main street.
- **Growth/build-up:** per-part start delays ordered by support
  (foundation -> frame -> floors -> facade -> roof), easing with a small
  overshoot (about 1.05), and every offset exactly zero at progress 1.
  Verify at progress 0, 0.5 and 1.
- **Traffic/life:** prefer instanced movers on deterministic splines with
  lane offsets and spacing constraints; headlights are small emissive
  meshes plus at most a couple of real lights; no collisions visible.
- **UI over the scene:** only when the request asks for controls. Keep it
  small, responsive, keyboard reachable, above `env(safe-area-inset-bottom)`,
  without covering the hero; hide/de-emphasise it in hero captures or offer
  `?static=1`/`?ui=0`.
