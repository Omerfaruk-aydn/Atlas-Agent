# GLB showroom and Rapier raycast vehicle (Three.js r187)

Use this blueprint after the three-tier asset gate in `aaa-pipeline.md`. Inspect
all downloaded GLB/glTF files with `assets_3d` before binding. Validate license,
node roles, measured dimensions, orientation and actual wheel hierarchy; the
inspector's roles are candidates, not a promise that every model has movable
wheels. A single fused mesh, skinned wheel, shared geometry or animation may
need Blender editing before it can be independently steered. Serve assets over
HTTP(S), with correct CORS; do not assume a `file:` URL can fetch them.

## Versions and load boundary

```html
<script type="importmap">
{"imports": {
  "three": "https://cdn.jsdelivr.net/npm/three@0.187.0/build/three.module.js",
  "three/addons/": "https://cdn.jsdelivr.net/npm/three@0.187.0/examples/jsm/",
  "@dimforge/rapier3d-compat": "https://cdn.jsdelivr.net/npm/@dimforge/rapier3d-compat@0.14.0/rapier.es.js"
}}
</script>
```

```js
import * as THREE from 'three';
import RAPIER from '@dimforge/rapier3d-compat';
import { GLTFLoader } from 'three/addons/loaders/GLTFLoader.js';
import { DRACOLoader } from 'three/addons/loaders/DRACOLoader.js';
import { HDRLoader } from 'three/addons/loaders/HDRLoader.js';

async function loadVehicle(url, inspection) {
  const loader = new GLTFLoader();
  let draco;
  if (inspection.needs_draco) {
    draco = new DRACOLoader();
    draco.setDecoderPath('https://cdn.jsdelivr.net/npm/three@0.187.0/examples/jsm/libs/draco/gltf/');
    loader.setDRACOLoader(draco);
  }
  try { return await loader.loadAsync(url); }
  finally { draco?.dispose(); }
}
async function setEnvironment(scene, hdrURL) {
  const hdr = await new HDRLoader().loadAsync(hdrURL);
  hdr.mapping = THREE.EquirectangularReflectionMapping;
  scene.environment = hdr;
  scene.environmentIntensity = 1.0;
  return hdr; // Dispose when no longer used, after clearing scene.environment.
}
```

Use the manifest from `vehicles.export_vehicle_glb` for hub positions, radius,
wheelbase, track, forward axis and names; verify its coordinate frame against
the loaded nodes and inspector. The exported `Wheel_FL`, `Wheel_FR`, `Wheel_RL`,
`Wheel_RR` origins are at their hubs. External assets can instead have wheel
vertices baked around the car origin. Normalize the entire model once into
meters, Y-up, X-right, Z-forward, before deriving physics dimensions. Handle a
negative forward axis with an explicit rotation of the model and coordinates;
Rapier's forward-axis setting selects an axis, not its sign. Ensure the model
and its wheel parents have unit scale and no shear; bake nonuniform scale or
animated transforms in Blender. A rotated or mirrored wheel may also require a
fixed orientation adapter so its actual axle aligns with local X.

### Pivot normalization

For already hub-centered manifest nodes, preserve the hub position and create
steering and spinning groups there; do not move geometry to the bounding-box
center. For baked, rigid, separately selectable wheels, the following 15-line
helper preserves the world transform while inserting pivots. A symmetric tire's
world AABB center is only an estimate of its hub: measure or use an explicit
hub marker for asymmetric or rotated geometry. Call before animation, with
world matrices up to date, and verify the wheel spins without wobble.

```js
function recenterWheelPivot(wheelObj) {
  const parent = wheelObj.parent;
  if (!parent) throw new Error('Wheel needs a parent');
  parent.updateWorldMatrix(true, true);
  const box = new THREE.Box3().setFromObject(wheelObj);
  if (box.isEmpty()) throw new Error('Empty wheel');
  const hub = box.getCenter(new THREE.Vector3());
  const localHub = parent.worldToLocal(hub.clone());
  const steerPivot = new THREE.Group();
  steerPivot.position.copy(localHub);
  parent.add(steerPivot);
  const spinPivot = new THREE.Group();
  steerPivot.add(spinPivot);
  spinPivot.attach(wheelObj);
  return { steerPivot, spinPivot };
}
```

For the manifest case use the same insertion procedure but replace the box
center with `wheelObj.getWorldPosition(new THREE.Vector3())`. Do not include
chassis-mounted calipers in the spinning subtree. `attach` preserves transforms
only with compatible scale; check visually at full lock and full rotation. The
physics code below expects each `steerPivot` to be a direct child of the
chassis visual root, in chassis-local coordinates. Reparent accordingly while
preserving world transforms. Reset steering and spin before calculating hubs.

## Materials and rendering

