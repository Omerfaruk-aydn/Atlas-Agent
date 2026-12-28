import test from 'node:test';
import assert from 'node:assert/strict';
import * as THREE from './third_party/three/build/three.module.js';
import { createTerrain } from './terrain.mjs';

test('erosion transports sediment, conserves solid mass and changes the surface', () => {
  const opts = { seed: 42, resolution: 65, width: 80, depth: 80 };
  const a = createTerrain(THREE, { ...opts, erosionIterations: 30 });
  const b = createTerrain(THREE, { ...opts, erosionIterations: 30 });
  const plain = createTerrain(THREE, { ...opts, erosionIterations: 0 });
  const positions = terrain => terrain.mesh.geometry.getAttribute('position').array;
  assert.deepEqual(positions(a), positions(b));
  assert.ok(a.stats.transportedSediment > 0);
  assert.ok(Math.abs(a.stats.solidMassBefore - a.stats.solidMassAfter) < 1e-7);
  let change = 0; for (let i = 1; i < positions(a).length; i += 3) change += Math.abs(positions(a)[i] - positions(plain)[i]);
  assert.ok(change > 0.01, `erosion must alter terrain: ${change}`);
  a.dispose(); b.dispose(); plain.dispose();
});

test('sample matches rendered triangles, normals are continuous, river is below water', () => {
  const terrain = createTerrain(THREE, { seed: 73, resolution: 65, erosionIterations: 8 });
  terrain.mesh.updateMatrixWorld(true);
  for (const [x, z] of [[6, 0], [11.13, -17.7], [-12, 5], [0, 0]]) {
    const point = terrain.sample(x, z);
    const hits = new THREE.Raycaster(new THREE.Vector3(x, 100, z), new THREE.Vector3(0, -1, 0)).intersectObject(terrain.mesh);
    assert.ok(hits.length, 'rendered terrain must be hit');
    assert.ok(Math.abs(point.height - hits[0].point.y) < 1e-5);
    assert.ok(Math.abs(Math.hypot(...point.normal) - 1) < 1e-6);
    assert.ok(point.normal[1] > 0 && point.moisture >= 0 && point.moisture <= 1);
  }
  const nearA = terrain.sample(10 - 1e-5, 0.37), nearB = terrain.sample(10 + 1e-5, 0.37);
  assert.ok(Math.abs(nearA.height - nearB.height) < 1e-3);
  assert.ok(Math.hypot(...nearA.normal.map((v, i) => v - nearB.normal[i])) < 1e-3);
  assert.ok(terrain.sample(terrain.riverAt(0), 0).height < 0);
  assert.ok(terrain.sample(6, 0).height > 0, 'mill bank must be above water');
  assert.throws(() => terrain.sample(100, 0), RangeError);
  terrain.dispose(); terrain.dispose();
});

test('bounds, finite fields, colours and vertex budget are enforced', () => {
  assert.throws(() => createTerrain(THREE, { resolution: 999 }), RangeError);
  assert.throws(() => createTerrain(THREE, { erosionIterations: -1 }), RangeError);
  const terrain = createTerrain(THREE, { resolution: 33, erosionIterations: 120 });
  for (const name of ['position', 'normal', 'color']) assert.ok(terrain.mesh.geometry.getAttribute(name).array.every(Number.isFinite));
  assert.ok(terrain.mesh.geometry.getAttribute('uv'));
  assert.equal(terrain.mesh.material.map.colorSpace, THREE.SRGBColorSpace);
  assert.equal(terrain.mesh.material.normalMap.colorSpace, THREE.NoColorSpace);
  assert.equal(terrain.mesh.material.map.wrapS, THREE.RepeatWrapping);
  assert.equal(terrain.stats.vertices, 33 * 33);
  assert.equal(terrain.stats.triangles, 32 * 32 * 2);
  terrain.dispose();
});
