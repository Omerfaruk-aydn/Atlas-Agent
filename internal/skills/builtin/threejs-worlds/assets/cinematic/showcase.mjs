import * as THREE from 'three';
import { RoomEnvironment } from 'three/addons/environments/RoomEnvironment.js';
import { createCinematicScene } from './runtime.mjs';
import { installQA } from './qa.mjs';

const errors = [];
addEventListener('error', e => errors.push(String(e.message || e.error)));
addEventListener('unhandledrejection', e => errors.push(String(e.reason)));
const originalError = console.error.bind(console);
console.error = (...args) => { errors.push(args.map(String).join(' ')); originalError(...args); };

// Framing is authored for this instrument; other scenes provide their own.
const shots = {
  wide: [{ time: 0, position: [8, 5, 10], target: [0, 1, 0], fov: 45 }],
  detail: [{ time: 0, position: [4, 2.5, 5.1], target: [0, 1, 0], fov: 34 }],
  motion: [{ time: 0, position: [7, 3.6, 8], target: [0, 1, 0], fov: 42 },
    { time: 8, position: [4, 3.1, 6], target: [0, 1, 0], fov: 42, easing: 'smooth' }],
};
const runtime = await createCinematicScene({ canvas: document.querySelector('#scene'), quality: 'preview', seed: 17, duration: 8, fps: 24, shots });
const { scene, renderer } = runtime;
const pmrem = new THREE.PMREMGenerator(renderer);
const room = new RoomEnvironment();
scene.environment = pmrem.fromScene(room, .04).texture;
room.dispose(); pmrem.dispose();
const grainPixels = new Uint8Array(128 * 128 * 4);
let random = 17;
for (let i = 0; i < grainPixels.length; i += 4) {
  random = (Math.imul(random, 1664525) + 1013904223) >>> 0;
  const v = 140 + (random >>> 27); grainPixels[i] = grainPixels[i + 1] = grainPixels[i + 2] = v; grainPixels[i + 3] = 255;
}
const grain = new THREE.DataTexture(grainPixels, 128, 128, THREE.RGBAFormat);
grain.wrapS = grain.wrapT = THREE.RepeatWrapping; grain.repeat.set(4, 2); grain.needsUpdate = true;
const metal = new THREE.MeshStandardMaterial({ color: 0x262b2f, metalness: .88, roughness: .28, roughnessMap: grain });
const dark = new THREE.MeshStandardMaterial({ color: 0x101519, metalness: .78, roughness: .38 });
const silver = new THREE.MeshStandardMaterial({ color: 0xa6aaa7, metalness: .95, roughness: .22 });
const brass = new THREE.MeshStandardMaterial({ color: 0xa77b3d, metalness: .85, roughness: .3 });
const glass = new THREE.MeshPhysicalMaterial({ color: 0x173a50, metalness: .25, roughness: .075, clearcoat: 1, clearcoatRoughness: .045, iridescence: .75, iridescenceIOR: 1.35, iridescenceThicknessRange: [150, 480] });
const lens = new THREE.Group(); lens.name = 'precision optical instrument'; lens.position.y = 1; lens.scale.setScalar(2); scene.add(lens);
function cylinder(radius, depth, z, material, radiusTop = radius) {
  const mesh = new THREE.Mesh(new THREE.CylinderGeometry(radiusTop, radius, depth, 96), material);
  mesh.rotation.x = Math.PI / 2; mesh.position.z = z; mesh.castShadow = mesh.receiveShadow = true; lens.add(mesh); return mesh;
}
cylinder(.81, 1.25, 0, metal);
cylinder(.85, .13, -.58, dark); cylinder(.78, .08, -.68, silver);
cylinder(.87, .07, .55, brass); cylinder(.91, .13, .65, dark);
cylinder(.82, .065, .74, silver); cylinder(.76, .07, .79, dark);
cylinder(.66, .035, .84, dark);
const optic = new THREE.Mesh(new THREE.SphereGeometry(.64, 96, 40, 0, Math.PI * 2, 0, Math.PI / 2), glass);
optic.rotation.x = Math.PI / 2; optic.scale.y = .22; optic.position.z = .855; lens.add(optic);
for (const [radius, color, opacity] of [[.54, 0x73b6c1, .09], [.44, 0x775696, .10], [.32, 0x3c81a0, .12]]) {
  const ring = new THREE.Mesh(new THREE.TorusGeometry(radius, .005, 8, 96), new THREE.MeshBasicMaterial({ color, transparent: true, opacity }));
  ring.position.z = .855 + .14 * Math.sqrt(1 - (radius / .64) ** 2); lens.add(ring);
}
for (let i = 0; i < 96; i++) {
  const a = i * Math.PI * 2 / 96, mesh = new THREE.Mesh(new THREE.BoxGeometry(.018, .075, .32), i % 8 === 0 ? silver : dark);
  mesh.position.set(Math.sin(a) * .823, Math.cos(a) * .823, -.08); mesh.rotation.z = -a; lens.add(mesh);
}
for (let i = 0; i < 48; i++) {
  const a = i * Math.PI * 2 / 48, mesh = new THREE.Mesh(new THREE.BoxGeometry(i % 4 === 0 ? .018 : .009, i % 4 === 0 ? .065 : .035, .004), i % 4 === 0 ? brass : silver);
  mesh.position.set(Math.sin(a) * .716, Math.cos(a) * .716, .835); mesh.rotation.z = -a; lens.add(mesh);
}
// A soft studio surface anchors the product and gives the metal something to reflect.
const floor = new THREE.Mesh(new THREE.PlaneGeometry(2000, 2000), new THREE.MeshStandardMaterial({ color: 0x151b20, roughness: .7, metalness: .25 }));
floor.rotation.x = -Math.PI / 2; floor.position.y = -.9; floor.receiveShadow = true; scene.add(floor);
scene.add(new THREE.HemisphereLight(0xb7d9ee, 0x19110c, 1.5));
const key = new THREE.DirectionalLight(0xdcecff, 4); key.position.set(2, 5, 4); scene.add(key);
const rim = new THREE.DirectionalLight(0xe1a15b, 3); rim.position.set(-4, 2, -3); scene.add(rim);
installQA(runtime, errors);
window.__cinematic = runtime;
runtime.renderAt(0);
