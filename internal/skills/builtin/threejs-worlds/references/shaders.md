# Material patching, shaders and procedural effects (three r187)

Prefer patching built-in materials with `onBeforeCompile` over writing a
`ShaderMaterial` from scratch: the patched material keeps PBR lighting,
shadows, fog, tone mapping and instancing. Write a full `ShaderMaterial`
only for effects the PBR pipeline does not cover (sky dome, water surface,
portal, particle field, screen-space effect).

## 1. Patching rules that prevent silent failures

- `onBeforeCompile` runs once per compiled program. Put uniforms on
  `shader.uniforms` and keep the shader object:
  `material.userData.shader = shader;` then update
  `material.userData.shader.uniforms.uTime.value = t` each frame.
- **Cache key:** every patched material must set
  `material.customProgramCacheKey = () => 'unique-patch-name'`. Three caches
  compiled programs by material type; without a distinct key another
  same-type material can receive a cached program with your patch missing
  or with a different patch.
- **Shadows for vertex patches:** a patch that moves vertices must also be
  applied to a depth material, or the shadow renders from the unmoved mesh:

```js
const depth = new THREE.MeshDepthMaterial({ depthPacking: THREE.RGBADepthPacking });
depth.onBeforeCompile = patch;            // same patch as the visible material
mesh.customDepthMaterial = depth;
```

- Sharing one patched material shares its uniforms across every mesh using
  it (good for time/night uniforms). For per-object variation use separate
  material instances with the same cache key, or instance attributes
  (`instanceColor`, instanced buffer attributes).
- Changing `transparent`, `side`, `blending`, `flatShading`, `vertexColors`,
  `dithering` or adding/removing a texture triggers a recompile and new
  program; set those at construction, not per frame.

## 2. Injection points in built-in shaders (r187)

- Vertex: `#include <begin_vertex>` declares `vec3 transformed = vec3(position)`;
  `#include <beginnormal_vertex>` declares `vec3 objectNormal`;
  `#include <project_vertex>` sets `gl_Position`.
- Fragment: `#include <common>` for declarations/helpers;
  `#include <color_fragment>` after `diffuseColor` is assembled from map and
  vertex colours; `#include <normal_fragment_maps>` where `normal` and
  `roughnessFactor` exist; `#include <emissivemap_fragment>` to add to
  `totalEmissiveRadiance`; `#include <opaque_fragment>` writes `gl_FragColor`
  before tone mapping (old `output_fragment` no longer exists);
  `#include <dithering_fragment>` for final gl_FragColor tweaks.
- Standard/Physical fragment shaders already provide view-space `vNormal`
  and `vViewPosition`; GLSL `saturate` is defined in `<common>`.

## 3. Custom shader conventions

- `ShaderMaterial` compiles as GLSL ES 3.00 (three adds a compatibility
  `gl_FragColor`/`texture2D` layer). Leave `glslVersion` unset unless you
  deliberately write `out vec4`; setting `THREE.GLSL3` removes the
  `gl_FragColor` alias and breaks many snippets.
- Always end a visible-material fragment shader with:

```glsl
  #include <tonemapping_fragment>
  #include <colorspace_fragment>
```

  The uniforms/built-in colours are linear; without these includes output is
  too dark compared with built-in materials. (When rendering into an HDR
  composer target, three disables them in the target pass and `OutputPass`
  applies the single display transform, so including them is correct in
  both paths.)
- Do the same for raymarched/sky shaders that bypass the PBR pipeline; a
  raw sky shader is unmapped by tone mapping, so author its display colours
  deliberately.
- In a `RawShaderMaterial`, declare built-in uniforms (`projectionMatrix`,
  `modelViewMatrix`, `normalMatrix`, `modelMatrix`, `viewMatrix`,
  `cameraPosition`) yourself; do not put them in `uniforms` (the renderer
  overwrites them per draw).
- Colour: do all lighting/mixing in linear space, decode sRGB inputs when
  you implement them manually, and let tone mapping compress at the end.
  Never apply gamma twice.

### GLSL safety rules

- `pow(x, y)` with `x < 0` (or `x == 0 && y <= 0`) is undefined and yields
  NaN. Use `x * x` for squaring, `pow(max(1e-4, x), p)` otherwise.
  Under HalfFloat bloom one NaN pixel turns the whole frame black.
- Guard `normalize(vec3(0))` with `+ vec3(1e-5)`, `sqrt(negative)` with
  `max(0.0, x)`, and `atan(0.0, 0.0)`.
- `smoothstep(a, b, x)` needs `a < b`; write `1.0 - smoothstep(lo, hi, x)`
  for a falling ramp.
- Use integer/hash helpers based on bit-mixing or `fract(p * 0.1031)` over
  `sin()` hashes for stable noise across GPUs. Keep cell IDs integer-based.
- `dFdx`/`dFwidth` only in uniform control flow (no derivatives inside
  `if` branches that vary per pixel or inside dynamic loops).
- Use float literals (`1.0`, `2.0 * PI`), keep labels/ids in a `#define
  DEBUG_MODE`-style switch to render distance/normals/ids while debugging,
  and check the browser console for compile logs after each shader edit.

## 4. Proven pattern snippets

