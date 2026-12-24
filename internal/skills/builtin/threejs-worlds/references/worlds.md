# Procedural worlds: layout, growth, terrain, time

## 1. Determinism

```js
function mulberry32(a) { return () => { let t = (a += 0x6D2B79F5); t = Math.imul(t ^ (t >>> 15), t | 1);
  t ^= t + Math.imul(t ^ (t >>> 7), t | 61); return ((t ^ (t >>> 14)) >>> 0) / 4294967296; }; }
const seed = Number(new URLSearchParams(location.search).get('seed')) || 1337;
```

- One PRNG stream per system (roads, parcels, buildings, traffic), each seeded
  from the world seed, so adding cars does not change the city.
- Simulation time is a number you advance, not `Date.now()`. `?t=` jumps to a
  time; `?static=1` freezes it. Restart rebuilds from the seed.
- Add a check that hashes the generated layout (positions and sizes rounded)
  and compares two builds of the same seed.

## 2. City layout

- Roads first: a primary grid or radial spine, then secondary streets grown
  from intersections with a probability that falls with distance from the
  centre; snap new roads to nearby intersections; avoid slivers.
- Blocks are the faces between roads; subdivide into parcels by recursive
  splitting along the long axis with a minimum frontage (8-15 m).
- Density: `d = exp(-r^2 / sigma^2)` from 1-2 centres plus low-frequency noise.
  Height from d with a lognormal spread: towers in the core, mid-rise ring,
  houses and parks at the edge. Parks and plazas replace some parcels, not
  random holes.
- Every building faces a street; setbacks from the curb are consistent per
  street type.
- Street furniture follows the road: lamps every 25-35 m on alternate sides,
  trees between lamps, crosswalks at intersections.

## 3. Growth over time

- An event queue drives growth: road segment, then parcels along it, then
  buildings with construction animation. Each event has a time; the simulation
  clock releases them. Speed controls (pause, 1x, 4x) scale the clock only.
- Counters (population, buildings) derive from completed events, so the UI and
  the world never disagree.
- InstancedMesh capacity is allocated for the final count; `mesh.count` grows
  as instances appear.

## 4. Traffic

- Lanes are polylines offset from the road centre (right-hand or left-hand
  consistently). Cars store lane, distance and speed; advance distance by
  speed x dt, wrap or turn at intersections; keep a minimum gap to the car ahead.
- Orientation from the lane tangent; headlights and taillights emissive at night.

## 5. Terrain and nature

- Height: fBm of simplex/value noise (4-6 octaves, lacunarity 2, gain 0.5);
  domain-warp before fBm for natural shapes; flatten where the city sits.
- Colour from slope and height through vertex colours (grass, rock, snow,
  sand) instead of tiled textures.
- Scatter trees and rocks with Poisson-disk sampling (Bridson), density from
  a mask; 2-3 instanced variants each with seeded scale 0.8-1.25 and rotation.
- Night street / alley: keep far-city towers as readable dark silhouettes
  against a slightly lighter sky; bake window dots dim into one texture
  (`emissiveIntensity` <= 1) and do not let far windows bloom into floating
  white cards. Reserve emissive + bloom for nearby lamps, signs, vending
  displays and windows. Break tall walls the hero camera sees with a base
  course, panel seams, pipes, posters, inset doors/windows and a few props;
  a single 8 m textured box reads as a flat backdrop.
- Water: for hero water write the planar reflection + dual-phase flow-map
  ripples + foam effect from `references/effects.md` section 5 instead of a
  flat plane. For a pond use `ellipse: true, edgeFade: 0.14, opacity: 0.8` so
  it blends into the shore and caustics/sand show through; for a harbour use
  `ellipse: false`. Add caustics (`ellipse: true`) on the submerged bed,
  soft impact ripples around rocks and a foam wake behind moving
  waterfowl/boats. Cheap background water
  stays a low-roughness plane with environment reflections and fog. Never stack
  two opaque water planes.

## 6. Tile worlds

Townscaper-like or dungeon worlds: Wave Function Collapse over a tile set with
adjacency rules (mxgmn/WaveFunctionCollapse, MIT). Bake the result into a few
merged or instanced meshes.

## 7. Time of day

```js
const keys = [ // hour, sky top, horizon (also fog), sun colour, sun intensity, hemi intensity, exposure, night
  [0, 0x05070f, 0x0d1424, 0x8fa8ff, 0.2, 0.15, 0.75, 1],
  [6, 0x3b2f6b, 0xff9a5c, 0xffb072, 1.2, 0.35, 0.9, 0.6],
  [9, 0x6fa8dc, 0xcfe0ee, 0xfff1e0, 3.0, 0.7, 1.0, 0],
  [17, 0x5b8fc4, 0xf6c48a, 0xffc890, 2.2, 0.55, 1.0, 0.1],
  [19.5, 0x2a2350, 0xff8a50, 0xff9060, 0.6, 0.3, 0.85, 0.7],
  [24, 0x05070f, 0x0d1424, 0x8fa8ff, 0.2, 0.15, 0.75, 1]];
```

Interpolate the two surrounding keys, set sky, `scene.fog.color`, background,
lights, `toneMappingExposure`, window emissive and bloom from the result, and
move the sun along an arc (`Spherical` from elevation and azimuth). The shadow
camera follows the sun and stays fitted to the scene bounds.

## 8. UI over the scene

Only add on-screen controls when the user asked for UI. Otherwise drive
states through URL parameters (`?view=`, `?t=`, `?tod=`, `?seed=`,
`?static=1`) and keep the canvas clean. When UI is requested, keep it small
and legible (pause / 1x / 4x, seed input, restart, counters): a semi-opaque
panel with system-ui or a single web font, 8 px spacing grid, no overlap with
the subject, hidden or minimal in hero captures. Keyboard reachable, and the
canvas still receives orbit and zoom input.
