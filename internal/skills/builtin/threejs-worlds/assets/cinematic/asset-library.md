# GLB asset library

`createAssetLibrary({ maxBytes, maxTriangles })` loads a version 1 manifest and self-contained GLB LODs using the locally bundled Three.js loader. Budgets apply to the sum of all LOD files and triangles, defaulting to 32 MiB with no triangle limit unless explicitly supplied. The manifest must identify the source and provenance, use metres, provide finite bounds, and list consecutive LODs with exact byte and triangle counts. Files are restricted to local names relative to the manifest; external GLB resources are rejected. Bounds are checked against each model with 5% tolerance (at least 2 cm). Author all LODs with the same origin and extents. The loader checks decoded geometry, but it does not authenticate the asset's provenance.

```js
import { createAssetLibrary } from './asset-library.mjs';
const library = createAssetLibrary({ maxBytes: 16 * 1024 * 1024, maxTriangles: 100000 });
const asset = await library.load('./assets/water-wheel/manifest.json');
const wheel = asset.instantiate({ distances: [0, 15, 35] });
scene.add(wheel);
// Once all instances are removed and no longer rendered:
library.dispose();
```

Distances are in world metres, strictly increasing from zero; Three.js automatically updates the active LOD when the scene is rendered. Each instance has its own transform and LOD state while sharing the library's geometry, materials and textures. Remove every instance before disposing the library; disposal is idempotent and invalidates future instantiation. Failed loads reject with context and release loaded resources. A disposed library cannot be reused. Changing shared material properties affects all instances.

Serve this directory over HTTP and open `mill.html?wheel=asset` to select the Blender wheel; loading failure stops initialization and is surfaced as an error. Omit the parameter to retain the procedural wheel. `node --test asset-library.test.mjs` exercises GLB loading, LOD selection, shared resources, budgets, failure and disposal.

For a neutral product inspection, serve this directory over HTTP and open `asset-studio.html?manifest=./assets/water-wheel/manifest.json`. The `manifest` parameter accepts another manifest URL accessible to the browser; `lod=0` selects the initial level. The on-screen selector switches levels, and the panel shows dimensions and triangle count. The camera and floor are fitted from the manifest bounds. `node asset-browser-check.mjs OUTPUT_DIRECTORY` uses local Chrome and Playwright to check LOD transitions and create scene and studio screenshots with non-local requests blocked.
