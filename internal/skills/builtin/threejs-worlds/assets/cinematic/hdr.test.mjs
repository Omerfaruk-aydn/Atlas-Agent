import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as THREE from './third_party/three/build/three.module.js';
import { createHDRPipeline } from './hdr.mjs';

function renderer() {
  const r = { current: { name:'original' }, toneMapping: THREE.AgXToneMapping, autoClear:false, xr:{enabled:true}, scissorTest:true, fail:false,
    viewport:new THREE.Vector4(3,4,200,100), scissor:new THREE.Vector4(5,6,100,50), calls:0 };
  Object.assign(r, {
    getRenderTarget:()=>r.current, getActiveCubeFace:()=>2, getActiveMipmapLevel:()=>1,
    getViewport:v=>v.copy(r.viewport), getScissor:v=>v.copy(r.scissor), getScissorTest:()=>r.scissorTest,
    setRenderTarget:t=>{r.current=t;}, setViewport:(...v)=>{r.viewport = v[0]?.isVector4 ? v[0].clone() : new THREE.Vector4(...v);},
    setScissor:v=>{r.scissor=v.clone();}, setScissorTest:v=>{r.scissorTest=v;},
    render:()=>{r.calls++; if(r.fail) throw new Error('render failure');},
  });
  return r;
}
test('HDR uses floating linear MSAA targets and restores renderer state on failure', () => {
  const r=renderer(), previous=r.current, p=createHDRPipeline(r,{quality:'medium'});
  p.resize(640,360); let target;
  r.render=()=>{target=r.current;throw new Error('render failure');};
  assert.throws(()=>p.render({},{}),/render failure/);
  assert.equal(target.texture.type,THREE.HalfFloatType); assert.equal(target.samples,4);
  assert.equal(target.width,640); assert.equal(target.height,360); assert.equal(r.current,previous);
  assert.deepEqual(r.viewport.toArray(),[3,4,200,100]); assert.deepEqual(r.scissor.toArray(),[5,6,100,50]);
  assert.equal(r.scissorTest,true); assert.equal(r.xr.enabled,true); assert.equal(r.autoClear,false); assert.equal(r.toneMapping,THREE.AgXToneMapping);
  p.dispose(); p.dispose(); assert.throws(()=>p.resize(1,1),/disposed/);
});
test('HDR rejects invalid parameters and keeps the HDR chain when bloom is disabled', () => {
  const r=renderer(); assert.throws(()=>createHDRPipeline(r,{quality:'unknown'}),RangeError);
  assert.throws(()=>createHDRPipeline(r,{knee:0}),RangeError);
  const p=createHDRPipeline(r,{quality:'low'}); assert.throws(()=>p.resize(0,5),RangeError);
  const strengths=[];
  r.render=scene => { r.calls++; const uniform=scene?.children?.[0]?.material?.uniforms?.strength; if (uniform) strengths.push(uniform.value); };
  p.setEnabled(false); p.resize(16,16); p.render({},{}); assert.ok(r.calls>1);
  p.setEnabled(true); p.render({},{}); assert.deepEqual(strengths,[0,.3]); p.dispose();
});
test('sun shafts are optional and composite before tone mapping', () => {
  const r=renderer(), p=createHDRPipeline(r,{quality:'low'}); p.resize(32,32);
  let composite;
  r.render=scene => { const m=scene?.children?.[0]?.material; if (m?.uniforms?.shaftIntensity) composite=m; };
  p.render({},{}); assert.equal(composite.uniforms.shaftIntensity.value,0);
  const camera=new THREE.PerspectiveCamera(60,1,.1,100); camera.updateProjectionMatrix();
  p.setSunShafts({position:new THREE.Vector3(0,0,-10),intensity:.25}); p.render({},camera);
  assert.equal(composite.uniforms.shaftIntensity.value,.25); assert.ok(composite.uniforms.shaftDepth.value.isDepthTexture);
  assert.ok(composite.fragmentShader.indexOf('atlasShafts(vUv)') < composite.fragmentShader.indexOf('#include <tonemapping_fragment>'));
  p.setSunShafts(null); p.render({},camera); assert.equal(composite.uniforms.shaftIntensity.value,0); p.dispose();
});
