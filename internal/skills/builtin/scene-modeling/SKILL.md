---
name: scene-modeling
description: Model and diagnose 3D geometry, architecture, silhouettes and glTF or Blender assets.
---

# Scene modeling

Use for 3D geometry, modeling, topology, architecture or asset requests.
Do not use for CSS/UI shapes, an unrelated 2D illustration, or lighting-only
work. Follow `threejs-worlds` for browser scenes or `blender-modeling` for
Blender tools and export; this guide complements those workflows.

Diagnose silhouette, scale and junctions in a neutral clay view before adding
textures. Record dimensions and reference axes. Build real openings, reveals,
overhangs and contact joints. Use bevels sized against the object and camera;
inspect close and wide views for collapsed or inconsistent edges. Weighted
normals can improve planar shading but do not change the silhouette or repair
bad topology. Check the result in the intended renderer after export.

For repetitive architecture use measured grammar, seeded placement and
instancing; retain local variations and ensure arches remain physically open.
When suitable, exported `cinematic/architectural.mjs` provides
`createStationArchitecture({seed, arches, span, pier, depth, springHeight,
upperHeight, materials})` and returns `{group, dimensions, dispose}`. Adapt
the geometry to the brief; the station is not a finished replacement scene.

Use SDFs when a smooth implicit form is useful and check its resolution and
edge fidelity. Displacement moves existing vertices and needs sufficient
tessellation; normal maps change lighting, not geometry or silhouette.
Avoid blindly increasing polygons, hiding seams in bloom, or claiming Blender
modifiers will survive glTF export without checking the exported mesh.

Acceptance: measure key dimensions; inspect silhouette and connections in
wide and close views; check finite positions/normals, face orientation,
openings, UV seams and intersections; reopen the glTF in the target renderer
and report actual checks, performance and remaining defects.

Technical references: https://threejs.org/docs/pages/MeshStandardMaterial.html
and https://docs.blender.org/manual/en/latest/modeling/modifiers/modify/weighted_normal.html
