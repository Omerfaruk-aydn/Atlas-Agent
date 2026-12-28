import * as THREE from 'three';
import { HDRLoader } from 'three/addons/loaders/HDRLoader.js';
import { GLTFLoader } from 'three/addons/loaders/GLTFLoader.js';
import { cameraPose, defaultShots, frameTime, validateShots } from './camera.mjs';

// Pixel limits constrain the drawing buffer, including device pixel ratio.
export const QUALITY = Object.freeze({
  preview: Object.freeze({ maxPixels: 1280 * 720, maxDPR: 1, shadow: 1024 }),
  cinematic: Object.freeze({ maxPixels: 1920 * 1080, maxDPR: 1.5, shadow: 2048 }),
  film: Object.freeze({ maxPixels: 3840 * 2160, maxDPR: 1, shadow: 2048 }),
});

export async function createCinematicScene({ canvas, quality = 'preview', seed = 1, duration = 8, fps = 24, width, height, exposure = 1, shots, initialShot, onFrame } = {}) {
  const settings = Object.hasOwn(QUALITY, quality) ? QUALITY[quality] : undefined;
  if (!canvas || !settings) throw new TypeError('A canvas and a valid quality are required');
  if (!Number.isFinite(seed) || !Number.isFinite(duration) || duration <= 0 || !Number.isFinite(fps) || fps <= 0 || fps > 240 || !Number.isFinite(exposure) || exposure <= 0) throw new RangeError('Invalid scene settings');
  if (onFrame !== undefined && typeof onFrame !== 'function') throw new TypeError('onFrame must be a function');
  const timeline = validateShots(shots ?? defaultShots(duration), duration);
  const firstShot = initialShot ?? (Object.hasOwn(timeline, 'wide') ? 'wide' : Object.keys(timeline)[0]);
  cameraPose(firstShot, 0, duration, timeline);
  const renderer = new THREE.WebGLRenderer({ canvas, antialias: true, alpha: false });
  renderer.outputColorSpace = THREE.SRGBColorSpace;
  renderer.toneMapping = THREE.AgXToneMapping;
  renderer.toneMappingExposure = exposure;
  renderer.shadowMap.enabled = true;
  renderer.shadowMap.type = THREE.PCFShadowMap;
  const scene = new THREE.Scene();
  scene.background = new THREE.Color(0x202b35);
  const camera = new THREE.PerspectiveCamera(45, 1, 0.05, 500);
  const fill = new THREE.HemisphereLight(0xc3d7e8, 0x383029, 0.7);
  const sun = new THREE.DirectionalLight(0xffead0, 3);
  sun.position.set(8, 14, 9);
  sun.castShadow = true;
  sun.shadow.mapSize.set(settings.shadow, settings.shadow);
  Object.assign(sun.shadow.camera, { left: -15, right: 15, top: 15, bottom: -15, near: 0.5, far: 60 });
  sun.shadow.camera.updateProjectionMatrix();
  sun.shadow.normalBias = 0.02;
  sun.shadow.bias = -0.0002;
  sun.shadow.radius = 2;
  scene.add(fill, sun, sun.target);
  let shot = firstShot, disposed = false, environmentRequest = 0, renderPipeline = null;
  const state = { time: 0, shot, renders: 0, renderError: null, pendingAssets: 0, loadedAssets: 0, assetErrors: [] };
  const owned = new Set();
  function assertLive() { if (disposed) throw new Error('Scene has been disposed'); }
  function resize(w = width ?? canvas.clientWidth ?? 1280, h = height ?? canvas.clientHeight ?? 720) {
    assertLive();
    if (!Number.isFinite(w) || !Number.isFinite(h) || w <= 0 || h <= 0) throw new RangeError('Invalid canvas size');
    if (w < 1 || h < 1 || w > 16384 || h > 16384) throw new RangeError('Canvas dimensions must be between 1 and 16384 pixels');
    const deviceRatio = globalThis.devicePixelRatio;
    const dpr = Number.isFinite(deviceRatio) && deviceRatio > 0 ? Math.min(deviceRatio, settings.maxDPR) : 1;
    const scale = Math.min(1, Math.sqrt(settings.maxPixels / (w * h * dpr * dpr)));
    renderer.setPixelRatio(dpr * scale);
    renderer.setSize(Math.floor(w), Math.floor(h), false);
    if (renderPipeline) { const size = renderer.getDrawingBufferSize(new THREE.Vector2()); renderPipeline.resize(size.x, size.y); }
    camera.aspect = w / h;
    camera.updateProjectionMatrix();
  }
  function renderAt(seconds) {
    assertLive();
    const pose = cameraPose(shot, seconds, duration, timeline);
    const time = Math.max(0, Math.min(duration, seconds));
    try {
      if (onFrame) onFrame(time, { scene, camera, shot });
      camera.position.fromArray(pose.position);
      camera.lookAt(...pose.target);
      camera.fov = pose.fov;
      camera.updateProjectionMatrix();
      if (renderPipeline) renderPipeline.render(scene, camera); else renderer.render(scene, camera);
      state.renderError = null;
    } catch (error) {
      state.renderError = String(error?.message ?? error);
      throw error;
    }
    state.time = time;
    state.shot = shot;
    state.renders++;
  }
  function setShot(name) { assertLive(); cameraPose(name, 0, duration, timeline); shot = name; }
  function status() { return { ...state, assetErrors: [...state.assetErrors] }; }
  function setRenderPipeline(pipeline) {
    assertLive();
    if (pipeline !== null && (!pipeline || typeof pipeline.render !== 'function' || typeof pipeline.resize !== 'function')) throw new TypeError('Invalid render pipeline');
    renderPipeline = pipeline;
    if (pipeline) { const size = renderer.getDrawingBufferSize(new THREE.Vector2()); pipeline.resize(size.x,size.y); }
  }
  async function trackAsset(kind, url, load) {
    state.pendingAssets++;
    try { const result = await load(); state.loadedAssets++; return result; }
    catch (error) { state.assetErrors.push({ kind, url: String(url), message: String(error?.message ?? error) }); throw error; }
    finally { state.pendingAssets--; }
  }
  function material(options = {}) { assertLive(); const value = new THREE.MeshPhysicalMaterial(options); owned.add(value); return value; }
  async function loadHDRI(url) {
    assertLive();
    const request = ++environmentRequest;
    return trackAsset('hdri', url, async () => {
      const texture = await new HDRLoader().loadAsync(url);
      if (disposed) { texture.dispose(); throw new Error('Scene has been disposed'); }
      texture.mapping = THREE.EquirectangularReflectionMapping;
      owned.add(texture);
      if (request === environmentRequest) scene.environment = texture;
      return texture;
    });
  }
  async function loadGLB(url) {
    assertLive();
    return trackAsset('glb', url, async () => {
      const gltf = await new GLTFLoader().loadAsync(url);
      if (disposed) { disposeTree(gltf.scene); throw new Error('Scene has been disposed'); }
      scene.add(gltf.scene);
      return gltf;
    });
  }
  function dispose() {
    if (disposed) return;
    disposed = true;
    renderer.setAnimationLoop(null);
    disposeTree(scene, owned);
    for (const resource of owned) resource.dispose();
    owned.clear();
    renderer.dispose();
  }
  try { resize(); } catch (error) { dispose(); throw error; }
  return { scene, camera, renderer, quality, seed, duration, fps, resize, renderAt, setShot, setRenderPipeline, status, material, loadHDRI, loadGLB, sampleFrame: frame => renderAt(frameTime(frame, fps, duration)), dispose };
}

function disposeTree(root, resources = new Set()) {
  root.traverse(object => {
    if (object.geometry) resources.add(object.geometry);
    const materials = Array.isArray(object.material) ? object.material : [object.material];
    for (const material of materials) {
      if (!material) continue;
      resources.add(material);
      for (const value of Object.values(material)) if (value?.isTexture) resources.add(value);
    }
  });
  // A caller-provided set is disposed by its owner, avoiding double disposal.
  if (arguments.length < 2) for (const resource of resources) resource.dispose();
}