Bind material roles using inspected names and visual inspection, not a generic
name substring applied blindly. Clone materials before changing a shared one;
preserve maps, UV transforms, side, alpha and color-space semantics. For body
paint, construct `MeshPhysicalMaterial` preserving the source color/base map
and metalness/roughness maps, then set `clearcoat: 1`,
`clearcoatRoughness: 0.04`, and subtle tiled flake normal/roughness maps.
Color textures are sRGB; normal and roughness maps remain linear. For glass
use physical transmission, `transmission: 1`, suitable `ior`, tint, thickness
and restrained roughness; preserve interior geometry and test sorted
transparency. Give separately identified light lenses emissive materials;
update their `emissiveIntensity` from the headlight switch and service brake
or handbrake input. Do not turn every shared lens on accidentally.

Use a real Poly Haven HDR through `HDRLoader` when available and a calibrated
`scene.environmentIntensity`. Use a roughness-mapped ambientCG/Poly Haven
studio or asphalt floor with soft contact shadows; avoid a raw horizon-banding
`Reflector`. Use `THREE.Timer`, `THREE.PCFShadowMap`, and a multisampled
HalfFloat composer: `RenderPass` → `GTAOPass` → restrained
`UnrealBloomPass` → `SMAAPass` → `OutputPass`. Size all passes on resize and
perform isolated `visual-qa` reviews for `?pass=clay` and `?pass=final`.

## Physics and controls

The following integration recipe assumes `hubs` is an array in FL, FR, RL, RR
order of **resting visual hub centers in chassis-local meters**, `wheels` is
an equally ordered array of `{steerPivot, spinPivot}`, and `visualRoot` is the
rigid body's visual root. Each pivot must start at its measured hub in this
frame. The collider example is a starting point, not a fit for every asset.
Make the chassis origin and collider fit measured geometry and preserve wheel
ground clearance. Offset the mass-bearing collider down to lower center of mass;
this also moves collision geometry, so verify its underside and body outline.
The wheel ray starts one rest length above the measured hub. The initial body
origin is lifted by the same rest length so the tires start above ground; tune
spawn from the real model's ground plane. Rapier values below are starting
points requiring tests with the real mass, geometry and surface.

```js
await RAPIER.init();
const world = new RAPIER.World({ x: 0, y: -9.81, z: 0 });
const dt = 1 / 60, rest = 0.30, radius = wheelRadius; // meters, from manifest/measurement
world.timestep = dt;
const body = world.createRigidBody(RAPIER.RigidBodyDesc.dynamic()
  .setTranslation(0, rest, 0).setCanSleep(false));
world.createCollider(RAPIER.ColliderDesc.cuboid(0.85, 0.34, 1.85)
  .setTranslation(0, 0.60, 0).setMass(2150), body);
const controller = world.createVehicleController(body);
controller.indexUpAxis = 1;
controller.setIndexForwardAxis = 2; // 0.14.0 setter is named this way.
for (let i = 0; i < 4; i++) {
  const h = hubs[i];
  controller.addWheel({ x: h.x, y: h.y + rest, z: h.z },
    { x: 0, y: -1, z: 0 }, { x: -1, y: 0, z: 0 }, rest, radius);
  controller.setWheelSuspensionStiffness(i, 30);
  controller.setWheelMaxSuspensionTravel(i, 0.20);
  controller.setWheelSuspensionCompression(i, 4.4);
  controller.setWheelSuspensionRelaxation(i, 5.0);
  controller.setWheelFrictionSlip(i, 3.0);
  controller.setWheelMaxSuspensionForce(i, 30000);
}
// Add fixed ground and obstacle colliders before the first update.
world.createCollider(RAPIER.ColliderDesc.cuboid(100, 0.1, 100)
  .setTranslation(0, -0.1, 0));
```

Rays need query-pipeline updates; `world.step()` refreshes them in 0.14. Prime
with a fixed step before entering drive. Keep a collision-free spawn and do not
put the suspension ray origin inside another collider. The suspension and tire
forces are not a full tire model. Test both the sign of steering and engine
force against the actual axis convention and adjust if required.

```js
const keys = new Set();
addEventListener('keydown', e => { if (!e.repeat) keys.add(e.code); });
addEventListener('keyup', e => keys.delete(e.code));
addEventListener('blur', () => keys.clear());
const down = (...codes) => codes.some(c => keys.has(c));
const approach = (a, b, rate) => a + (b - a) * (1 - Math.exp(-rate * dt));
let steer = 0, throttle = 0;
const wheelbase = Math.abs(hubs[0].z - hubs[2].z);
const track = Math.abs(hubs[0].x - hubs[1].x);
function ackermann(angle, x) {
  if (Math.abs(angle) < 1e-5) return 0;
  const turnRadius = wheelbase / Math.tan(Math.abs(angle));
  const inner = Math.sign(angle) * x > 0;
  return Math.sign(angle) * Math.atan(wheelbase / Math.max(0.1, turnRadius + (inner ? -track / 2 : track / 2)));
}
function applyControls() {
  steer = approach(steer, (Number(down('KeyA','ArrowLeft')) - Number(down('KeyD','ArrowRight'))) * 0.48, 5);
  throttle = approach(throttle, Number(down('KeyW','ArrowUp')) - Number(down('KeyS','ArrowDown')), 2.5);
  const service = down('KeyB');
  const handbrake = down('Space');
  for (let i = 0; i < 4; i++) {
    controller.setWheelSteering(i, i < 2 ? ackermann(steer, hubs[i].x) : 0);
    controller.setWheelEngineForce(i, i >= 2 ? throttle * 3500 : 0);
    controller.setWheelBrake(i, service ? 120 : (handbrake && i >= 2 ? 180 : 0));
  }
  brakeMaterial.emissiveIntensity = service || handbrake ? 4 : 0.15;
}
```

