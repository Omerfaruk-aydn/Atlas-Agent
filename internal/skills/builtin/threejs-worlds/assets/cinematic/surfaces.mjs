import { Reflector } from './third_party/three/examples/jsm/objects/Reflector.js';

const clamp = (v, lo = 0, hi = 1) => Math.min(hi, Math.max(lo, v));
const wrap = (v, n) => ((v % n) + n) % n;
function hash(x, y, seed) {
  let n = Math.imul(x ^ seed, 0x45d9f3b) ^ Math.imul(y + seed, 0x119de1f3);
  n ^= n >>> 16; n = Math.imul(n, 0x45d9f3b); n ^= n >>> 16;
  return (n >>> 0) / 4294967295;
}
function noise(x, y, cells, seed) {
  const xx = x * cells, yy = y * cells, ix = Math.floor(xx), iy = Math.floor(yy);
  const sx = xx - ix, sy = yy - iy, tx = sx * sx * (3 - 2 * sx), ty = sy * sy * (3 - 2 * sy);
  const h = (a, b) => hash(wrap(a, cells), wrap(b, cells), seed);
  return (h(ix, iy) * (1 - tx) + h(ix + 1, iy) * tx) * (1 - ty)
    + (h(ix, iy + 1) * (1 - tx) + h(ix + 1, iy + 1) * tx) * ty;
}

// Generate tileable height and material channels from one deterministic field.
export function buildSurfaceData({ kind = 'stone', seed = 1, size = 256, repeats = 4 } = {}) {
  if (!['stone', 'metal', 'wood', 'roof', 'wet-pavement'].includes(kind) || !Number.isInteger(seed) || !Number.isInteger(size) || size < 16 || size > 1024 || !Number.isInteger(repeats) || repeats < 1 || repeats > 32) throw new RangeError('Invalid surface parameters');
  const height = new Float32Array(size * size), wetness = new Uint8Array(size * size);
  const albedo = new Uint8Array(size * size * 4), roughness = new Uint8Array(size * size * 4), normal = new Uint8Array(size * size * 4);
  const palette = { stone: [119, 126, 126], metal: [91, 103, 109], wood: [105, 78, 54], roof: [140, 92, 75], 'wet-pavement': [80, 91, 96] }[kind];
  for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) {
    const u = x / size, v = y / size, i = y * size + x;
    const n = noise(u, v, 4, seed) * .52 + noise(u, v, 12, seed + 13) * .30 + noise(u, v, 32, seed + 37) * .18;
    const grain = kind === 'wood' ? Math.sin((v * 18 + noise(u, v, 4, seed) * .35) * 2 * Math.PI) * .09
      : kind === 'metal' ? Math.sin((v * 39 + noise(u, v, 4, seed) * .16) * 2 * Math.PI) * .025 : 0;
    const row = Math.floor(v * repeats), shift = repeats % 2 === 0 && row % 2 ? .5 : 0;
    const brickX = ((u * repeats / 2 + shift) % 1), brickY = (v * repeats) % 1;
    const joint = (kind === 'stone' || kind === 'wet-pavement') && (Math.min(brickX, 1 - brickX, brickY, 1 - brickY) < .035);
    const h = clamp(n * .75 + .1 + grain - (joint ? .28 : 0));
    height[i] = h;
    const wet = kind === 'wet-pavement' ? clamp((.61 - h) * 2.7 + noise(u, v, 4, seed + 91) * .25) : 0;
    wetness[i] = Math.round(wet * 255);
    const wear = kind === 'metal' ? clamp((noise(u, v, 12, seed + 113) - .55) * 3) : 0;
    const variation = .68 + .48 * n + grain - (joint ? .22 : 0) - wet * .20;
    const r = clamp((kind === 'metal' ? .34 : kind === 'wood' ? .72 : .83) + (n - .5) * .18 + wear * .30 - wet * .56);
    for (let c = 0; c < 3; c++) { albedo[i * 4 + c] = Math.round(clamp(palette[c] * variation + wear * [30, 12, 3][c], 0, 255)); roughness[i * 4 + c] = Math.round(r * 255); }
    albedo[i * 4 + 3] = roughness[i * 4 + 3] = 255;
  }
  for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) {
    const sample = (a, b) => height[wrap(b, size) * size + wrap(a, size)];
    const dx = (sample(x + 1, y) - sample(x - 1, y)) * 3, dy = (sample(x, y + 1) - sample(x, y - 1)) * 3;
    const len = Math.hypot(dx, dy, 1), i = (y * size + x) * 4;
    normal[i] = Math.round((.5 - dx / len * .5) * 255); normal[i + 1] = Math.round((.5 - dy / len * .5) * 255); normal[i + 2] = Math.round((.5 + .5 / len) * 255); normal[i + 3] = 255;
  }
  return { height, albedo, normal, roughness, wetness, size };
}

