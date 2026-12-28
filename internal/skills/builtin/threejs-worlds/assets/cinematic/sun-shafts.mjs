import * as THREE from './third_party/three/build/three.module.js';

// Screen-space radial scattering; this is not volumetric ray marching.
export function createSunShaftState(options, quality = 'medium') {
  const samples = { low: 12, medium: 24, high: 40 }[quality];
  if (!samples) throw new RangeError('Invalid sun shaft quality');
  const uniforms = { shaftDepth: { value: null }, shaftSun: { value: new THREE.Vector2(.5,.5) }, shaftColor: { value: new THREE.Color(0xffd7a0) }, shaftIntensity: { value: 0 }, shaftDensity: { value: .85 } };
  let config = null;
  function set(value) {
    if (value == null || value === false) { config = null; uniforms.shaftIntensity.value = 0; return; }
    const { position, intensity = .2, density = .85, color = 0xffd7a0 } = value;
    if (!position?.isVector3 || ![position.x,position.y,position.z,intensity,density].every(Number.isFinite) || intensity < 0 || intensity > 2 || density <= 0 || density > 2) throw new RangeError('Invalid sun shaft settings');
    config = { position: position.clone(), intensity, density }; uniforms.shaftColor.value.set(color); uniforms.shaftDensity.value = density;
  }
  function update(camera) {
    if (!config) { uniforms.shaftIntensity.value = 0; return; }
    camera.updateMatrixWorld();
    const view = config.position.clone().applyMatrix4(camera.matrixWorldInverse);
    if (view.z >= -camera.near) { uniforms.shaftIntensity.value = 0; return; }
    const ndc = config.position.clone().project(camera), x = ndc.x * .5 + .5, y = ndc.y * .5 + .5;
    if (![x,y,ndc.z].every(Number.isFinite)) { uniforms.shaftIntensity.value = 0; return; }
    const edge = Math.min(x, 1-x, y, 1-y), fade = THREE.MathUtils.smoothstep(edge, -.12, .08);
    uniforms.shaftSun.value.set(x,y); uniforms.shaftIntensity.value = config.intensity * fade;
  }
  set(options);
  return { uniforms, samples, set, update, get enabled() { return config !== null; } };
}

export function sunShaftGLSL(samples) {
  if (![12,24,40].includes(samples)) throw new RangeError('Invalid sun shaft sample count');
  return `
uniform sampler2D shaftDepth; uniform vec2 shaftSun; uniform vec3 shaftColor; uniform float shaftIntensity; uniform float shaftDensity;
vec3 atlasShafts(vec2 uv) {
  if (shaftIntensity <= 0.00001) return vec3(0.);
  float sunVisible = step(.99999, texture2D(shaftDepth, clamp(shaftSun, vec2(0.), vec2(1.))).x);
  sunVisible += step(.99999, texture2D(shaftDepth, clamp(shaftSun+vec2(.003,0.),vec2(0.),vec2(1.))).x);
  sunVisible += step(.99999, texture2D(shaftDepth, clamp(shaftSun-vec2(.003,0.),vec2(0.),vec2(1.))).x);
  sunVisible += step(.99999, texture2D(shaftDepth, clamp(shaftSun+vec2(0.,.003),vec2(0.),vec2(1.))).x);
  sunVisible += step(.99999, texture2D(shaftDepth, clamp(shaftSun-vec2(0.,.003),vec2(0.),vec2(1.))).x);
  sunVisible *= .2;
  vec2 stepUV = (shaftSun - uv) * shaftDensity / float(${samples});
  vec2 p = uv; float sum = 0.; float decay = 1.;
  for (int i=0; i<${samples}; i++) {
    p += stepUV;
    float inside = step(0.,p.x)*step(p.x,1.)*step(0.,p.y)*step(p.y,1.);
    float sky = step(.99999,texture2D(shaftDepth,clamp(p,vec2(0.),vec2(1.))).x);
    sum += sky * inside * decay; decay *= .96;
  }
  float receiverSky = step(.99999,texture2D(shaftDepth,uv).x);
  return shaftColor * (sum / float(${samples})) * shaftIntensity * sunVisible * receiverSky;
}`;
}

