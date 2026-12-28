import test from 'node:test';
import assert from 'node:assert/strict';
import * as THREE from './third_party/three/build/three.module.js';
import { createVegetation } from './vegetation.mjs';

test('seed, mask and terrain produce reproducible instanced vegetation', () => {
  const opts = { seed: 77, quality: 'low', trees: [{ x: 2, z: 3 }, { x: -2, z: 3 }], reeds: [{ x: 4, z: 5 }], terrain: (x, z) => x * .1 + z * .2, mask: x => x > 0 };
  const a = createVegetation(THREE, opts), b = createVegetation(THREE, opts), c = createVegetation(THREE, { ...opts, seed: 78 });
  assert.equal(a.stats.trees, 1); assert.equal(a.stats.reedClumps, 1); assert.equal(a.stats.drawCalls, 4);
  assert.equal(a.group.children[0].position.y, .8);
  const leavesA = a.group.children[0].children[1], leavesB = b.group.children[0].children[1], leavesC = c.group.children[0].children[1];
  assert.deepEqual(leavesA.instanceMatrix.array, leavesB.instanceMatrix.array); assert.notDeepEqual(leavesA.instanceMatrix.array, leavesC.instanceMatrix.array);
  assert.ok(leavesA.isInstancedMesh); assert.ok(a.stats.leaves > 50); assert.ok(a.stats.blades > 1);
  assert.throws(() => a.update(NaN), RangeError); a.dispose(); b.dispose(); c.dispose();
});

test('wind uses shared time and fixes root at zero displacement', () => {
  const v = createVegetation(THREE, { trees: [{ x: 0, z: 0 }], reeds: [{ x: 1, z: 2 }] });
  const material = v.group.children[0].children[1].material;
  const shader = { uniforms: {}, vertexShader: '#include <common>\n#include <project_vertex>' };
  material.onBeforeCompile(shader);
  const shadowShader = { uniforms: {}, vertexShader: '#include <common>\n#include <project_vertex>' };
  const leafMesh = v.group.children[0].children[1];
  leafMesh.customDepthMaterial.onBeforeCompile(shadowShader);
  assert.equal(shadowShader.vertexShader, shader.vertexShader);
  assert.equal(shadowShader.uniforms.atlasWindTime, shader.uniforms.atlasWindTime);
  const distanceShader = { uniforms: {}, vertexShader: '#include <common>\n#include <project_vertex>' };
  leafMesh.customDistanceMaterial.onBeforeCompile(distanceShader);
  assert.equal(distanceShader.vertexShader, shader.vertexShader); assert.equal(distanceShader.uniforms.atlasWindTime, shader.uniforms.atlasWindTime);
  assert.equal(leafMesh.frustumCulled, false);
  assert.match(shader.vertexShader, /atlasHeight = max\(0\.0, mvPosition\.y - atlasRootY\)/);
  assert.match(shader.vertexShader, /atlasHeight \* atlasHeight/);
  v.update(4.25); assert.equal(shader.uniforms.atlasWindTime.value, 4.25);
  v.update(4.25); assert.equal(shader.uniforms.atlasWindTime.value, 4.25);
  const reeds = v.group.children[1]; assert.equal(reeds.geometry.getAttribute('atlasRoot').count, reeds.count);
  v.dispose();
});

test('budgets and invalid input fail before constructing plants', () => {
  assert.throws(() => createVegetation(THREE, { quality: 'low', trees: Array(13).fill({ x: 0, z: 0 }) }), RangeError);
  assert.throws(() => createVegetation(THREE, { reeds: [{ x: NaN, z: 0 }] }), RangeError);
  assert.throws(() => createVegetation(THREE, { quality: 'extreme' }), RangeError);
  assert.throws(() => createVegetation(THREE, { trees: [{ x: 0, z: 0, species: 'unknown' }] }), RangeError);
  assert.throws(() => createVegetation(THREE, { trees: [{ x: 0, z: 0, age: 'unknown' }] }), RangeError);
});

test('young and mature trees have different heights at the same scale', () => {
  const v = createVegetation(THREE, { trees: [{ x: 0, z: 0, age: 'young' }, { x: 4, z: 0, age: 'mature' }] });
  assert.ok(v.group.children[0].scale.y < v.group.children[1].scale.y);
  v.dispose();
});