export function createSurfaceTextures(THREE, options = {}) {
  const data = buildSurfaceData(options);
  const texture = (pixels, format = THREE.RGBAFormat) => {
    const t = new THREE.DataTexture(pixels, data.size, data.size, format);
    t.wrapS = t.wrapT = THREE.RepeatWrapping; t.magFilter = THREE.LinearFilter; t.minFilter = THREE.LinearMipmapLinearFilter; t.generateMipmaps = true; t.unpackAlignment = 1; t.needsUpdate = true;
    return t;
  };
  const map = texture(data.albedo); map.colorSpace = THREE.SRGBColorSpace;
  const normalMap = texture(data.normal), roughnessMap = texture(data.roughness), wetnessMap = texture(data.wetness, THREE.RedFormat);
  return { map, normalMap, roughnessMap, wetnessMap, dispose() { for (const t of [map, normalMap, roughnessMap, wetnessMap]) t.dispose(); } };
}

const waterShader = {
  uniforms: { color: { value: null }, tDiffuse: { value: null }, textureMatrix: { value: null }, time: { value: 0 }, texel: { value: 1 / 512 } },
  vertexShader: `uniform mat4 textureMatrix; varying vec4 vReflect; varying vec3 vWorld; varying vec2 vLocal; attribute float shore; varying float vShore; void main(){ vShore=shore; vReflect=textureMatrix*vec4(position,1.); vWorld=(modelMatrix*vec4(position,1.)).xyz; vLocal=position.xy; gl_Position=projectionMatrix*modelViewMatrix*vec4(position,1.); }`,
  fragmentShader: `uniform vec3 color; uniform sampler2D tDiffuse; uniform float time; uniform float texel; varying vec4 vReflect; varying vec3 vWorld; varying vec2 vLocal; varying float vShore;
float hashWater(vec2 p){return fract(sin(dot(p,vec2(127.1,311.7)))*43758.5453);}
float waterNoise(vec2 p){vec2 i=floor(p),f=fract(p);f=f*f*(3.-2.*f);return mix(mix(hashWater(i),hashWater(i+vec2(1.,0.)),f.x),mix(hashWater(i+vec2(0.,1.)),hashWater(i+vec2(1.,1.)),f.x),f.y);}
vec3 sampleReflection(vec2 uv){ return texture2D(tDiffuse,clamp(uv,vec2(.002),vec2(.998))).rgb; }
void main(){
  vec2 wave=vec2(sin(vLocal.x*.42+time*.7)+.55*sin(vLocal.y*1.4-time*.53)+.25*sin((vLocal.x+vLocal.y)*3.1+time*.35),cos(vLocal.y*.37+time*.6)+.55*cos(vLocal.x*1.25+time*.43)+.25*cos((vLocal.x-vLocal.y)*2.8-time*.3));
  vec2 baseUV=vReflect.xy/vReflect.w;
  float edge=smoothstep(0.,.025,min(min(baseUV.x,1.-baseUV.x),min(baseUV.y,1.-baseUV.y)));
  float ripple=sin(vLocal.y*3.7+time*.65+sin(vLocal.x*.35))*.55+sin(vLocal.y*8.1-time*.38)*.22 + sin(vLocal.y*18.7+vLocal.x*3.1-time*1.6)*.13;
  float range=1.+.65*smoothstep(8.,60.,length(cameraPosition-vWorld));
  vec2 uv=baseUV + (wave*vec2(.003,.004)+vec2(ripple*.018,ripple*.009))*range*edge;
  float blur=texel*2.; vec3 reflected=sampleReflection(uv)*.28;
  reflected+=(sampleReflection(uv+vec2(blur,0.))+sampleReflection(uv-vec2(blur,0.))+sampleReflection(uv+vec2(0.,blur))+sampleReflection(uv-vec2(0.,blur)))*.12;
  reflected+=(sampleReflection(uv+vec2(blur*2.,0.))+sampleReflection(uv-vec2(blur*2.,0.))+sampleReflection(uv+vec2(0.,blur*2.))+sampleReflection(uv-vec2(0.,blur*2.)))*.06;
  vec3 n=normalize(vec3(-wave.x*.075,1.,-wave.y*.075)); vec3 eye=normalize(cameraPosition-vWorld);
  float f=.035+.965*pow(1.-clamp(dot(n,eye),0.,1.),5.);
  float distanceFade=1.-.28*smoothstep(20.,100.,length(cameraPosition-vWorld));
  float amount=clamp((.24+f*.48)*distanceFade,0.,.78);
  float micro=waterNoise(vec2(vLocal.x*8.0,vLocal.y*11.0-time*1.2))*2.0-1.0;
  float shimmer=pow(max(0.0, micro),18.0)*.035;
  vec3 deep=vec3(.018,.042,.043),shallow=color*(.86+.11*micro);vec3 body=mix(deep,shallow,smoothstep(.08,.95,vShore)) + vec3(.3,.4,.32)*shimmer;
  float foam=smoothstep(.91,.99,vShore)*smoothstep(.50,.76,waterNoise(vec2(vLocal.x*4.0,vLocal.y*5.0-time*.45)));body=mix(body,vec3(.72,.83,.78),foam*.45);
  gl_FragColor=vec4(mix(body,reflected,amount),1.);
#include <tonemapping_fragment>
#include <colorspace_fragment>
}`,
};

