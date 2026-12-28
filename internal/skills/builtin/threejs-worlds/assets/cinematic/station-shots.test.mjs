import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as THREE from './third_party/three/build/three.module.js';
import { cameraPose } from './camera.mjs';
import { stationShots } from './station-shots.mjs';

test('station roof and landing stay inside a 3% margin throughout motion', () => {
  const camera = new THREE.PerspectiveCamera(42, 16 / 9, .05, 500);
  // Bounding corners include the station roof, quay and landing (metres).
  for (let frame = 0; frame <= 192; frame++) {
    const pose = cameraPose('motion', frame / 24, 8, stationShots);
    camera.position.fromArray(pose.position); camera.lookAt(...pose.target);
    camera.fov = pose.fov; camera.updateProjectionMatrix(); camera.updateMatrixWorld(true);
    for (const x of [-6.3, 6.3]) for (const y of [0, 9.03]) for (const z of [-1.72, 3.7]) {
      const p = new THREE.Vector3(x, y, z).project(camera);
      assert.ok(Math.abs(p.x) <= .94 && Math.abs(p.y) <= .94 && p.z >= -1 && p.z <= 1,
        `frame ${frame}, corner ${x},${y},${z}: ${p.toArray()}`);
    }
  }
});
