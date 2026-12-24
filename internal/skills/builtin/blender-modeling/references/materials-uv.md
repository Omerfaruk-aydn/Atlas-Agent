# Materials, UVs, baking and look-development

Companion to `SKILL.md` for surfacing a model. Identify what each map
encodes before wiring anything; check the target (Blender render, glTF/GLB,
web engine) and whether the surface is a coating over a substrate.

## 1. PBR channel meanings

| Source | Interpretation | Connection / rule |
|---|---|---|
| Base colour, emissive | sRGB for ordinary PNG/JPEG; linear EXR/OCIO only if authored that way | Base Color / Emission Color |
| Metallic, roughness, AO, opacity, height | Non-Color (linear data) | Separate scalar channels; invert smoothness when converting to roughness |
| ORM / ARM packed | Non-Color: red = AO, green = roughness, blue = metallic | One packed texture is fine; check channels individually |
| Tangent-space normal | Non-Color; Blender/OpenGL convention is +Y green up | Normal Map node; flip green for DirectX (`-Y`) sources |
| Height/displacement | Linear | Bump changes shading only; displacement needs real tessellation and changes the silhouette |

- If the same image is used as both colour and data, use independent image
  datablocks with the correct colourspace.
- AO is a scalar input: do not multiply AO into albedo that will receive
  physical lighting, and do not stack vertex AO + aoMap + an AO post pass on
  the same surfaces.
- Clean painted surfaces are dielectric (metallic 0); exposed raw metal is
  metallic. Mixed states use masks that follow wear/edges/chips, not noise.
- Roughness: 0.08-0.2 polished metal/wet glass, 0.25-0.45 brushed metal or
  satin paint, 0.5-0.7 matte plastic/dressed wood, 0.75-0.95 rubber, raw
  concrete, fabric. Vary roughness with purpose (polished handling edges,
  rough cavities, worn patches) rather than tinting only.
- Transparent/translucent: glass/liquids use transmission + IOR (~1.5) on a
  closed mesh for refraction; clearcoat/coat weight + coat roughness for
  lacquer; sheen for cloth; subsurface scale must match object scale.
- Alpha: `alpha clip` (cutout) is cheap and writes depth; `alpha blend` is
  sorted and can halo. Keep exported alpha mode/cutoff consistent with the
  target engine.

## 2. Finish layers (where realism lives)

- Start from a physical feature size: if a 100 mm patch spans 500 px, a
  0.4 mm grain is about 2 px wide; finer bumps turn into noise or vanish
  under denoising. Separate broad roughness variation from fine relief and
  keep high-contrast damage out of the base colour unless the real finish
  shows it.
- Place wear where handling/weather explains it: lighter worn edges and
  raised corners, darker grime in cavities and crevices, rust at chips and
  water traps, dust low/under, moss on up-facing surfaces, wet darkening
  near the base, soot above flames/lamps. Keep clean areas between worn
  ones so the eye reads contrast; avoid uniform noise overlay.
- Use baked curvature/pointiness masks (or pointiness in Blender) to
  drive edge wear and cavity dirt; test masks before relying on them.
- Decals/labels: project as a separate thin offset mesh or decal with
  polygon offset, check clearance and whether they should be baked into the
  texture for export.
- Trim sheets and tileable textures save memory on repeated architecture;
  match texel density across adjacent pieces and avoid visible tiling
  repetition in hero views.

## 3. UV layout

- Unwrap for the texture set that will be used: split seams at intentional
  hard shading edges for tangent-space bakes, put extra seams on undersides
  and occluded sides, minimise stretch on large visible surfaces.
- Check with a checker grid and stretch diagnostic: zero-area faces, overlap,
  distorted islands, collapsed UVs. Overlapping is allowed only on purpose
  (mirrored halves, repeated bolts); for unique bakes move stacked copies
  outside the 0-1 tile so they do not bake over each other.
