import * as THREE from 'three';
import { GLTFLoader } from 'three/addons/loaders/GLTFLoader.js';

export async function createRiverBank({terrain,manifestURL,seed=7,count=24,hero=null,fetch:fetcher=globalThis.fetch}={}) {
 if(!terrain?.sample||!terrain?.riverAt||!Number.isInteger(seed)||!Number.isInteger(count)||count<0||count>60)throw new RangeError('Invalid river bank options');
 if(hero && (![hero.x,hero.z,hero.scale].every(Number.isFinite) || hero.scale<=0))throw new RangeError('Invalid foreground rock');
 const address=new URL(manifestURL,globalThis.location?.href||import.meta.url),response=await fetcher(address.href);if(!response.ok)throw new Error('Rock manifest unavailable');
 const manifest=await response.json();if(manifest.schema_version!==1||manifest.units!=='meters'||!Array.isArray(manifest.variants)||manifest.variants.length!==3)throw new Error('Invalid rock manifest');
 const group=new THREE.Group(),resources=new Set(),positions=[];group.name='Textured mossy river rocks';let state=seed>>>0;
 const random=()=>{state=(Math.imul(state,1664525)+1013904223)>>>0;return state/4294967296;};
 try{
  const variants=[];
  for(const entry of manifest.variants){
   if(!/^rock-[0-9]+\.glb$/.test(entry.file)||!Number.isSafeInteger(entry.bytes)||entry.bytes<=0||!Number.isSafeInteger(entry.triangles)||entry.triangles<=0)throw new Error('Invalid rock entry');
   const r=await fetcher(new URL(entry.file,address).href);if(!r.ok)throw new Error('Rock GLB unavailable');const bytes=await r.arrayBuffer();if(bytes.byteLength!==entry.bytes)throw new Error('Rock byte count mismatch');
   const gltf=await new GLTFLoader().parseAsync(bytes,'');let mesh;gltf.scene.traverse(o=>{if(o.isMesh){if(mesh)throw new Error('Expected a single rock mesh');mesh=o;}});if(!mesh)throw new Error('Missing rock mesh');
   const tri=(mesh.geometry.index?mesh.geometry.index.count:mesh.geometry.attributes.position.count)/3;if(tri!==entry.triangles)throw new Error('Rock triangle count mismatch');
   mesh.updateMatrixWorld(true);const geometry=mesh.geometry.clone();geometry.applyMatrix4(mesh.matrixWorld);geometry.computeBoundingBox();resources.add(geometry);resources.add(mesh.material);for(const v of Object.values(mesh.material))if(v?.isTexture)resources.add(v);mesh.geometry.dispose();
   variants.push({geometry,material:mesh.material,bottom:geometry.boundingBox.min.y,triangles:tri});
  }
  const dummy=new THREE.Object3D();let total=0;
  for(let v=0;v<variants.length;v++){
   const variant=variants[v],ordinary=Math.floor(count/3)+(v<count%3?1:0),n=ordinary+(v===0&&hero?1:0),mesh=new THREE.InstancedMesh(variant.geometry,variant.material,n);let placed=0;
   // Lift the very dark generated albedo in sRGB so the foreground retains
   // visible stone and moss detail in the same overcast scene lighting.
   if(v===0&&hero&&variant.material.map){
    const source=variant.material.map.image,canvas=document.createElement('canvas');canvas.width=source.width;canvas.height=source.height;
    const context=canvas.getContext('2d');context.drawImage(source,0,0);const pixels=context.getImageData(0,0,canvas.width,canvas.height);
    for(let k=0;k<pixels.data.length;k+=4)for(let channel=0;channel<3;channel++)pixels.data[k+channel]=Math.min(255,35+pixels.data[k+channel]*2);
    context.putImageData(pixels,0,0);const lifted=new THREE.CanvasTexture(canvas);lifted.colorSpace=THREE.SRGBColorSpace;lifted.wrapS=variant.material.map.wrapS;lifted.wrapT=variant.material.map.wrapT;lifted.flipY=variant.material.map.flipY;resources.add(lifted);variant.material.map=lifted;variant.material.needsUpdate=true;
   }
   for(let i=0;i<n;i++){
    const isHero=v===0&&hero&&i===ordinary,z=isHero?hero.z:-12+(i*3+v)/Math.max(1,count-1)*24+(random()-.5)*.6,side=(i+v)%2?1:-1,centre=terrain.riverAt(z);let lo=0,hi=8;
    for(let step=0;step<16;step++){const middle=(lo+hi)/2;if(terrain.sample(centre+side*middle,z).height<.08)lo=middle;else hi=middle;}
    const x=isHero?hero.x:centre+side*(hi+.1+random()*.35),sample=terrain.sample(x,z);if(sample.slope>.6||sample.height<.02)continue;
    const scale=isHero?hero.scale:.50+random()*.35;dummy.position.set(x,sample.height-variant.bottom*scale-.08,z);dummy.rotation.set((random()-.5)*.15,random()*Math.PI*2,(random()-.5)*.15);dummy.scale.set(scale,scale*(.8+random()*.4),scale);dummy.position.set(0,0,0);dummy.updateMatrix();const position=variant.geometry.attributes.position,point=new THREE.Vector3();let bottom=Infinity;for(let k=0;k<position.count;k++){point.fromBufferAttribute(position,k).applyMatrix4(dummy.matrix);bottom=Math.min(bottom,point.y);}dummy.position.set(x,sample.height-bottom-.03,z);dummy.updateMatrix();mesh.setMatrixAt(placed++,dummy.matrix);positions.push({x,z});
   }
   mesh.count=placed;mesh.instanceMatrix.needsUpdate=true;mesh.computeBoundingSphere();mesh.castShadow=mesh.receiveShadow=true;group.add(mesh);total+=placed*variant.triangles;
  }
  let disposed=false;return {group,positions,stats:{triangles:total,instances:positions.length,drawCalls:3},dispose(){if(disposed)return;disposed=true;group.removeFromParent();for(const r of resources)r.dispose();}};
 }catch(error){for(const r of resources)r.dispose();throw error;}
}
