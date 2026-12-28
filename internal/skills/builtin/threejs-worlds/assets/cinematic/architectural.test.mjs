import test from 'node:test';
import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';

const threeURL = new URL('./third_party/three/build/three.module.js', import.meta.url).href;
registerHooks({ resolve(specifier, context, nextResolve) {
  return specifier === 'three' ? { url: threeURL, shortCircuit: true } : nextResolve(specifier, context);
} });
const THREE = await import(threeURL);
const { createStationArchitecture } = await import('./architectural.mjs');

test('station has measured real openings, finite normals and bounded draw calls', () => {
  const station = createStationArchitecture({ seed: 12 });
  assert.ok(Math.abs(station.dimensions.width - 11.8) < 1e-9);
  assert.equal(station.dimensions.openingWidth, 3);
  station.group.updateMatrixWorld(true);
  const hits = (x, y) => new THREE.Raycaster(new THREE.Vector3(x, y, 10), new THREE.Vector3(0, 0, -1)).intersectObject(station.group, true);
  assert.equal(hits(0, 1).length, 0, 'central arch must be open');
  assert.ok(hits(1.85, 1).length > 0, 'pier must be solid');
  assert.ok(hits(0, 3.9).length > 0, 'arch crown must contain a keystone');
  let meshes = 0, instances = 0;
  station.group.traverse(object => {
    if (!object.isMesh) return;
    meshes++;
    if (object.isInstancedMesh) instances += object.count;
    for (const name of ['position', 'normal']) {
      const values = object.geometry.getAttribute(name).array;
      assert.ok(values.every(Number.isFinite), `${object.name} ${name} must be finite`);
    }
  });
  assert.ok(meshes < 100);
  assert.ok(instances > 30);
  station.dispose();
});

test('seeded variation is repeatable and caller materials remain owned by caller', () => {
  const custom = new THREE.MeshStandardMaterial(); let disposed = 0;
  custom.addEventListener('dispose', () => disposed++);
  const a = createStationArchitecture({ seed: 42, materials: { stone: custom } });
  const b = createStationArchitecture({ seed: 42 });
  const colors = scene => Array.from(scene.group.getObjectByName('masonry pier courses').instanceColor.array);
  assert.deepEqual(colors(a), colors(b));
  a.dispose(); a.dispose(); b.dispose();
  assert.equal(disposed, 0);
  assert.throws(() => createStationArchitecture({ arches: 0 }), RangeError);
  assert.throws(() => createStationArchitecture({ span: NaN }), RangeError);
  custom.dispose();
});