- **Texel density** for a square texture = `resolution * sqrt(UV area) /
  physical area` (px/m). Example: at 2048 px, 512 px/m gives a 4 m span
  across the full tile, so a 1 m face uses a quarter of one axis (1/16 of
  the tile area). Choose density from camera distance and memory budget
  (props at 2-10 m: 512-1024 px/m; hero close-up: 1024-2048 px/m).
- Keep one consistent density across an asset (measure island min/max as
  well as mean; a good mean can hide a collapsed island).
- Pack islands with adequate padding for bake dilation and mipmaps: about
  4-8 px at 1024-2048 (more on dark/transparent edges). Leave room for
  dilation; do not let islands touch tile borders.
- Lightmaps need unique non-overlapping padded coverage in their own UV
  map; keep the first UV map for tiling textures.

## 4. Baking (high -> low)

- Decide which surface carries detail (high mesh or procedural material)
  and which UV layout receives it. Keep the high-poly source until the low
  mesh passes silhouette/UV/bake checks.
- Check the pair: low mesh, matching high objects, active UV layer,
  normals/scale/coverage. Overlapping high/low surfaces are expected during
  projection; the low mesh must be clean and its UVs unique for a unique
  bake.
- Set extrusion/cage or max ray distance to the smallest value that
  includes all required relief without sampling neighbouring parts; use a
  matching cage/low topology for complex close assemblies or bake one pair
  at a time.
- Run a low-resolution diagnostic bake first (normal/AO/curvature), inspect
  outputs, then bake final maps (base colour, normal, roughness, metallic,
  AO, opacity) and pack ORM if the target uses it.
- Match triangulation and tangent basis between bake and export.

| Artifact | Likely cause / fix |
|---|---|
| Black holes or missing edges | Winding, ray reach, cage coverage, wrong high/low selection |
| Slanted fasteners / wavy cylinders | Low silhouette or projection direction off; refine low or split the bake |
| Dents look raised | Normal green channel convention flipped (DirectX vs OpenGL) |
| Seams appear only at distance | Insufficient bake dilation/mip padding, tangent splits or triangle diagonal mismatch |
| Uniform or tinted data maps | Wrong colourspace (data read as sRGB), wrong material socket, channel packing error |
| Curvature flat | Flat or non-dense high source; use a denser sculpt or fallback |

## 5. Look-development and lighting

- Use a repeatable rig for material approval: broad soft key above and to
  one side, weaker fill, narrow rim/back light; large reflection panels and
  dark cards for polished metal/glass so curvature has bright and dark
  contours. Interior: start from openings and practical light positions,
  add bounce deliberately. Exterior: align sun and sky direction; avoid a
  doubled sun.
- Choose emitter size from the highlight: a larger area light closer to the
  subject gives broader, softer highlights. Do not equate electrical watts
  with emitted radiant power.
- HDRI + separate key/fill or a 3-point rig; keep a consistent display
  transform (AgX or ACES) across comparisons. Add neutral grey/reflective
  reference spheres when judging material response.
- Lens and framing: ~50-85 mm equivalent for neutral product shots (longer
  lens flattens perspective for a given crop); short lens close-up
  exaggerates the nearest edge. Lock the camera, move one light at a time,
  check the largest reflective surface first, and keep contact shadows
  attached to the support.
- Inspect the final view at thumbnail size and the key feature at 100%.
  Compare a sharp render with DOF around branding/edges.
- Review three looks before accepting a material: neutral soft light
  (honest albedo/form), grazing hard key (exposes plastic highlights,
  missing normals, uniform roughness, tiling) and reference-matched light.

## 6. Verify for the target

- Confirm the material reads under the scene's own lighting, not only in a
  model viewer. Check exported texture roles (sRGB vs linear), normal
  convention, alpha mode/cutoff, texture sizes and missing images.
- Check the rendered result at actual size for sparkles, stretched grain at
  seams, lost lettering, black metal (dark environment) and clipped
  highlights.
