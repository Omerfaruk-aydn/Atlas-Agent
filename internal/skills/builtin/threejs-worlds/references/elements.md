# Scene vocabulary: named elements and real sizes

Generated scenes turn into "toy sets" when the brief says only "a town" or
"a cabin". The reference method that lifts the result is to name the
architecture, landscape and water elements precisely, then say **where** each
belongs. This file is the vocabulary with dimensions and build rules (metres,
three r187). Combine it with `references/effects.md` for the surface and
optical pass.

## 1. The layered prompt

Write the brief as a compact stack, not one adjective-heavy sentence:

```text
Thesis: warm dusk alpine market town built into a valley, muted stone and
timber with saturated red roofs, one golden hour accent.
Composition: mountain market square -> public steps -> arcade + clock tower
carrying a tram track -> timber houses (gable roofs, dormers, bay windows)
-> stepped cascade feeding a wildlife pond -> drift and layered planting.
Now look closer: peeling paint on timber walls, brick offset and mortar on the
arcade, clearcoat and specular streak on the tram, contact shadows under the
stalls, foam wake behind the ducks, planar reflection in the pond, volumetric
shafts through the valley, cloud shadows across the square.
Required shots: wide dusk hero, night close-up of the tavern windows,
water-level reflection, detail shot of the arcade stonework.
```

Keep the list short enough to verify: every noun becomes geometry, every
close-up phrase becomes an effect on a named surface. If a term does not
change what is built, cut it.

Write each repeatable part as a small builder function in the page module
(`gableRoof`, `dormer`, `stoneArcade`, `balustrade`, `steppedCascade`,
`driftPlanting`, `catenaryLights`, ...). Set
`group.userData.atlasElement = '<element_name>'` (`gable_roof`,
`stone_arcade`, `stepped_cascade`, ...) on its root object, and prove it on
screen with a frustum-aware tag check such as `verifyTags(scene, camera,
'atlasElement', [...])` from `references/qa.md` section 1b.

## 2. Town and architecture kit

| Element | Real size / proportions | Build recipe |
|---|---|---|
| **Market square** | 18-28 m wide; stall footprint 2.4 x 1.8 m, counter height 0.95 m, canopy 2.3-2.6 m | Paved slab with brick/tile pattern slightly inset from grass; 4-8 stalls on a loose rectangle around a centre feature (well, clock, tree); leave a clear pedestrian spine. |
| **Public steps** | Rise 0.15-0.17 m, run 0.30-0.35 m, width 3-6 m; landings every 8-12 steps | Stacked bevelled boxes with side cheek walls and a landing; top landing becomes a plaza edge. Keep treads wide enough to read from the hero camera. |
| **Pocket park** | 6-12 m across | Low hedge or stone rim, 2-3 benches (0.45 m seat), 1 specimen tree, path cross; scale contrast against the square. |
| **Gable roof** | Pitch 30-45 deg; eave overhang 0.35-0.6 m; ridge height 2.5-4.5 m above wall | Two sloped slabs plus gable-end triangles; add fascia boards, ridge cap and the procedural shingle material from `references/effects.md`; never a single rotated box. |
| **Dormer** | 1.4-2.2 m wide, 1.2-1.6 m high, window 0.7-1.0 m | Small gabled box sitting through the roof plane with its own tiny roof, cheeks, window and trim. |
| **Bay window** | 1.6-2.6 m wide, projects 0.35-0.6 m | Boxy or angled projection over 1-2 storeys with a small roof, mullions and interior-mapped glass. |
| **Arcade / stone arches** | Bay 3.0-4.0 m, pier 0.6-1.0 m, springing at 3.2-4.0 m, arch rise 1.2-1.8 m | Piers + `Shape` with semicircular/segmental holes or extruded repeated arch modules; balustrade on top; procedural brick/stone material on the masonry and AO under the arches. |
| **Balustrade** | Height 0.95-1.1 m, baluster spacing 0.18-0.3 m | Top/bottom rails plus repeated lathe/bevel balusters merged or instanced; posts at ends. |
| **Loggia** | Depth 2-3 m, opening height 2.6-3.2 m | Recessed gallery behind a colonnade: back wall, columns, entablature, steps; shadow-rich within the arcade rhythm. |
| **Clock tower** | 5-9 m square base, 18-32 m tall, clock face 2.5-4 m diameter | Tapered shaft with base plinth, stone bands, corner quoins, belfry with openings, pyramid/helmet roof, clock face with hands at distinct times. |
| **Tram** | Body 2.4 x 3.1 m, length 12-16 m per car, rail gauge 1.435 m, floor 0.35 m above rail | Bevelled lower body, rounded roof, window band (glass + frames), doors, bogies, pantograph; `MeshPhysicalMaterial` clearcoat 0.9, roughness 0.28 for the painted body and a crisp sun streak. |
| **Tram stop / transit shelter** | Platform 0.25-0.3 m high, shelter 3.5 x 2.0 m, roof 2.5 m | Platform slab, glass/metal shelter with cantilever roof, bench, stop sign, timetable board; keep it beside the track, not on it. |
| **Catenary street lighting** | Poles 6-8 m, span 15-25 m, wire sag 0.4-0.8 m | Tapered poles with brackets, catenary curve (`CatmullRomCurve3` or sagged tube) between poles, hanging lamps as small emissive meshes (not real lights) with bloom. |

