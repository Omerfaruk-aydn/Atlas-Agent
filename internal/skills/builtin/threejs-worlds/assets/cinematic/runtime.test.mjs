import test from 'node:test';
import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';

// Stub the rendering API so lifecycle and asynchronous ownership can be
// checked without a GPU; real rendering still requires browser validation.
const stub = `
export const SRGBColorSpace=1, AgXToneMapping=2, PCFShadowMap=3, EquirectangularReflectionMapping=4;
class Node { constructor(){this.children=[];this.position={set(){},fromArray(){}}} add(...nodes){this.children.push(...nodes)} traverse(fn){fn(this);for(const n of this.children)n.traverse(fn)} }
export class Scene extends Node {}
export class Color { constructor(v){this.value=v} }
export class PerspectiveCamera extends Node { updateProjectionMatrix(){} lookAt(){} }
export class HemisphereLight extends Node {}
export class DirectionalLight extends Node { constructor(){super();this.target=new Node();this.shadow={mapSize:{set(){}},camera:{updateProjectionMatrix(){}}}} }
export class WebGLRenderer { constructor(){this.disposed=0;this.shadowMap={}} setPixelRatio(v){this.ratio=v} setSize(w,h){this.size=[w,h]} render(){} setAnimationLoop(){} dispose(){this.disposed++} }
export class MeshPhysicalMaterial { dispose(){this.disposed=(this.disposed||0)+1} }
export class HDRLoader { loadAsync(url){return globalThis.__cinematicLoads[url]} }
export class GLTFLoader { loadAsync(url){return globalThis.__cinematicLoads[url]} }
`;
const stubURL = `data:text/javascript,${encodeURIComponent(stub)}`;
registerHooks({ resolve(specifier, context, nextResolve) {
  if (specifier === 'three' || specifier.startsWith('three/addons/')) return { url: stubURL, shortCircuit: true };
  return nextResolve(specifier, context);
} });
const { createCinematicScene, QUALITY } = await import('./runtime.mjs');

function deferred() {
  let resolve;
  const promise = new Promise(r => { resolve = r; });
  return { promise, resolve };
}
function resource() { return { disposed: 0, isTexture: true, dispose() { this.disposed++; } }; }
function tree(texture) { return { traverse(fn) { fn({ geometry: texture, material: null }); } }; }
const options = { canvas: {}, width: 1280, height: 720 };

test('validates configuration and limits drawing buffer', async () => {
  await assert.rejects(createCinematicScene({ ...options, quality: 'toString' }), TypeError);
  await assert.rejects(createCinematicScene({ ...options, fps: 0 }), RangeError);
  await assert.rejects(createCinematicScene({ ...options, fps: 241 }), RangeError);
  await assert.rejects(createCinematicScene({ ...options, width: 0.5 }), RangeError);
  await assert.rejects(createCinematicScene({ ...options, width: 1e100 }), RangeError);
  const world = await createCinematicScene({ ...options, quality: 'preview', width: 8000, height: 4000 });
  const { ratio, size } = world.renderer;
  assert.ok(size[0] * size[1] * ratio ** 2 <= QUALITY.preview.maxPixels + 1);
  assert.throws(() => world.setShot('unknown'), RangeError);
  world.dispose();
  world.dispose();
  assert.equal(world.renderer.disposed, 1);
  assert.throws(() => world.renderAt(0), /disposed/);
});

test('late loads are disposed and the most recently requested HDRI wins', async () => {
  const first = deferred(), second = deferred(), late = deferred(), glb = deferred();
  globalThis.__cinematicLoads = { first: first.promise, second: second.promise, late: late.promise, glb: glb.promise };
  const world = await createCinematicScene(options);
  const a = world.loadHDRI('first'), b = world.loadHDRI('second');
  const texA = resource(), texB = resource();
  second.resolve(texB); await b;
  first.resolve(texA); await a;
  assert.equal(world.scene.environment, texB);
  const pendingHDR = world.loadHDRI('late'), pendingGLB = world.loadGLB('glb');
  world.dispose();
  assert.equal(texA.disposed, 1);
  assert.equal(texB.disposed, 1);
  const texLate = resource(), geometry = resource();
  late.resolve(texLate); glb.resolve({ scene: tree(geometry) });
  await assert.rejects(pendingHDR, /disposed/);
  await assert.rejects(pendingGLB, /disposed/);
  assert.equal(texLate.disposed, 1);
  assert.equal(geometry.disposed, 1);
});

test('authored timeline and asset errors are reported at sampled time', async () => {
  let lastFrame;
  const shots = { custom: [{ time: 0, position: [1, 2, 3], target: [0, 0, 0], fov: 50 }] };
  const world = await createCinematicScene({ ...options, shots, onFrame: (t, context) => { lastFrame = [t, context.shot]; } });
  world.sampleFrame(24);
  assert.deepEqual(lastFrame, [1, 'custom']);
  assert.equal(world.status().time, 1);
  assert.equal(world.status().renders, 1);
  globalThis.__cinematicLoads = { missing: Promise.reject(new Error('missing asset')) };
  await assert.rejects(world.loadGLB('missing'), /missing asset/);
  assert.equal(world.status().assetErrors[0].kind, 'glb');
  assert.equal(world.status().pendingAssets, 0);
  world.dispose();
});

test('failed frame updates are visible and clear after a successful frame', async () => {
  let fail = true;
  const world = await createCinematicScene({ ...options, onFrame() { if (fail) throw new Error('animation failed'); } });
  assert.throws(() => world.renderAt(1), /animation failed/);
  assert.equal(world.status().renderError, 'animation failed');
  fail = false;
  world.renderAt(1);
  assert.equal(world.status().renderError, null);
  world.dispose();
});
