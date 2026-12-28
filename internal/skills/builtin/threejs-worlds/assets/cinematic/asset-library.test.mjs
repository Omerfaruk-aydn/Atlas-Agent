import test from 'node:test';
import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';
const threeURL = new URL('./third_party/three/build/three.module.js', import.meta.url).href;
const addons = new URL('./third_party/three/examples/jsm/', import.meta.url).href;
registerHooks({ resolve(specifier, context, next) {
  if (specifier === 'three') return {url: threeURL, shortCircuit: true};
  if (specifier.startsWith('three/addons/')) return {url: new URL(specifier.slice(13), addons).href, shortCircuit: true};
  return next(specifier, context);
} });
const THREE = await import(threeURL);
const { createAssetLibrary } = await import('./asset-library.mjs');
function fixture() {
  const binary = new Float32Array([-1,-1,-1, 1,-1,1, 0,1,0]);
  const gltf = {asset:{version:'2.0'},scene:0,scenes:[{nodes:[0]}],nodes:[{mesh:0}],meshes:[{primitives:[{attributes:{POSITION:0}}]}],buffers:[{byteLength:binary.byteLength}],bufferViews:[{buffer:0,byteLength:binary.byteLength}],accessors:[{bufferView:0,componentType:5126,count:3,type:'VEC3',min:[-1,-1,-1],max:[1,1,1]}]};
  let json = Buffer.from(JSON.stringify(gltf)); json = Buffer.concat([json,Buffer.alloc((4-json.length%4)%4,32)]);
  const glb = Buffer.alloc(20+json.length+8+binary.byteLength); glb.writeUInt32LE(0x46546c67,0);glb.writeUInt32LE(2,4);glb.writeUInt32LE(glb.length,8);glb.writeUInt32LE(json.length,12);glb.writeUInt32LE(0x4e4f534a,16);json.copy(glb,20);glb.writeUInt32LE(binary.byteLength,20+json.length);glb.writeUInt32LE(0x004e4942,24+json.length);Buffer.from(binary.buffer).copy(glb,28+json.length);
  const manifest = {schema_version:1,asset_id:'fixture',source:{path:'fixture.blend',provenance:'generated-original'},units:'meters',bounds:{min:[-1,-1,-1],max:[1,1,1]},lods:[0,1,2].map(level=>({level,file:`${level}.glb`,bytes:glb.length,triangles:1}))};
  return {glb,manifest};
}
function fetchFixture(f) { return async url => String(url).endsWith('.json') ? new Response(JSON.stringify(f.manifest)) : new Response(f.glb); }
test('loads real GLBs, shares resources, selects LOD and disposes once', async () => {
  const f=fixture(), library=createAssetLibrary({fetch:fetchFixture(f)}), asset=await library.load('https://example.test/manifest.json');
  const a=asset.instantiate({distances:[0,5,10]}), b=asset.instantiate({distances:[0,5,10]});
  assert.notEqual(a.levels[0].object,b.levels[0].object);
  const mesh=a.levels[0].object.getObjectByProperty('isMesh',true), other=b.levels[0].object.getObjectByProperty('isMesh',true); assert.equal(mesh.geometry,other.geometry);
  const camera=new THREE.PerspectiveCamera(); camera.position.z=7; camera.updateMatrixWorld(); a.updateMatrixWorld(); a.update(camera); assert.equal(a.getCurrentLevel(),1);
  let disposed=0;mesh.geometry.addEventListener('dispose',()=>disposed++);library.dispose();library.dispose();assert.equal(disposed,1);assert.throws(()=>asset.instantiate(),/disposed/);
});
test('rejects invalid manifests, budgets, missing files and corrupt geometry', async () => {
  const f=fixture(); let lib=createAssetLibrary({fetch:fetchFixture(f),maxTriangles:2}); await assert.rejects(lib.load('https://example.test/a.json'),/budget/); lib.dispose();
  f.manifest.bounds.max[0]=10;lib=createAssetLibrary({fetch:fetchFixture(f)});await assert.rejects(lib.load('https://example.test/a.json'),/bounds or scale/);lib.dispose();
  f.manifest.bounds.max[0]=1;f.manifest.lods[0].triangles=2;lib=createAssetLibrary({fetch:fetchFixture(f)});await assert.rejects(lib.load('https://example.test/a.json'),/triangle count/);lib.dispose();
  lib=createAssetLibrary({fetch:async ()=>new Response('',{status:404})});await assert.rejects(lib.load('https://example.test/a.json'),/404/);lib.dispose();
});
