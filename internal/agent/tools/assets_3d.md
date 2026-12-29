Search, inspect and download free 3D assets from Poly Haven, ambientCG, Khronos glTF Sample Assets, Three.js examples, and Sketchfab. Check each asset's attribution and upstream license before use; sample model terms can vary.

- `search`: use `source` (default `all`), `type`, `query`, `license`, and `limit` (up to 20). Partial provider failures appear in warnings.
- `info`: provide an exact `asset_id`; prefix it with `polyhaven:`, `ambientcg:`, `khronos:`, `threejs:`, or `sketchfab:` to select a provider.
- `download`: use an asset ID, optional `resolution`, `format`, and workspace-relative `dest`. Files are saved under `assets/3d/<id>` by default with `ATTRIBUTION.md` and `manifest.json`. Sketchfab downloads require `SKETCHFAB_API_TOKEN`.
- `inspect`: set `path` to an existing workspace `.glb` or `.gltf`. Downloaded models are inspected automatically. Results include named nodes, material summaries, bounds, animation names, and Draco/Meshopt/KTX2 requirements.
