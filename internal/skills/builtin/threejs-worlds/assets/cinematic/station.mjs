import * as THREE from 'three';
import { createCinematicScene } from './runtime.mjs';
import { createStationArchitecture } from './architectural.mjs';
import { createSurfaceTextures, createWater } from './surfaces.mjs';
import { installQA } from './qa.mjs';
import { stationShots } from './station-shots.mjs';
import { createHDRPipeline } from './hdr.mjs';
import { createVegetation } from './vegetation.mjs';

const errors = [];
addEventListener('error', e => errors.push(String(e.message || e.error)));
addEventListener('unhandledrejection', e => errors.push(String(e.reason)));
const originalError = console.error.bind(console);
console.error = (...args) => { errors.push(args.map(String).join(' ')); originalError(...args); };
const seed = 73, shots = stationShots;
let water, vegetation;
const runtime = await createCinematicScene({ canvas: document.querySelector('#scene'), seed, duration: 8, fps: 24, shots,
  onFrame: (t, { scene, camera }) => { water?.update(runtime.renderer, scene, camera, t); vegetation?.update(t); } });
const { scene, renderer, camera } = runtime;
const hdr = createHDRPipeline(renderer, { quality: 'medium', threshold: 1, knee: .45, strength: .38, exposure: 1 });
runtime.setRenderPipeline(hdr);
scene.fog = new THREE.FogExp2(0x58717d, .018);
const sky = document.createElement('canvas'); sky.width = 16; sky.height = 512;
const ctx = sky.getContext('2d'), gradient = ctx.createLinearGradient(0, 0, 0, 512);
gradient.addColorStop(0, '#07152e'); gradient.addColorStop(.28, '#243b5b'); gradient.addColorStop(.43, '#525a72'); gradient.addColorStop(.54, '#796c77'); gradient.addColorStop(1, '#7a8085');
ctx.fillStyle = gradient; ctx.fillRect(0, 0, 16, 512);
const skyTexture = new THREE.CanvasTexture(sky); skyTexture.colorSpace = THREE.SRGBColorSpace; scene.background = skyTexture;
const stoneTexture = createSurfaceTextures(THREE, { kind: 'stone', seed, size: 256, repeats: 4 });
const stone = new THREE.MeshStandardMaterial({ color: 0xa09b8c, roughness: .88, map: stoneTexture.map, normalMap: stoneTexture.normalMap, roughnessMap: stoneTexture.roughnessMap });
const trim = new THREE.MeshStandardMaterial({ color: 0xb7ac95, roughness: .75 });
const frame = new THREE.MeshStandardMaterial({ color: 0x322f2b, roughness: .52, metalness: .18 });
const glass = new THREE.MeshPhysicalMaterial({ color: 0xcea46d, roughness: .24, metalness: .18, transparent: true, opacity: .22, side: THREE.DoubleSide });
const interior = new THREE.MeshStandardMaterial({ color: 0xd88a40, emissive: 0xffa43a, emissiveIntensity: 3.2, roughness: .8 });
const station = createStationArchitecture({ seed, depth: 2.8, materials: { stone, trim, frame, glass, interior } }); scene.add(station.group);
const dark = new THREE.MeshStandardMaterial({ color: 0x282d2d, roughness: .92 });
const woodTexture = createSurfaceTextures(THREE, { kind: 'wood', seed: seed + 1, size: 256, repeats: 3 });
const wood = new THREE.MeshStandardMaterial({ color: 0x665445, roughness: .65, map: woodTexture.map, normalMap: woodTexture.normalMap, roughnessMap: woodTexture.roughnessMap });
const warm = new THREE.MeshBasicMaterial({ color: new THREE.Color(0xffc67a).multiplyScalar(3) });
function box(w, h, d, mat, x, y, z, name) { const o = new THREE.Mesh(new THREE.BoxGeometry(w,h,d), mat); o.position.set(x,y,z); o.name = name; o.castShadow = o.receiveShadow = true; scene.add(o); return o; }
box(12.6, .5, 3.4, dark, 0, -.24, -.5, 'stone quay');
box(13, .18, 2.8, wood, 0, .08, 2.3, 'timber landing');
const joints = new THREE.InstancedMesh(new THREE.BoxGeometry(.035,.012,2.7), dark, 21), jointTransform = new THREE.Object3D();
for (let i = -10; i <= 10; i++) { jointTransform.position.set(i * .58,.18,2.3); jointTransform.updateMatrix(); joints.setMatrixAt(i + 10, jointTransform.matrix); }
joints.instanceMatrix.needsUpdate = true; joints.name = 'plank joints'; scene.add(joints);
const lanternLocations = [];
for (const x of [-5.8, 5.8]) {
  for (const z of [1.25, 3.5]) { box(.16, 1.2, .16, frame, x, .7, z, 'landing post'); lanternLocations.push([x,z]); }
  box(.09, .09, 2.4, frame, x, 1, 2.4, 'railing');
}
function instances(geometry, material, positions, name) {
  const mesh = new THREE.InstancedMesh(geometry, material, positions.length), o = new THREE.Object3D(); mesh.name = name;
  positions.forEach(([x,y,z], i) => { o.position.set(x,y,z); o.updateMatrix(); mesh.setMatrixAt(i,o.matrix); });
  mesh.instanceMatrix.needsUpdate = true; mesh.castShadow = mesh.receiveShadow = true; scene.add(mesh); return mesh;
}
instances(new THREE.BoxGeometry(.24,.3,.24), warm, lanternLocations.map(([x,z]) => [x,1.42,z]), 'lantern warm glass');
instances(new THREE.BoxGeometry(.32,.055,.32), frame, lanternLocations.flatMap(([x,z]) => [[x,1.24,z],[x,1.60,z]]), 'lantern metal caps');
instances(new THREE.BoxGeometry(.026,.35,.026), frame, lanternLocations.flatMap(([x,z]) => [-.12,.12].flatMap(dx => [-.12,.12].map(dz => [x+dx,1.42,z+dz]))), 'lantern metal glazing bars');
// The long diagonal bridge continues out of frame to the near left bank.
const bridge = new THREE.Group(); bridge.position.set(-5,.0,2.5); bridge.rotation.y = .28; scene.add(bridge);
function bridgeBox(w,h,d,material,x,y,z) { const mesh = new THREE.Mesh(new THREE.BoxGeometry(w,h,d),material); mesh.position.set(x,y,z); mesh.castShadow = mesh.receiveShadow = true; bridge.add(mesh); }
bridgeBox(30,.2,1.35,wood,-15,.12,0);
const pilePositions = [];
for (let x = -30; x <= 0; x += 2) for (const z of [-.65,.65]) pilePositions.push([x, -.65, z]);
instances(new THREE.CylinderGeometry(.13,.16,1.8,10), frame, pilePositions, 'submerged timber piles');
const piles = scene.children.at(-1); bridge.add(piles);
const postPositions = [];
for (let x = -30; x <= 0; x += 1.7) for (const z of [-.58,.58]) postPositions.push([x,.7,z]);
instances(new THREE.BoxGeometry(.10,1.15,.10), frame, postPositions, 'access bridge posts');
const bridgePosts = scene.children.at(-1); bridge.add(bridgePosts);
for (const z of [-.58,.58]) bridgeBox(30,.09,.09,frame,-15,1.22,z);
const rope = new THREE.Mesh(new THREE.TubeGeometry(new THREE.CatmullRomCurve3([new THREE.Vector3(-5.4,.32,3.3),new THREE.Vector3(-4.8,.2,3.7),new THREE.Vector3(-4.2,.32,3.3)]), 24, .035, 6, false), new THREE.MeshStandardMaterial({color:0x9d896c,roughness:1})); scene.add(rope);
// Mooring bollards communicate the scale of the landing.
for (const x of [-4.7, 4.7]) { const bollard = new THREE.Mesh(new THREE.CylinderGeometry(.13, .17, .5, 12), frame); bollard.position.set(x, .35, 3.2); scene.add(bollard); }
// Low, layered shoreline shapes stay behind the station and provide scale.
for (let layer = 0; layer < 3; layer++) {
  const shape = new THREE.Shape(); shape.moveTo(-200, -5); shape.lineTo(-200, 1);
  const hash = i => { let n = Math.imul(i + 1009 * layer + 527, 0x45d9f3b); n = Math.imul(n ^ (n >>> 16), 0x45d9f3b); return ((n ^ (n >>> 16)) >>> 0) / 4294967296; };
  const smooth = x => { const i=Math.floor(x), t=x-i, s=t*t*(3-2*t); return hash(i)*(1-s)+hash(i+1)*s; };
  for (let i = 0; i <= 160; i++) { const x = -200 + i * 2.5, y = 1 + 2.5*smooth(i/13) + .9*smooth(i/4.2); shape.lineTo(x, y); }
  shape.lineTo(205, -5); shape.closePath();
  const mesh = new THREE.Mesh(new THREE.ShapeGeometry(shape), new THREE.MeshBasicMaterial({ color: [0x455a6b, 0x354f5e, 0x2a4351][layer], fog: true }));
  mesh.position.z = -48 - layer * 12; scene.add(mesh);
}
// A low, continuous shore anchors the vegetation and distant lights.
box(240,.6,22,new THREE.MeshStandardMaterial({color:0x3e5358,roughness:1}),0,-.12,-28,'distant continuous waterfront embankment');
const distantLights = Array.from({length: 24}, (_,i) => [-42+i*3.7, .42 + (i%3)*.15, -18.5-(i%4)*1.4]);
instances(new THREE.SphereGeometry(.10,8,6), warm, distantLights, 'distant warm shore lights');
// Irregular low banks give the foreground reeds actual ground contact.
const bankMaterial = new THREE.MeshStandardMaterial({color:0x293b35,roughness:1,side:THREE.DoubleSide});
for (const side of [-1,1]) {
  const shape = new THREE.Shape(), points = [[8,18],[8.5,14],[9,12],[9.5,10.5],[10.4,9.7],[12,9.1],[13.4,9.4],[15,8.6],[18,9],[25,8],[30,20]];
  points.forEach(([x,z],i) => i ? shape.lineTo(side*x,-z) : shape.moveTo(side*x,-z)); shape.closePath();
  const bank = new THREE.Mesh(new THREE.ShapeGeometry(shape),bankMaterial); bank.rotation.x=-Math.PI/2; bank.position.y=.13; bank.name='natural planted bank'; scene.add(bank);
}
const treePositions = [];
for (let i=0;i<20;i++) { const side=i%2 ? 1 : -1, j=Math.floor(i/2); treePositions.push({x:side*((side<0?15:8)+(j%5)*2.8+(j%3)*.6),z:-17-(j%4)*2.8,scale:.65+((j*7)%6)*.12,species:j%3===0?'willow':'broadleaf'}); }
const reedPositions = [];
for (let i=0;i<80;i++) { const side=i%2 ? 1 : -1; reedPositions.push({x:side*(10+(i%13)*.42),z:10+Math.floor(i/13)*.9,scale:.65+(i%5)*.09}); }
vegetation = createVegetation(THREE,{seed:seed+6,quality:'medium',trees:treePositions,reeds:reedPositions,terrain:()=>.16}); scene.add(vegetation.group);
const stars = new Float32Array(90*3); let starSeed=seed;
for(let i=0;i<90;i++){starSeed=(Math.imul(starSeed,1664525)+1013904223)>>>0;stars[3*i]=(starSeed/4294967296-.5)*180;starSeed=(Math.imul(starSeed,1664525)+1013904223)>>>0;stars[3*i+1]=15+starSeed/4294967296*45;stars[3*i+2]=-75;}
const starGeometry=new THREE.BufferGeometry(); starGeometry.setAttribute('position',new THREE.BufferAttribute(stars,3));
scene.add(new THREE.Points(starGeometry,new THREE.PointsMaterial({color:0xb8d6ee,size:.16,sizeAttenuation:true,fog:false})));
const moon = new THREE.Mesh(new THREE.SphereGeometry(1.05,24,12),new THREE.MeshBasicMaterial({color:new THREE.Color(0xc9ddf0).multiplyScalar(1.8),fog:false})); moon.position.set(-68,28,-72); scene.add(moon);
const haloCanvas=document.createElement('canvas'); haloCanvas.width=haloCanvas.height=128; const haloCtx=haloCanvas.getContext('2d');
const haloGradient=haloCtx.createRadialGradient(64,64,2,64,64,64); haloGradient.addColorStop(0,'rgba(150,200,255,.28)'); haloGradient.addColorStop(.25,'rgba(105,165,240,.1)'); haloGradient.addColorStop(1,'rgba(100,160,240,0)');
haloCtx.fillStyle=haloGradient; haloCtx.fillRect(0,0,128,128); const haloMap=new THREE.CanvasTexture(haloCanvas); haloMap.colorSpace=THREE.SRGBColorSpace;
const halo=new THREE.Sprite(new THREE.SpriteMaterial({map:haloMap,transparent:true,depthWrite:false,fog:false})); halo.position.copy(moon.position); halo.scale.set(12,12,1); scene.add(halo);
water = createWater(THREE, { width: 120, height: 120, quality: 'medium' }); water.mesh.position.y = -.12; scene.add(water.mesh);
// Broken, soft amber glints sit on the rippled water in front of the windows.
const glint = new THREE.MeshBasicMaterial({ color: 0xe4a058, transparent: true, opacity: .16, depthWrite: false });
const glints = new THREE.InstancedMesh(new THREE.PlaneGeometry(1, 1), glint, 27);
const glintMatrix = new THREE.Object3D();
for (let i = 0; i < 27; i++) {
  const z = 4 + (i % 9) * .48, x = (Math.floor(i / 9) - 1) * 3.6 + Math.sin(i * 2.1) * .3;
  glintMatrix.rotation.x = -Math.PI / 2; glintMatrix.position.set(x, -.105, z); glintMatrix.scale.set(.2 + (i % 4) * .1, .025, 1); glintMatrix.updateMatrix();
  glints.setMatrixAt(i, glintMatrix.matrix);
}
glints.instanceMatrix.needsUpdate = true; scene.add(glints);
// Warm pools illuminate the quay while blue sky fill keeps the stone legible.
let skyFill, keyLight;
for (const o of scene.children) if (o.isHemisphereLight) { skyFill = o; o.intensity = .9; } else if (o.isDirectionalLight) { keyLight = o; o.intensity = .9; o.color.set(0x91b6d8); }
const warmLights = [];
for (const x of [-4.5, 0, 4.5]) { const light = new THREE.PointLight(0xffae55, 13, 8, 2); light.position.set(x, 6.1, .45); scene.add(light); warmLights.push(light); }
for (const x of [-8,-4,0,4]) { const light = new THREE.PointLight(0xffad5c, 8, 6, 2); light.position.set(x, 1.65, 2.6); scene.add(light); warmLights.push(light); }
const clay = new THREE.MeshStandardMaterial({ color: 0xa8aaa7, roughness: 1 });
const qa = installQA(runtime, errors); let pass = 'final', bloom = true;
const originalSetState = qa.setState;
qa.setState = state => {
  if (state.pass !== undefined) {
    if (!['clay', 'material', 'final'].includes(state.pass)) throw new Error('Unknown comparison pass');
    pass = state.pass; scene.overrideMaterial = pass === 'clay' ? clay : null;
    for (const l of warmLights) l.visible = pass === 'final';
    skyFill.intensity = pass === 'final' ? .9 : 1.5; keyLight.intensity = pass === 'final' ? .9 : 1.8;
    scene.fog.density = pass === 'final' ? .018 : 0;
  }
  if (state.bloom !== undefined) bloom = Boolean(state.bloom);
  hdr.setEnabled(bloom);
  runtime.setRenderPipeline(pass === 'final' ? hdr : null);
  return originalSetState(state);
};
window.__cinematic = runtime;
window.__cinematicCompare = { status() {
  const s = runtime.status(); let hash = 2166136261, meshes = 0;
  const feed = n => { const value = Number.isFinite(n) ? Math.round(n * 100000) : 0; hash = Math.imul(hash ^ value, 16777619) >>> 0; };
  scene.updateMatrixWorld(true);
  scene.traverse(o => { if (!o.isMesh) return; meshes++; o.matrixWorld.elements.forEach(feed);
    const positions = o.geometry.getAttribute('position'); if (positions) for (const v of positions.array) feed(v);
    if (o.isInstancedMesh) for (const v of o.instanceMatrix.array) feed(v);
  });
  return { pass, bloom, hdrPeak: pass === 'final' && bloom ? hdr.linearPeak() : null, seed, time: s.time, view: s.shot, camera: { position: camera.position.toArray(), quaternion: camera.quaternion.toArray(), fov: camera.fov }, geometry: { meshes, checksum: hash } };
} };
runtime.renderAt(0);