## 3. Landscape and water systems

| Element | Real size / proportions | Build recipe |
|---|---|---|
| **Stepped cascade** | Total drop 2.5-5 m over 3-5 basins, each lip 0.4-0.9 m high, width 2.5-5 m | Tiered rock shelves with noise-displaced meshes (effects.md displacement); water ribbons on each tier with a flow-map shader; foam/ripple planes at each lip; mist particles at the base. |
| **Wildlife pond** | 6-18 m across, shoreline irregular | Shallow basin mesh (dark bed, sand/pebble ring), planar-reflection water (effects.md section 5, ellipse edge fade) at the waterline, lily pads, reeds (alpha cards), ripples around rocks/ducks. |
| **Bubbling boulder** | 0.8-2.2 m diameter | Noise-displaced rock mesh, moss on top, water stream ribbon from a notch, soft impact ripples at the waterline and a small foam ring. |
| **Drift planting** | Ribbon beds 0.6-1.6 m wide following a contour or shoreline | Curved strips of low flowers/groundcover (instanced quads or small blobs) in 2-3 colours; keep a clear flow line, repeat along the shore. |
| **Layered planting** | Groundcover 0.2-0.5 m -> shrubs 0.8-1.8 m -> understorey 2-4 m -> canopy 7-14 m | Four vertical bands with decreasing density upward; each band uses 2-3 species colours and alpha-card foliage / fractal trees from effects.md; instance the bulk, hand-place hero plants. |
| **Specimen tree** | 6-12 m tall, crown 4-8 m, trunk 0.3-0.6 m | One focal fractal tree (depth 5) or merged custom tree at a plaza corner or garden; slightly larger and more detailed than the repeated background trees. |
| **Cliff / waterfall wall** | 8-25 m tall, 10-30 m wide | Displaced cliff layers with different amplitude; cracks darker, moss up-facing; vertical waterfall ribbon with additive streak shader + mist particles at base + wet darkened rock band beside the flow. |
| **Forest edge** | 100+ trees for a valley | 3 instanced tree variants (conifer/deciduous) with seeded scale 0.8-1.25 and rotation, density falloff toward the clearing; a few hero trees near the camera with real branch structure. |

## 4. Water interaction details

Name these explicitly; they are what make water feel alive:

- **Foam wake** behind every moving duck/boat (effects.md foam wake), attached
  to the mover group so it turns with it.
- **Impact ripples** around boulders, fountain jets and wading birds
  (effects.md impact ripples).
- **Splash crown** at a fall base or fountain jet: a small ring of stretched
  droplets or additive foam cone plus particles, only where water strikes water.
- **Shoreline foam** where water meets rock or sand: a thin light foam band
  (vertex colour or alpha card strip) following the waterline.
- **Wet edge darkening**: 0.3-0.8 m band of darker, lower-roughness material on
  rock/sand at the waterline.

## 5. Density checklist for a believable place

- [ ] At least 3 depth layers: foreground framing (plant/rock/arch), hero
      middle (square/tram/cabin), far background (ridges/forest/sky haze).
- [ ] One dominant focal element and 2-3 supporting landmarks; the eye has a
      path from entry (steps/bridge/path) to focal point.
- [ ] Walls are not empty planes: windows, trim, plinths, signs, gutters,
      brackets and a few props break up every large surface facing the camera.
- [ ] Ground is never one flat colour: paving pattern, path transitions, grass
      tufts, puddles/wet patches, contact shadows.
- [ ] Every repeated object differs: 8-18% scale, tint and rotation variation;
      hero objects are unique.
- [ ] No requested noun is missing from every captured view; each close-up
      shows at least one named micro-detail effect from `references/effects.md`.
