import test from 'node:test';
import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';
const threeURL=new URL('./third_party/three/build/three.module.js',import.meta.url).href;
const addons=new URL('./third_party/three/examples/jsm/',import.meta.url).href;
registerHooks({resolve(s,c,next){if(s==='three')return {url:threeURL,shortCircuit:true};if(s.startsWith('three/addons/'))return {url:new URL(s.slice(13),addons).href,shortCircuit:true};return next(s,c);}});
const {validatePlacement}=await import('./world-dressing.mjs');
const terrain={sample:()=>({height:2,slope:.05})};
const base={x:0,z:0,radius:.5,terrain};
test('checks ground, paths, obstacles and other placements',()=>{
 assert.deepEqual(validatePlacement(base),{ok:true,height:2});
 assert.equal(validatePlacement({...base,terrain:{sample:()=>({height:0,slope:.3})}}).reason,'slope');
 assert.equal(validatePlacement({...base,paths:[{a:[-2,0],b:[2,0],width:1}]}).reason,'path');
 assert.equal(validatePlacement({...base,obstacles:[{minX:-1,maxX:1,minZ:-1,maxZ:1}]}).reason,'obstacle');
 assert.equal(validatePlacement({...base,occupied:[{x:.7,z:0,radius:.3}]}).reason,'collision');
});