Use a fixed step, cap accumulated time to avoid a spiral after tab suspension,
and interpolate both chassis pose and wheel state. Store unwrapped wheel angles
if the source wraps; use shortest-angle interpolation for wrapped values. A
frame's wheel position is connection minus current suspension length along Y;
steering is around Y and spin around X after adapting the model axes.

```js
function snapshot() {
  const p = body.translation(), q = body.rotation();
  return {
    p: new THREE.Vector3(p.x, p.y, p.z),
    q: new THREE.Quaternion(q.x, q.y, q.z, q.w),
    wheels: wheels.map((_, i) => {
      const c = controller.wheelChassisConnectionPointCs(i);
      const length = controller.wheelSuspensionLength(i);
      const steering = controller.wheelSteering(i), rotation = controller.wheelRotation(i);
      if (!c || length == null || steering == null || rotation == null) throw new Error('Invalid wheel index');
      return { p: new THREE.Vector3(c.x, c.y - length, c.z), steering, rotation };
    })
  };
}
function drawPose(a, b, alpha) {
  visualRoot.position.lerpVectors(a.p, b.p, alpha);
  visualRoot.quaternion.slerpQuaternions(a.q, b.q, alpha);
  wheels.forEach(({steerPivot, spinPivot}, i) => {
    const x = a.wheels[i], y = b.wheels[i];
    steerPivot.position.lerpVectors(x.p, y.p, alpha);
    steerPivot.rotation.y = THREE.MathUtils.lerp(x.steering, y.steering, alpha);
    spinPivot.rotation.x = THREE.MathUtils.lerp(x.rotation, y.rotation, alpha);
  });
}
world.step();
let previous = snapshot(), current = previous, accumulator = 0;
const timer = new THREE.Timer();
timer.connect(document);
renderer.setAnimationLoop(() => {
  timer.update();
  accumulator = Math.min(accumulator + timer.getDelta(), 0.25);
  while (accumulator >= dt) {
    previous = current;
    if (mode === 'drive') { applyControls(); controller.updateVehicle(dt); world.step(); }
    current = snapshot();
    accumulator -= dt;
  }
  drawPose(previous, current, accumulator / dt);
  // Animate a separate showroom presentation parent only in showroom mode.
  composer.render();
});
```

For example, install the mode transition and QA state adapter in the host app
before starting the animation loop. The named camera, pass, lighting and render
functions are application-specific and must actually apply the requested state.

```js
let mode = 'showroom';
function setMode(next) {
  if (next !== 'showroom' && next !== 'drive') throw new Error('Invalid mode');
  if (next === mode) return;
  keys.clear(); steer = 0; throttle = 0; accumulator = 0;
  presentationRoot.rotation.set(0, 0, 0);
  timer.update();
  previous = current = snapshot();
  mode = next;
}
addEventListener('keydown', e => {
  if (e.code === 'KeyM' && !e.repeat) setMode(mode === 'drive' ? 'showroom' : 'drive');
});
const qa = window.__atlas3d; // Existing harness owns ready and report.
const originalSetState = qa.setState.bind(qa);
qa.setState = state => {
  const { view, pass, mode: requestedMode, lights, ...restState } = state;
  if (requestedMode !== undefined) setMode(requestedMode);
  if (view !== undefined) setCameraView(view);
  if (pass !== undefined) setVisualPass(pass);
  if (lights !== undefined) setLights(lights);
  originalSetState(restState);
  drawPose(current, current, 1);
  composer.render();
};
```

Keep turntable rotation on `presentationRoot`, an identity parent of
`visualRoot`, and reset it before drive; never rotate the physics root
independently. Preserve body pose and velocities across the mode switch, or
explicitly reset them if that is the product design. Clear input and reset the
accumulator on transitions to prevent jumps; snapshots are synchronized above.
Maintain the existing QA `ready` and `report()` contract. Avoid placing the
physics world or ground under the rotating presentation parent.

Build proving-ground ramps as genuinely sloped fixed colliders: a rotated cuboid
or matching convex hull/trimesh aligned with the rendered ramp. Avoid vertical
steps at entries; use smooth speed bumps and slalom cones with matching
colliders. Test chassis clearance, suspension bottoming, wheel-ground contact,
braking, reset, transitions, and frame-rate-independent motion; raycast wheels
can miss narrow obstacles between steps. Dispose controllers with
`world.removeVehicleController(controller)`, free the world, textures and
renderer resources on teardown. Check asset-specific pivots, handling, lights,
clay and final captures before calling the result production-ready.