export function createWater(THREE, { width = 30, height = 20, quality = 'low' } = {}) {
  const sizes = { low: 256, medium: 512, high: 1024 };
  if (!(Number.isFinite(width) && Number.isFinite(height) && width > 0 && height > 0) || !Object.hasOwn(sizes, quality)) throw new RangeError('Invalid water parameters');
  const mesh = new Reflector(new THREE.PlaneGeometry(width, height), { textureWidth: sizes[quality], textureHeight: sizes[quality], multisample: 0, clipBias: .003, color: 0x314944, shader: waterShader });
  mesh.material.uniforms.texel.value = 1 / sizes[quality];
  mesh.rotation.x = -Math.PI / 2;
  const renderReflection = mesh.onBeforeRender.bind(mesh);
  let frame = -1;
  mesh.onBeforeRender = (...args) => {
    if (quality === 'low' && frame % 2 !== 0) return;
    const renderer = args[0], target = renderer.getRenderTarget(), face = renderer.getActiveCubeFace(), mip = renderer.getActiveMipmapLevel();
    const viewport = renderer.getViewport(new THREE.Vector4()), xr = renderer.xr.enabled, shadow = renderer.shadowMap.autoUpdate, visible = mesh.visible;
    try { renderReflection(...args); } finally { renderer.setRenderTarget(target, face, mip); renderer.setViewport(viewport); renderer.xr.enabled = xr; renderer.shadowMap.autoUpdate = shadow; mesh.visible = visible; }
  };
  return { mesh, update(_renderer, _scene, _camera, time) { if (!Number.isFinite(time)) throw new RangeError('Invalid water time'); mesh.material.uniforms.time.value = time; frame++; }, dispose() { mesh.geometry.dispose(); mesh.material.dispose(); mesh.getRenderTarget().dispose(); } };
}