Read these as starting points adapted to the scene's palette and scale;
share one uniforms object (`U.uTime`, `U.uWind`, `U.uNight`, `U.uSunDir`)
driven by the simulation clock / `?t=` / `setState({ t })`.

### Fresnel rim (state readability, silhouette separation)

```js
material.onBeforeCompile = (shader) => {
  shader.uniforms.uRimColor = { value: new THREE.Color(0x33ccff) };
  shader.uniforms.uRimPower = { value: 3.0 };
  shader.uniforms.uRimStrength = { value: 1.2 };
  shader.fragmentShader =
    'uniform vec3 uRimColor;\nuniform float uRimPower;\nuniform float uRimStrength;\n' +
    shader.fragmentShader.replace('#include <emissivemap_fragment>',
      `#include <emissivemap_fragment>
       float fres = pow(max(0.0001, 1.0 - saturate(dot(normalize(vNormal + vec3(1e-5)), normalize(vViewPosition + vec3(1e-5))))), uRimPower);
       totalEmissiveRadiance += uRimColor * fres * uRimStrength;`);
};
material.customProgramCacheKey = () => 'fresnel-rim';
```

### Wind sway (foliage, flags, banners)

Displace in object space before `<project_vertex>` (after `instanceMatrix`
is composed, read the instance translation column for per-instance phase),
scale by height so bases stay planted, and apply the same patch to the
`customDepthMaterial`.

```glsl
#include <begin_vertex>
#ifdef USE_INSTANCING
  float phase = instanceMatrix[3].x + instanceMatrix[3].z;
#else
  float phase = 0.0;
#endif
float h = max(position.y, 0.0);
transformed.x += sin(uTime * 1.5 + phase) * 0.08 * h * uWind;
transformed.z += cos(uTime * 1.1 + phase) * 0.05 * h * uWind;
```

### Lit windows at night (hash per window cell)

```glsl
#include <emissivemap_fragment>
float cell = fract(sin(dot(floor(vMapUv * vec2(24.0, 6.0)), vec2(12.9898, 78.233))) * 43758.5453);
float lit = step(0.35, cell) * uNight;          // ~65% of rooms, stable per cell
totalEmissiveRadiance += vec3(1.0, 0.78, 0.5) * lit * (0.6 + 0.6 * cell);
```

Use a stable integer hash instead of a sine hash when the grid is large or
the camera moves close. Keep per-window emissive below the bloom threshold
for distant facades; only nearby signs/lamps should bloom.

### Snow on upward faces

```glsl
#include <normal_fragment_maps>
{
  vec3 wn = inverseTransformDirection(normal, viewMatrix);
  float snow = smoothstep(0.55, 0.85, wn.y) * uSnow;
  diffuseColor.rgb = mix(diffuseColor.rgb, vec3(0.93, 0.95, 0.98), snow);
  roughnessFactor = mix(roughnessFactor, 0.7, snow);
}
```

Add noise to the threshold for patchy cover; do not let snow sit on
vertical walls (test world normal y).

### Scrolling emissive band / dissolve edge pulse

Inject a varying for `uv` or local `position`, then add to
`totalEmissiveRadiance`:

```glsl
float scroll = fract(vCookUv.y * 6.0 - uTime * 0.5);
float band = smoothstep(0.46, 0.5, scroll) * smoothstep(0.54, 0.5, scroll);
totalEmissiveRadiance += uPanelColor * band * 2.0;
```

For a spawn/dissolve threshold with a hot edge, hash `floor(localPos * 12)`
and `discard` cells below `uProgress`; add edge colour just above the
threshold. `discard` disables early-Z, so limit it to the spawning object.

### Gradient sky dome with sun disc + halo

A `BackSide` sphere (`depthWrite: false`, `fog: false`, `frustumCulled =
false`) with a shader mixing horizon -> zenith by `pow(max(0.0001, h), 0.6)`,
a tight `pow(max(0.0001, dot(dir, sunDir)), 800.0)` sun disc and a wide
`pow(..., 8.0) * 0.25` aureole. Set fog colour to the horizon colour; put
the horizon stop slightly below 0 so fog meets the sky without a seam.
Bake the same sky (without a competing sun disc) into `scene.environment`
through `PMREMGenerator.fromScene()`.

### Water / puddle normal perturbation

For cheap wet ground: `MeshStandardMaterial` on a plane with a canvas
normal/roughness map scrolled in two directions at different speeds,
`roughness` 0.05-0.2, `metalness` 0, environment map for reflections.
Rain rings are best done by perturbing the water normal/reflection UV with
soft irregular rings and a fading alpha, not by painting bright concentric
discs on the surface. Each puddle gets its own ring uniform array/delta so
puddles do not share one ripple state.

## 5. Debugging shaders

- Give every custom material a `name`; keep a `DEBUG_MODE` uniform to show
  albedo, normals, depth or UVs in place of the final colour.
- If a material renders magenta or black: check console compile messages,
  verify uniform names/types match the shader, confirm textures are loaded
  and colour-space assignments, and confirm the mesh has the attributes the
  shader reads.
- Test vertex-patched shadows by moving the sun/shadow in a still; if the
  shadow stays still, `customDepthMaterial` is missing.
- Verify HDR safety with the bloom pass enabled: any black frame or
  sparkling pixels usually trace back to `pow`, `normalize` or a zeroed
  vector.
