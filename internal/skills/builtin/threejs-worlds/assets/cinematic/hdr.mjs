import * as THREE from './third_party/three/build/three.module.js';
import { createSunShaftState, sunShaftGLSL } from './sun-shafts.mjs';

// The scene and intermediate targets remain linear half-float; only the final
// composite applies the renderer's tone mapping and output color transform.
export function createHDRPipeline(renderer, { quality = 'medium', threshold = 1.1, knee = .45, strength = .3, exposure = 1, sunShafts = null } = {}) {
  const levels = { low: 2, medium: 3, high: 4 }[quality];
  if (!levels || ![threshold, knee, strength, exposure].every(Number.isFinite) || threshold < 0 || knee <= 0 || strength < 0 || exposure <= 0) throw new RangeError('Invalid HDR pipeline options');
  let disposed = false, enabled = true, width = 1, height = 1;
  const target = () => new THREE.WebGLRenderTarget(1, 1, { type: THREE.HalfFloatType, format: THREE.RGBAFormat, depthBuffer: false, minFilter: THREE.LinearFilter, magFilter: THREE.LinearFilter });
  const sceneTarget = target(); sceneTarget.depthBuffer = true; sceneTarget.samples = quality === 'low' ? 2 : 4;
  const shafts = createSunShaftState(sunShafts, quality);
  function ensureDepth() { if (!sceneTarget.depthTexture) { sceneTarget.depthTexture = new THREE.DepthTexture(1,1,THREE.UnsignedIntType); sceneTarget.dispose(); } }
  if (shafts.enabled) ensureDepth();
  const a = Array.from({ length: levels }, target), b = Array.from({ length: levels }, target);
  const quadScene = new THREE.Scene(), quadCamera = new THREE.OrthographicCamera(-1,1,1,-1,0,1);
  const quad = new THREE.Mesh(new THREE.PlaneGeometry(2,2)); quad.frustumCulled = false; quadScene.add(quad);
  const vertexShader = 'varying vec2 vUv; void main(){vUv=uv;gl_Position=vec4(position.xy,0.,1.);}';
  const material = (uniforms, fragmentShader, toneMapped = false) => new THREE.ShaderMaterial({ uniforms, vertexShader, fragmentShader, depthTest: false, depthWrite: false, toneMapped });
  const extract = material({ source:{value:null}, threshold:{value:threshold}, knee:{value:knee} }, `varying vec2 vUv; uniform sampler2D source; uniform float threshold; uniform float knee;
void main(){vec3 c=texture2D(source,vUv).rgb;float l=max(max(c.r,c.g),c.b);float soft=clamp((l-threshold+knee)/(2.*knee),0.,1.);soft=soft*soft*knee;float contribution=max(l-threshold,soft)/max(l,.00001);gl_FragColor=vec4(c*contribution,1.);}`);
  const blur = material({ source:{value:null}, direction:{value:new THREE.Vector2()} }, `varying vec2 vUv; uniform sampler2D source; uniform vec2 direction;
void main(){vec3 c=texture2D(source,vUv).rgb*.227027; c+=(texture2D(source,vUv+direction*1.384615).rgb+texture2D(source,vUv-direction*1.384615).rgb)*.316216; c+=(texture2D(source,vUv+direction*3.230769).rgb+texture2D(source,vUv-direction*3.230769).rgb)*.070270;gl_FragColor=vec4(c,1.);}`);
  const composite = material({ source:{value:null}, bloom0:{value:null}, bloom1:{value:null}, bloom2:{value:null}, bloom3:{value:null}, strength:{value:strength}, exposure:{value:exposure}, ...shafts.uniforms }, `varying vec2 vUv;uniform sampler2D source;uniform sampler2D bloom0;uniform sampler2D bloom1;uniform sampler2D bloom2;uniform sampler2D bloom3;uniform float strength;uniform float exposure;
${sunShaftGLSL(shafts.samples)}
void main(){vec3 base=texture2D(source,vUv).rgb;vec3 glow=texture2D(bloom0,vUv).rgb*.42+texture2D(bloom1,vUv).rgb*.30+texture2D(bloom2,vUv).rgb*.18+texture2D(bloom3,vUv).rgb*.10;gl_FragColor=vec4((base+glow*strength+atlasShafts(vUv))*exposure,1.);
#include <tonemapping_fragment>
#include <colorspace_fragment>
}`, true);
  function check() { if (disposed) throw new Error('HDR pipeline disposed'); }
  function resize(w, h) {
    check(); if (![w,h].every(n => Number.isInteger(n) && n > 0 && n <= 16384)) throw new RangeError('Invalid HDR size'); width = w; height = h; sceneTarget.setSize(w,h);
    for (let i=0;i<levels;i++) { const scale = 2 ** (i+1); a[i].setSize(Math.max(1,Math.floor(w/scale)),Math.max(1,Math.floor(h/scale))); b[i].setSize(a[i].width,a[i].height); }
  }
  function render(scene, camera) {
    check();
    const previous = { target:renderer.getRenderTarget(), face:renderer.getActiveCubeFace(), mip:renderer.getActiveMipmapLevel(), viewport:renderer.getViewport(new THREE.Vector4()), scissor:renderer.getScissor(new THREE.Vector4()), scissorTest:renderer.getScissorTest(), tone:renderer.toneMapping, auto:renderer.autoClear, xr:renderer.xr.enabled };
    const draw = (dest, mat) => { quad.material=mat; renderer.setRenderTarget(dest); renderer.setViewport(0,0,dest?.width ?? width,dest?.height ?? height); renderer.render(quadScene,quadCamera); };
    try {
      renderer.xr.enabled=false; renderer.autoClear=true; renderer.setScissorTest(false); renderer.toneMapping=THREE.NoToneMapping;
      renderer.setRenderTarget(sceneTarget); renderer.setViewport(0,0,width,height); renderer.render(scene,camera);
      if (shafts.enabled) { shafts.update(camera); shafts.uniforms.shaftDepth.value = sceneTarget.depthTexture; }
      for (let i=0;i<levels;i++) {
        extract.uniforms.source.value = i ? a[i-1].texture : sceneTarget.texture;
        if (i === 0) draw(a[i],extract); else { blur.uniforms.source.value=a[i-1].texture; blur.uniforms.direction.value.set(1/a[i-1].width,0); draw(a[i],blur); }
        blur.uniforms.source.value=a[i].texture; blur.uniforms.direction.value.set(1/a[i].width,0); draw(b[i],blur);
        blur.uniforms.source.value=b[i].texture; blur.uniforms.direction.value.set(0,1/a[i].height); draw(a[i],blur);
      }
      renderer.toneMapping=previous.tone;
      composite.uniforms.source.value=sceneTarget.texture;
      composite.uniforms.strength.value=enabled ? strength : 0;
      for (let i=0;i<4;i++) composite.uniforms[`bloom${i}`].value=a[Math.min(i,levels-1)].texture;
      quad.material=composite; renderer.setRenderTarget(previous.target,previous.face,previous.mip); renderer.setViewport(previous.viewport); renderer.render(quadScene,quadCamera);
    } finally {
      renderer.setRenderTarget(previous.target,previous.face,previous.mip); renderer.setViewport(previous.viewport); renderer.setScissor(previous.scissor); renderer.setScissorTest(previous.scissorTest); renderer.toneMapping=previous.tone; renderer.autoClear=previous.auto; renderer.xr.enabled=previous.xr;
    }
  }
  function dispose() { if (disposed) return; disposed=true; sceneTarget.dispose(); for(const t of [...a,...b]) t.dispose(); for(const m of [extract,blur,composite]) m.dispose(); quad.geometry.dispose(); }
  function linearPeak() {
    check(); const pixels = new Uint16Array(width * height * 4);
    renderer.readRenderTargetPixels(sceneTarget,0,0,width,height,pixels);
    let peak = 0; for (let i=0;i<pixels.length;i+=4) for(let c=0;c<3;c++) peak=Math.max(peak,THREE.DataUtils.fromHalfFloat(pixels[i+c]));
    return peak;
  }
  return { render, resize, linearPeak, setEnabled(value) { check(); enabled=!!value; }, setSunShafts(value) { check(); shafts.set(value); if (shafts.enabled) ensureDepth(); }, dispose };
}
