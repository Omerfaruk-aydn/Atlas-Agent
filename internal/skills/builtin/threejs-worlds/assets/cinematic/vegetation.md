# Instanced trees and reeds

```js
import { createVegetation } from './vegetation.mjs';
const plants = createVegetation(THREE, {
  seed: 19, quality: 'medium',
  trees: [{ x: -8, z: -10, scale: 1.2, species: 'willow', age: 'mature' }],
  reeds: [{ x: 3, z: 4, scale: 1 }],
  terrain: (x, z) => groundHeight(x, z),
  mask: (x, z, kind) => kind !== 'tree' || dryGround(x, z),
});
scene.add(plants.group);
// At every preview or offline frame, before rendering:
plants.update(timeSeconds);
// On teardown: scene.remove(plants.group); plants.dispose();
```

Trees have tapered trunks, multi-tier branches and separately oriented leaf
geometry. Willow modifies branch and leaf direction; the default is a broadleaf
form. Set `age` to `young` or `mature` for smaller or full-scale crowns; `scale`
adds independent variation. Reed clumps use several curved tapered blades and heads. Both use GPU
instancing, not single camera-facing cards. The seeded placement and shape are
stable, and a shared time uniform drives height-dependent main bending plus
smaller leaf motion. Roots remain fixed; nearby foliage does not require an
external animation or texture. The caller chooses placements and can reject
unsuitable positions through `mask`; terrain height must be finite.

Low, medium and high cap trees at 12/20/30 and reed clumps at 150/300/500;
an over-budget request fails instead of silently dropping vegetation. Inspect
`stats` for counts and approximate vegetation draw calls. These budgets are a
starting point, not proof of performance. Matching depth and distance materials
apply the same wind to directional, spot and point-light shadows. Frustum culling
is disabled on vegetation meshes so displaced foliage cannot pop at the screen
edge; account for this when choosing budgets. Render and
inspect wide and close frames, silhouette, scale, motion and frame time on the
target renderer. Dispose resources when finished.
