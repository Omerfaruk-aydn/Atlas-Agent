# Parametric stone station

`architectural.mjs` builds the architectural layer of a ferry station or
waterside gallery. Dimensions are metres; X is along the facade, Y is up,
and +Z faces the water. The origin is at the middle of the facade at ground
level. It does not create water, terrain, atmosphere, cameras or lights.

```js
import { createStationArchitecture } from './architectural.mjs';
const station = createStationArchitecture({
  seed: 23, arches: 3, span: 3, pier: 0.7, depth: 1.2,
  springHeight: 2.4, upperHeight: 2.8,
  materials: { stone, trim, frame, glass, interior }, // Optional.
});
scene.add(station.group);
console.log(station.dimensions);
// On teardown: station.dispose();
```

The arch opening is a real opening; the curved ring comprises jointed wedge
stones, recessed mortar and a distinct keystone. Masonry courses use seeded instance colours.
Upper windows are recessed into openings, with jambs, mullions, transoms,
glass, curtains and an emissive backing. Layered eaves support a pitched metal
roof with ridge, seams, chimney and gutter. The default model is 11.8 m wide
and approximately 9.03 m tall; dimensions are
returned for arbitrary validated inputs. A starting wide camera is
`[14, 8, 17]` aimed at `[0, 3.4, 0]`; adjust for the brief and aspect ratio.

Supply shared Three.js materials for coherent look development. Stone and
trim should use rough, non-metallic PBR surfaces with colour, roughness and
normal maps at real scale. A glass material needs transparency to reveal the
backing. The interior's emissive surface is visible geometry, not a physical
light source: add local scene lighting where illumination is required. The
defaults are starting materials for look development; authored
textures, back facade, interior, stairs, doors and waterfront must be
designed for the particular shot. `dispose()` removes the group and disposes
internally created geometry and materials; externally supplied materials and
their textures remain the caller's responsibility.

Run `node --test architectural.test.mjs` with the bundled Three.js tree in
place. Automated ray and geometry tests establish openings and finite vertex
data; they do not replace inspection for lighting, material realism,
occlusion, visual collisions or temporal stability.
