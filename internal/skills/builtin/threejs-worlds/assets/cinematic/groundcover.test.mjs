import test from 'node:test';
import assert from 'node:assert/strict';
import * as THREE from './third_party/three/build/three.module.js';
import { createTerrain } from './terrain.mjs';
import { createGroundCover } from './groundcover.mjs';

test('cover is seeded, bounded, on terrain and clear of the building and river', () => {
  const terrain = createTerrain(THREE, { resolution: 65, erosionIterations: 4 });
  const options = { terrain, seed: 12, quality: 'low', riverWidth: 4, building: { minX: 4, maxX: 10, minZ: -4, maxZ: 4 }, exclusions: [{minX: 7, maxX: 9, minZ: 4, maxZ: 9}] };
  const a = createGroundCover(THREE, options), b = createGroundCover(THREE, options);
  assert.deepEqual(a.stats, b.stats);
  assert.ok(a.stats.grass > 400 && a.stats.rocks > 20 && a.stats.flowers > 20);
  assert.equal(a.group.children.length, 5);
  assert.ok(a.stats.ferns > 0);
  for (const p of a.stats.fernPositions) {
    assert.equal(p.height, terrain.sample(p.x, p.z).height);
    assert.ok(p.x < 6.6 || p.x > 9.4 || p.z < 3.6 || p.z > 9.4);
  }
  for (const [kind, points] of Object.entries(a.stats.placements)) for (const p of points) {
    assert.equal(p.height, terrain.sample(p.x, p.z).height);
    assert.ok(p.height > 0);
    assert.ok(p.x < 3.7 || p.x > 10.3 || p.z < -4.3 || p.z > 4.3);
    assert.ok(p.x < 6.7 || p.x > 9.3 || p.z < 3.7 || p.z > 9.3);
    assert.ok(Math.abs(p.x - terrain.riverAt(p.z)) >= 4 * (kind === 'rocks' ? 0.53 : 0.62));
  }
  for (const object of a.group.children) assert.ok(object.isInstancedMesh);
  a.dispose(); a.dispose(); b.dispose(); terrain.dispose();
});

test('invalid limits are rejected', () => {
  assert.throws(() => createGroundCover(THREE), RangeError);
  const terrain = createTerrain(THREE, { resolution: 9, erosionIterations: 0 });
  assert.throws(() => createGroundCover(THREE, { terrain, quality: 'extreme' }), RangeError);
  terrain.dispose();
});
