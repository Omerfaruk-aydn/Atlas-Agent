import * as THREE from 'three';
import { mergeGeometries } from 'three/addons/utils/BufferGeometryUtils.js';
import { GLTFLoader } from 'three/addons/loaders/GLTFLoader.js';
import { createCinematicScene } from './runtime.mjs';
import { createHDRPipeline } from './hdr.mjs';
import { createTerrain } from './terrain.mjs';
import { createGroundCover } from './groundcover.mjs';
import { createVegetation } from './vegetation.mjs';
import { createSurfaceTextures, createWater } from './surfaces.mjs';
import { createMill } from './mill-model.mjs';
import { createAssetLibrary } from './asset-library.mjs';
import { createWorldDressing } from './world-dressing.mjs';
import { createForest } from './forest.mjs';
import { createRiverBank } from './river-bank.mjs';
import { installQA } from './qa.mjs';
import { createFairytaleSky } from './fairytale-sky.mjs';

// Golden-hour river mill: 6.4 m stone body; wind, wheel and water use one clock.
const errors=[]; addEventListener('error',e=>errors.push(String(e.message||e.error))); addEventListener('unhandledrejection',e=>errors.push(String(e.reason)));
const oldError=console.error.bind(console); console.error=(...args)=>{errors.push(args.map(String).join(' '));oldError(...args);};
const seed=119, shots={legacy:[{time:0,position:[13,5.2,18],target:[4.5,3,0],fov:46}],wide:[{time:0,position:[11.6,4.8,16.4],target:[4.5,3.15,0],fov:48}],detail:[{time:0,position:[10,4.4,11],target:[3.7,2.9,1],fov:42}],motion:[{time:0,position:[13,5.2,18],target:[4.5,3,0],fov:46},{time:8,position:[14,5.5,17],target:[4.5,3,0],fov:46,easing:'smooth'}]};
let water, plants, mill, smokeUpdate=()=>{};
const runtime=await createCinematicScene({canvas:document.querySelector('#scene'),quality:'cinematic',seed,shots,duration:8,fps:24,onFrame:(t,{scene,camera})=>{water?.update(runtime.renderer,scene,camera,t);plants?.update(t);mill?.update(t);smokeUpdate(t);}});
const {scene,renderer,camera}=runtime;
runtime.renderAt(0);
const sunPosition=new THREE.Vector3(-.72,.72,.999).unproject(camera).sub(camera.position).normalize().multiplyScalar(70).add(camera.position);
const shaftSettings=null;
const hdr=createHDRPipeline(renderer,{quality:'low',threshold:1.05,knee:.45,strength:.28,exposure:1,sunShafts:shaftSettings}); runtime.setRenderPipeline(hdr);
const skyMap=createFairytaleSky(THREE,document);scene.background=skyMap;scene.fog=new THREE.FogExp2(0x778079,.018);
const sunCanvas=document.createElement('canvas');sunCanvas.width=sunCanvas.height=128;const sunCtx=sunCanvas.getContext('2d');const sunGrad=sunCtx.createRadialGradient(64,64,42,64,64,63);sunGrad.addColorStop(0,'rgba(255,255,255,1)');sunGrad.addColorStop(1,'rgba(255,255,255,0)');sunCtx.fillStyle=sunGrad;sunCtx.fillRect(0,0,128,128);const sunMap=new THREE.CanvasTexture(sunCanvas);sunMap.colorSpace=THREE.SRGBColorSpace;
const disk=new THREE.Sprite(new THREE.SpriteMaterial({map:sunMap,color:new THREE.Color(0xffd39a).multiplyScalar(3),transparent:true,depthWrite:false,fog:false}));disk.position.copy(sunPosition);disk.scale.set(2.8,2.8,1);disk.renderOrder=-1;disk.visible=false;scene.add(disk);
let sun,fill; for(const o of scene.children) if(o.isDirectionalLight){sun=o;o.position.set(-25,18,32);o.color.set(0xd6d3c5);o.intensity=1.7;o.target.position.set(6,1,0);o.shadow.camera.left=-16;o.shadow.camera.right=16;o.shadow.camera.top=16;o.shadow.camera.bottom=-16;o.shadow.camera.near=.5;o.shadow.camera.far=100;o.shadow.normalBias=.003;o.shadow.bias=-.00012;o.shadow.camera.updateProjectionMatrix();}else if(o.isHemisphereLight){fill=o;o.color.set(0xaeb6b2);o.groundColor.set(0x373d30);o.intensity=.85;}
const terrain=createTerrain(THREE,{seed,width:80,depth:80,resolution:129,erosionIterations:30,riverWidth:4}); scene.add(terrain.mesh);
const forest=createForest({terrain,seed:seed+8,count:60,frameTree:{x:-4,z:8,height:14,width:12}});scene.add(forest.group);
const cover=createGroundCover(THREE,{terrain,seed:seed+10,quality:'high',includeRocks:false,riverWidth:4,bounds:{minX:-18,maxX:18,minZ:-22,maxZ:22},building:{minX:2.4,maxX:9.5,minZ:-3.5,maxZ:4},exclusions:[{minX:7.6,maxX:8.9,minZ:2.8,maxZ:8.0}]});scene.add(cover.group);
const bank=await createRiverBank({terrain,manifestURL:'./assets/river-rocks/manifest.json',seed:seed+9,count:30,hero:{x:12,z:10,scale:1.3}});scene.add(bank.group);
addEventListener('pagehide',()=>{forest.dispose();cover.dispose();bank.dispose();},{once:true});
const stoneTex=createSurfaceTextures(THREE,{kind:'stone',seed,size:512,repeats:6}),woodTex=createSurfaceTextures(THREE,{kind:'wood',seed:seed+1,size:512,repeats:4}),roofTex=createSurfaceTextures(THREE,{kind:'roof',seed:seed+2,size:512,repeats:4});
const stone=new THREE.MeshStandardMaterial({color:0xb8ae92,roughness:.87,map:stoneTex.map,normalMap:stoneTex.normalMap,roughnessMap:stoneTex.roughnessMap});
const wood=new THREE.MeshStandardMaterial({color:0x7a5134,roughness:.8,map:woodTex.map,normalMap:woodTex.normalMap,roughnessMap:woodTex.roughnessMap});
const roof=new THREE.MeshStandardMaterial({color:0x784638,roughness:.78,map:roofTex.map,normalMap:roofTex.normalMap,roughnessMap:roofTex.roughnessMap});
const metal=new THREE.MeshStandardMaterial({color:0x3a3930,metalness:.65,roughness:.53});
const glass=new THREE.MeshPhysicalMaterial({color:0xffc078,roughness:.2,transparent:true,opacity:.22,side:THREE.DoubleSide});
const interior=new THREE.MeshStandardMaterial({color:0xd68739,emissive:0xffad46,emissiveIntensity:2.1,roughness:.8});
const wheelMode = new URLSearchParams(location.search).get('wheel') || 'asset';
if (wheelMode && wheelMode !== 'asset') throw new Error('Unknown wheel mode');
let wheelLibrary, wheelAsset;
if (wheelMode === 'asset') {
  wheelLibrary = createAssetLibrary();
  try { wheelAsset = (await wheelLibrary.load('./assets/water-wheel/manifest.json')).instantiate({distances:[0,15,35]}); }
  catch (error) { wheelLibrary.dispose(); throw error; }
  const mergedWheelGeometries=[];
  for (const level of wheelAsset.levels) {
    const source=level.object, batches=new Map(); source.updateMatrixWorld(true);
    source.traverse(object=>{
      if(!object.isMesh || object.isSkinnedMesh || Array.isArray(object.material))return;
      const geometry=object.geometry.clone().applyMatrix4(object.matrixWorld);
      const key=Object.keys(geometry.attributes).sort().join(',')+'|'+(geometry.index?'indexed':'plain');
      let byKey=batches.get(object.material);if(!byKey){byKey=new Map();batches.set(object.material,byKey);}
      if(!byKey.has(key))byKey.set(key,[]);byKey.get(key).push(geometry);
    });
    const replacement=new THREE.Group();
    for(const [material,byKey] of batches) for(const geometries of byKey.values()){
      const merged=mergeGeometries(geometries);for(const geometry of geometries)geometry.dispose();
      if(!merged)throw new Error('Cannot merge wheel geometry');
      mergedWheelGeometries.push(merged);const mesh=new THREE.Mesh(merged,material);mesh.castShadow=mesh.receiveShadow=true;replacement.add(mesh);
    }
    wheelAsset.remove(source);level.object=replacement;wheelAsset.add(replacement);
  }
  addEventListener('pagehide', () => {for(const geometry of mergedWheelGeometries)geometry.dispose();wheelLibrary.dispose();}, {once:true});
}
mill=createMill({stone,wood,roof,metal,glass,interior,wheelAsset});
const heritage=await new GLTFLoader().loadAsync('./assets/stone-mill/stone-mill.glb');
for(const child of [...mill.group.children]) if(child!==mill.wheel){mill.group.remove(child);child.traverse(o=>o.geometry?.dispose());}
heritage.scene.traverse(o=>{if(o.isMesh){o.castShadow=true;o.receiveShadow=true;}});mill.group.add(heritage.scene);
const base=terrain.sample(6,0).height;mill.group.position.set(6,base,0);mill.wheel.position.y=1.45-base;scene.add(mill.group);
const dressing=await createWorldDressing({catalogURL:'./assets/dressing-catalog.json',terrain,seed:seed+4,
  paths:[{a:[8.25,3.1],b:[8.25,7.4],width:1.0}],obstacles:[{minX:2.4,maxX:9.5,minZ:-3.5,maxZ:2.7}],
  placements:[{asset:'crate',x:10.2,z:3.4,cluster:'loading',story:'grain delivery',wear:true},{asset:'barrel',x:11.2,z:3.9,cluster:'loading',story:'water for the mill',wear:true},{asset:'crate',x:10.3,z:4.5,cluster:'loading',story:'stored grain',wear:true}]});
