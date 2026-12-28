import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as THREE from './third_party/three/build/three.module.js';
import { createSunShaftState, sunShaftGLSL } from './sun-shafts.mjs';

test('sun projection fades behind the camera and beyond the screen', () => {
  const camera = new THREE.PerspectiveCamera(60,1,.1,100);
  camera.updateProjectionMatrix(); camera.updateMatrixWorld();
  const shafts = createSunShaftState({ position: new THREE.Vector3(0,0,-10), intensity:.3 }, 'low');
  shafts.update(camera); assert.equal(shafts.uniforms.shaftIntensity.value,.3);
  shafts.set({ position: new THREE.Vector3(0,0,-1000), intensity:.3 }); shafts.update(camera); assert.equal(shafts.uniforms.shaftIntensity.value,.3);
  shafts.set({ position: new THREE.Vector3(0,0,10) }); shafts.update(camera); assert.equal(shafts.uniforms.shaftIntensity.value,0);
  shafts.set({ position: new THREE.Vector3(100,0,-10) }); shafts.update(camera); assert.equal(shafts.uniforms.shaftIntensity.value,0);
  shafts.set(null); assert.equal(shafts.enabled,false); assert.equal(shafts.uniforms.shaftIntensity.value,0);
  assert.throws(() => shafts.set({ position: new THREE.Vector3(NaN,0,0) }),RangeError);
});

test('bounded shader samples use scene depth and an occluded sun mask', () => {
  for (const n of [12,24,40]) {
    const shader = sunShaftGLSL(n);
    assert.match(shader, new RegExp(`i<${n}`)); assert.match(shader,/shaftDepth/); assert.match(shader,/sunVisible/); assert.match(shader,/receiverSky/);
  }
  assert.throws(() => sunShaftGLSL(200),RangeError);
});
