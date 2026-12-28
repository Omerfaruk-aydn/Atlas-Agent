import test from 'node:test';
import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';

const localThree = new URL('./third_party/three/build/three.module.js', import.meta.url).href;
registerHooks({ resolve(specifier, context, next) { return specifier === 'three' ? { url: localThree, shortCircuit: true } : next(specifier, context); } });
const THREE = await import(localThree);
const { buildSurfaceData, createSurfaceTextures, createWater } = await import('./surfaces.mjs');

test('seeded tileable material fields share height and include varied wetness', () => {
  const opts = { kind: 'wet-pavement', seed: 42, size: 64, repeats: 4 };
  const a = buildSurfaceData(opts), b = buildSurfaceData(opts), c = buildSurfaceData({ ...opts, seed: 43 });
  assert.deepEqual(a.height, b.height); assert.deepEqual(a.normal, b.normal); assert.notDeepEqual(a.height, c.height);
  assert.ok(new Set(a.wetness).size > 20); assert.ok(new Set(a.roughness).size > 20);
  for (let i = 0; i < a.height.length; i++) {
    const nx = a.normal[i * 4] / 127.5 - 1, ny = a.normal[i * 4 + 1] / 127.5 - 1, nz = a.normal[i * 4 + 2] / 127.5 - 1;
    assert.ok(Math.abs(Math.hypot(nx, ny, nz) - 1) < .02);
  }
  assert.throws(() => buildSurfaceData({ kind: 'unknown' }), RangeError);
});

test('textures use color and data spaces and expose resources', () => {
  for (const kind of ['stone', 'metal', 'wood', 'wet-pavement']) {
    const s = createSurfaceTextures(THREE, { kind, size: 32 });
    assert.equal(s.map.colorSpace, THREE.SRGBColorSpace); assert.equal(s.normalMap.colorSpace, THREE.NoColorSpace);
    assert.equal(s.map.wrapS, THREE.RepeatWrapping); assert.ok(s.wetnessMap); s.dispose();
  }
});

test('water bounds reflection size, advances time, and restores state on failure', () => {
  const water = createWater(THREE, { width: 20, height: 12, quality: 'low' });
  assert.equal(water.mesh.getRenderTarget().width, 256);
  water.update(null, null, null, 1.5); assert.equal(water.mesh.material.uniforms.time.value, 1.5);
  const camera = new THREE.PerspectiveCamera(); camera.position.set(0, 4, 5); camera.lookAt(0, 0, 0); camera.updateMatrixWorld();
  const scene = new THREE.Scene(); scene.add(water.mesh); scene.updateMatrixWorld(true);
  let target = null; const viewport = new THREE.Vector4(0, 0, 200, 100);
  const renderer = { xr: { enabled: true }, shadowMap: { autoUpdate: true }, autoClear: true,
    getRenderTarget: () => target, getActiveCubeFace: () => 0, getActiveMipmapLevel: () => 0,
    getViewport: v => v.copy(viewport), setViewport: v => viewport.copy(v), setRenderTarget: v => { target = v; },
    state: { buffers: { depth: { setMask() {} } } }, render() { throw new Error('render failed'); },
  };
  assert.throws(() => water.mesh.onBeforeRender(renderer, scene, camera), /render failed/);
  assert.equal(target, null); assert.equal(renderer.xr.enabled, true); assert.equal(renderer.shadowMap.autoUpdate, true); assert.equal(water.mesh.visible, true);
  water.dispose(); assert.throws(() => createWater(THREE, { quality: 'ultra' }), RangeError);
});
