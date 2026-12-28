import * as THREE from 'three';
import { GLTFLoader } from 'three/addons/loaders/GLTFLoader.js';
import { clone } from 'three/addons/utils/SkeletonUtils.js';

// Loads self-contained, metre-scale GLBs. Shared GPU resources belong to the library.
export function createAssetLibrary({ maxBytes = 32 * 1024 * 1024, maxTriangles, fetch: fetcher = globalThis.fetch } = {}) {
  if (!Number.isSafeInteger(maxBytes) || maxBytes <= 0 || (maxTriangles !== undefined && (!Number.isSafeInteger(maxTriangles) || maxTriangles <= 0)) || typeof fetcher !== 'function') throw new TypeError('Invalid asset library options');
  const resources = new Set(), pending = new Map(); let disposed = false;
  const own = (object, owned) => object.traverse(node => {
    const add = resource => { if (owned.has(resource)) return; owned.add(resource); if (disposed) resource.dispose(); else resources.add(resource); };
    if (node.geometry) add(node.geometry);
    for (const material of node.material ? (Array.isArray(node.material) ? node.material : [node.material]) : []) {
      add(material);
      for (const value of Object.values(material)) if (value?.isTexture) add(value);
    }
  });
  async function request(url) {
    const response = await fetcher(url);
    if (!response.ok) throw new Error(`Asset request failed (${response.status}): ${url}`);
    return response;
  }
  async function load(manifestURL) {
    if (disposed) throw new Error('Asset library is disposed');
    const url = new URL(manifestURL, globalThis.location?.href || import.meta.url).href;
    if (pending.has(url)) return pending.get(url);
    const work = (async () => {
      const manifest = await (await request(url)).json();
      if (manifest.schema_version !== 1 || !manifest.asset_id || manifest.units !== 'meters' || !manifest.source?.path || !manifest.source?.provenance || !Array.isArray(manifest.lods) || !manifest.lods.length || !manifest.bounds || !['min', 'max'].every(k => Array.isArray(manifest.bounds[k]) && manifest.bounds[k].length === 3 && manifest.bounds[k].every(Number.isFinite))) throw new Error('Invalid asset manifest');
      if (manifest.bounds.min.some((v, i) => v >= manifest.bounds.max[i]) || manifest.bounds.max.some((v, i) => v - manifest.bounds.min[i] > 1000)) throw new Error('Invalid asset bounds or scale');
      const scenes = [], owned = new Set(); let bytes = 0, triangles = 0;
      try {
        for (let i = 0; i < manifest.lods.length; i++) {
          const entry = manifest.lods[i];
          if (entry.level !== i || typeof entry.file !== 'string' || !/^[a-zA-Z0-9_.-]+\.glb$/.test(entry.file) || !Number.isSafeInteger(entry.bytes) || entry.bytes <= 0 || !Number.isSafeInteger(entry.triangles) || entry.triangles <= 0) throw new Error('Invalid LOD entry');
          bytes += entry.bytes; triangles += entry.triangles;
          if (bytes > maxBytes || (maxTriangles !== undefined && triangles > maxTriangles)) throw new Error('Asset budget exceeded');
          const response = await request(new URL(entry.file, url).href);
          const declaredLength = Number(response.headers?.get('content-length'));
          if (declaredLength && declaredLength !== entry.bytes) throw new Error('Asset byte count mismatch');
          const data = await response.arrayBuffer();
          if (data.byteLength !== entry.bytes || data.byteLength < 20) throw new Error('Asset byte count mismatch');
          const view = new DataView(data);
          if (view.getUint32(0, true) !== 0x46546c67 || view.getUint32(4, true) !== 2 || view.getUint32(8, true) !== data.byteLength || view.getUint32(16, true) !== 0x4e4f534a || view.getUint32(12, true) > data.byteLength - 20) throw new Error('Invalid GLB');
          const json = JSON.parse(new TextDecoder().decode(new Uint8Array(data, 20, view.getUint32(12, true))).trim());
          if ([...(json.buffers || []), ...(json.images || [])].some(item => item.uri)) throw new Error('External GLB resources are not allowed');
          const gltf = await new GLTFLoader().parseAsync(data, '');
          const scene = gltf.scene; own(scene, owned); scenes.push(scene);
          let actualTriangles = 0, meshes = 0;
          scene.updateMatrixWorld(true);
          scene.traverse(node => {
            if (!node.isMesh) return;
            meshes++;
            const geometry = node.geometry, position = geometry.getAttribute('position');
            if (!position || !Array.from(position.array).every(Number.isFinite)) throw new Error('Invalid geometry positions');
            actualTriangles += (geometry.index ? geometry.index.count : position.count) / 3;
            node.castShadow = node.receiveShadow = true;
          });
          if (!meshes || actualTriangles !== entry.triangles) throw new Error('Asset triangle count mismatch');
          const bounds = new THREE.Box3().setFromObject(scene);
          if (bounds.isEmpty() || ![...bounds.min.toArray(), ...bounds.max.toArray()].every(Number.isFinite)) throw new Error('Invalid geometry bounds');
          for (let axis = 0; axis < 3; axis++) {
            const key = ['x', 'y', 'z'][axis], tolerance = Math.max(.02, (manifest.bounds.max[axis] - manifest.bounds.min[axis]) * .05);
            if (Math.abs(bounds.min[key] - manifest.bounds.min[axis]) > tolerance || Math.abs(bounds.max[key] - manifest.bounds.max[axis]) > tolerance) throw new Error('Asset bounds or scale mismatch');
          }
        }
        if (disposed) throw new Error('Asset library is disposed');
        return { manifest, instantiate({ distances = scenes.map((_, i) => i * 20) } = {}) {
          if (disposed) throw new Error('Asset library is disposed');
          if (!Array.isArray(distances) || distances.length !== scenes.length || distances[0] !== 0 || distances.some((v, i) => !Number.isFinite(v) || (i > 0 && v <= distances[i - 1]))) throw new Error('Invalid LOD distances');
          const lod = new THREE.LOD(); lod.name = manifest.asset_id;
          scenes.forEach((scene, i) => lod.addLevel(clone(scene), distances[i]));
          return lod;
        } };
      } catch (error) { for (const resource of owned) if (resources.delete(resource)) resource.dispose(); throw new Error(`Failed to load ${manifest.asset_id}: ${error.message}`, { cause: error }); }
    })();
    pending.set(url, work);
    try { return await work; } catch (error) { pending.delete(url); throw error; }
  }
  return { load, dispose() { if (disposed) return; disposed = true; for (const resource of resources) resource.dispose(); resources.clear(); } };
}
