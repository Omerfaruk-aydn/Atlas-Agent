import test from 'node:test';
import assert from 'node:assert/strict';
import {registerHooks} from 'node:module';
const threeURL=new URL('./third_party/three/build/three.module.js',import.meta.url).href;
registerHooks({resolve(s,c,next){return s==='three'?{url:threeURL,shortCircuit:true}:next(s,c);}});
const {forestLayout,createForest}=await import('./forest.mjs');
const terrain={sample:(x,z)=>({height:1+x*.001,slope:.1})};
test('forest layout is seeded, bounded and rejects steep ground',()=>{
 const a=forestLayout({seed:5,count:100,terrain});const b=forestLayout({seed:5,count:100,terrain});const c=forestLayout({seed:6,count:100,terrain});
 assert.deepEqual(a,b);assert.notDeepEqual(a,c);assert.equal(a.length,100);assert.ok(a.every(p=>p.x>=-38&&p.x<=38&&p.z>=-35&&p.z<=-13&&p.height>0));
 assert.ok(a.some(p=>p.variant<4));assert.ok(a.some(p=>p.variant>=4));assert.ok(new Set(a.map(p=>p.variant)).size>=5);
 assert.equal(forestLayout({terrain:{sample:()=>({height:1,slope:.9})}}).length,0);assert.throws(()=>forestLayout({terrain,count:401}),RangeError);
});
test('woodland uses seeded three-dimensional branches and leaves including frame tree',()=>{
 const options={seed:5,count:4,terrain,frameTree:{x:-5,z:11,height:14,width:12}};
 const a=createForest(options),b=createForest(options);
 assert.equal(a.stats.trees,5);assert.ok(a.stats.branches>100);assert.ok(a.stats.leaves>3000);
 assert.equal(a.group.children.length,2);assert.ok(a.group.children.every(o=>o.isInstancedMesh));
 for(const mesh of a.group.children){assert.ok(mesh.count<=mesh.instanceMatrix.count);assert.ok([...mesh.instanceMatrix.array].every(Number.isFinite));}
 assert.deepEqual(a.group.children[0].instanceMatrix.array,b.group.children[0].instanceMatrix.array);
 assert.deepEqual(a.group.children[1].instanceMatrix.array,b.group.children[1].instanceMatrix.array);
 const pos=a.group.children[1].geometry.getAttribute('position');assert.ok([...pos.array].some((v,i)=>i%3===2&&v!==0));
 a.dispose();a.dispose();b.dispose();
 assert.throws(()=>createForest({terrain:{sample:()=>({height:-.1,slope:0})},count:0,frameTree:{x:0,z:0}}),/dry ground/);
});