if(dressing.accepted.length!==3) throw new Error(`Mill dressing placement failed: ${JSON.stringify(dressing.rejected)}`);
scene.add(dressing.group);addEventListener('pagehide',()=>dressing.dispose(),{once:true});
const bearing=new THREE.Mesh(new THREE.CylinderGeometry(.14,.14,1.35,12),wood);bearing.rotation.z=Math.PI/2;bearing.position.set(2.5,1.45,2.95);bearing.castShadow=true;scene.add(bearing);
water=createWater(THREE,{width:80,height:80,quality:'medium'});water.mesh.position.y=.02;scene.add(water.mesh);
// Trim the reflective surface to the terrain's actual meandering river bed.
const riverVertices=[],riverIndices=[],riverShore=[];
function riverBank(x,z,side){let lo=0,hi=4;for(let i=0;i<16;i++){const mid=(lo+hi)/2;if(terrain.sample(x+side*mid,z).height<.02)lo=mid;else hi=mid;}return x+side*(lo+hi)/2;}
for(let i=0;i<=160;i++){const z=-40+i*.5,x=terrain.riverAt(z);riverVertices.push(riverBank(x,z,-1),-z,0,x,-z,0,riverBank(x,z,1),-z,0);riverShore.push(1,0,1);if(i<160){const k=i*3;riverIndices.push(k,k+3,k+1,k+1,k+3,k+4,k+1,k+4,k+2,k+2,k+4,k+5);}}
const riverGeometry=new THREE.BufferGeometry();riverGeometry.setAttribute('position',new THREE.Float32BufferAttribute(riverVertices,3));riverGeometry.setAttribute('shore',new THREE.Float32BufferAttribute(riverShore,1));riverGeometry.setIndex(riverIndices);riverGeometry.computeVertexNormals();water.mesh.geometry.dispose();water.mesh.geometry=riverGeometry;
// Broken arcs at the wheel contact suggest foam without obscuring the water.
const foamMat=new THREE.MeshBasicMaterial({color:0xd5dcc8,transparent:true,opacity:.35,depthWrite:false});
for(let i=0;i<4;i++){const arc=new THREE.Mesh(new THREE.TorusGeometry(.32+i*.16,.012,5,28,Math.PI*1.2),foamMat);arc.rotation.x=-Math.PI/2;arc.rotation.z=i*1.4;arc.position.set(1.95,.035,2.95);arc.scale.y=.42;scene.add(arc);}
// Fine, broken eddies trace water contact around partially submerged stones.
const eddyGeo=new THREE.TorusGeometry(.30,.014,5,28,Math.PI*1.15),eddyMat=new THREE.MeshBasicMaterial({color:0xd5eee2,transparent:true,opacity:.48,depthWrite:false}),eddies=new THREE.InstancedMesh(eddyGeo,eddyMat,bank.positions.length),eddyTransform=new THREE.Object3D();
bank.positions.forEach((point,i)=>{const riverX=terrain.riverAt(point.z),x=point.x+(riverX-point.x)*.24;eddyTransform.position.set(x,.045,point.z);eddyTransform.rotation.set(-Math.PI/2,0,i*1.7);eddyTransform.scale.set(1,.45,1);eddyTransform.updateMatrix();eddies.setMatrixAt(i,eddyTransform.matrix);});eddies.instanceMatrix.needsUpdate=true;scene.add(eddies);
// Stepping stones follow sampled ground to the door without floating.
const pathGeometry=new THREE.BoxGeometry(1,1,1,1,1,1),pathMat=new THREE.MeshStandardMaterial({color:0x746f60,roughness:1}),path=new THREE.InstancedMesh(pathGeometry,pathMat,9),pathObj=new THREE.Object3D();
const pathPosition=pathGeometry.attributes.position;for(let i=0;i<pathPosition.count;i++){const x=pathPosition.getX(i),y=pathPosition.getY(i),z=pathPosition.getZ(i);pathPosition.setXYZ(i,x*(z>0?.88:1.08)+(y>0?.05:0),y,z*(x>0?.88:1.06));}pathGeometry.computeVertexNormals();
for(let i=0;i<9;i++){const z=3.1+i*.48,x=8.25+Math.sin(i*.9)*.18;pathObj.position.set(x,terrain.sample(x,z).height+.025,z);pathObj.rotation.set(.03*Math.sin(i),Math.sin(i*1.7)*.37,.025*Math.cos(i));pathObj.scale.set(.83+(i%3)*.09,.12,.36+(i%4)*.035);pathObj.updateMatrix();path.setMatrixAt(i,pathObj.matrix);}path.instanceMatrix.needsUpdate=true;path.castShadow=path.receiveShadow=true;scene.add(path);
// Water spilling below the hub is made of separate curved translucent streams.
const cascadeMat=new THREE.MeshBasicMaterial({color:0xc5d9d1,transparent:true,opacity:.34,side:THREE.DoubleSide,depthWrite:false});
const cascadeVertices=[],cascadeIndices=[];
for(let j=0;j<19;j++){const start=cascadeVertices.length/3,offset=(j-9)*.034;for(let k=0;k<=12;k++){const t=k/12,x=1.75+offset-.45*t*t+Math.sin(j*5+k*.7)*.008,y=1.25-1.20*t,z=3.48+offset*.25,w=.004+.006*(.5+.5*Math.sin(j*7));cascadeVertices.push(x-w,y,z,x+w,y,z);if(k<12 && (k+j*3)%7!==0){const q=start+k*2;cascadeIndices.push(q,q+1,q+2,q+1,q+3,q+2);}}}
const cascadeGeometry=new THREE.BufferGeometry();cascadeGeometry.setAttribute('position',new THREE.Float32BufferAttribute(cascadeVertices,3));cascadeGeometry.setIndex(cascadeIndices);const cascade=new THREE.Mesh(cascadeGeometry,cascadeMat);scene.add(cascade);
const dropGeo=new THREE.IcosahedronGeometry(.025,0),dropMat=new THREE.MeshBasicMaterial({color:0xc6d9d2,transparent:true,opacity:.65,depthWrite:false}),drops=new THREE.InstancedMesh(dropGeo,dropMat,80),dropDummy=new THREE.Object3D();
for(let i=0;i<80;i++){const t=(i%20)/20,spread=Math.sin(i*9.4)*(.05+.2*t);dropDummy.position.set(1.72-.45*t*t+spread,1.23-1.18*t,3.48+Math.cos(i*13)*.08);dropDummy.scale.setScalar(.45+(i%5)*.12);dropDummy.updateMatrix();drops.setMatrixAt(i,dropDummy.matrix);}drops.instanceMatrix.needsUpdate=true;scene.add(drops);
const fenceMat=new THREE.MeshStandardMaterial({color:0x4b4233,roughness:1}),postGeo=new THREE.CylinderGeometry(.055,.07,1.05,7),railGeo=new THREE.CylinderGeometry(.045,.045,2.1,7);
for(let i=0;i<5;i++){const x=10.5+i*1.8,z=-5.8,post=new THREE.Mesh(postGeo,fenceMat);post.position.set(x,terrain.sample(x,z).height+.5,z);post.castShadow=true;scene.add(post);if(i<4){const rail=new THREE.Mesh(railGeo,fenceMat);rail.position.set(x+.9,terrain.sample(x+.9,z).height+.7,z);rail.rotation.z=Math.PI/2;rail.castShadow=true;scene.add(rail);}}
// Soft chimney smoke is procedural and follows the deterministic scene clock.
const smokeCanvas=document.createElement('canvas');smokeCanvas.width=smokeCanvas.height=64;const smokeCtx=smokeCanvas.getContext('2d'),sg=smokeCtx.createRadialGradient(32,32,0,32,32,32);sg.addColorStop(0,'rgba(255,255,255,.28)');sg.addColorStop(1,'rgba(255,255,255,0)');smokeCtx.fillStyle=sg;smokeCtx.fillRect(0,0,64,64);
const smokeGeometry=new THREE.BufferGeometry(),smokePositions=new Float32Array(9*3);smokeGeometry.setAttribute('position',new THREE.BufferAttribute(smokePositions,3));const smokeMaterial=new THREE.PointsMaterial({color:0xc7c2a8,map:new THREE.CanvasTexture(smokeCanvas),transparent:true,opacity:.48,depthWrite:false,size:1.4});const smoke=new THREE.Points(smokeGeometry,smokeMaterial);scene.add(smoke);
function updateSmoke(t){for(let i=0;i<9;i++){const rise=(i*.35+t*.18)%3.2;smokePositions[i*3]=7.55+rise*.42;smokePositions[i*3+1]=base+7.3+rise;smokePositions[i*3+2]=-1.1+Math.sin(i+rise)*.16;}smokeGeometry.attributes.position.needsUpdate=true;}
smokeUpdate=updateSmoke;
const treePositions=[];
const reeds=[];
plants=createVegetation(THREE,{seed:seed+2,quality:'high',trees:treePositions,reeds,terrain:(x,z)=>terrain.sample(x,z).height,mask:(x,z,kind)=>{const s=terrain.sample(x,z);return s.height>.02&&s.slope<.65&&(kind!=='tree'||Math.hypot(x-6,z)>6);}});scene.add(plants.group);
const lantern=new THREE.PointLight(0xffb05a,1.8,3.2,2);lantern.position.set(7.62,base+1.58,2.75);scene.add(lantern);const warmLights=[lantern];
const clay=new THREE.MeshStandardMaterial({color:0xaaaaa2,roughness:1});let pass='final',bloom=true,shafts=true;const qa=installQA(runtime,errors),originalSetState=qa.setState;
qa.setState=state=>{if(state.pass!==undefined){if(!['clay','material','final'].includes(state.pass))throw new Error('Unknown pass');pass=state.pass;scene.overrideMaterial=pass==='clay'?clay:null;for(const l of warmLights)l.visible=pass==='final';sun.intensity=pass==='final'?1.7:1.8;fill.intensity=pass==='final'?.85:1.2;scene.fog.density=pass==='final'?.018:0;}if(state.bloom!==undefined)bloom=!!state.bloom;if(state.shafts!==undefined)shafts=!!state.shafts;hdr.setEnabled(bloom);hdr.setSunShafts(shafts?shaftSettings:null);runtime.setRenderPipeline(pass==='final'?hdr:null);return originalSetState(state);};
const occluder=new THREE.Mesh(new THREE.SphereGeometry(1.4,16,8),new THREE.MeshBasicMaterial({color:0x39483b}));occluder.position.copy(camera.position).lerp(sunPosition,.2);occluder.visible=false;scene.add(occluder);
window.__millDebug={wheelAsset,dressing,forest,bank,cover,occlude(value){occluder.visible=!!value;}};
window.__cinematic=runtime;window.__cinematicCompare={status(){const s=runtime.status();let hash=2166136261,meshes=0;const feed=n=>{const v=Number.isFinite(n)?Math.round(n*100000):0;hash=Math.imul(hash^v,16777619)>>>0;};scene.updateMatrixWorld(true);scene.traverse(o=>{if(!o.isMesh)return;meshes++;o.matrixWorld.elements.forEach(feed);const p=o.geometry.getAttribute('position');if(p)for(const v of p.array)feed(v);if(o.isInstancedMesh)for(const v of o.instanceMatrix.array)feed(v);});return{pass,bloom,hdrPeak:pass==='final'&&bloom?hdr.linearPeak():null,seed,time:s.time,view:s.shot,camera:{position:camera.position.toArray(),quaternion:camera.quaternion.toArray(),fov:camera.fov},geometry:{meshes,checksum:hash},wheelAngle:mill.wheel.rotation.z,terrain:terrain.stats,vegetation:plants.stats};}};
runtime.renderAt(0);

