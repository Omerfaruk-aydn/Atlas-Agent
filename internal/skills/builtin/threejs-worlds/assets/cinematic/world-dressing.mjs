import * as THREE from 'three';
import { createAssetLibrary } from './asset-library.mjs';

// Distances are in metres; paths and obstacles reserve space for people and structures.
export function validatePlacement({x,z,radius,terrain,paths=[],obstacles=[],occupied=[],maxSlope=.15}) {
  if (![x,z,radius,maxSlope].every(Number.isFinite) || radius <= 0) throw new Error('Invalid placement');
  const ground=terrain.sample(x,z);
  if (!Number.isFinite(ground.height) || !Number.isFinite(ground.slope) || ground.slope>maxSlope) return {ok:false,reason:'slope'};
  for (const p of paths) {
    const dx=p.b[0]-p.a[0],dz=p.b[1]-p.a[1],den=dx*dx+dz*dz;
    const t=den ? Math.max(0,Math.min(1,((x-p.a[0])*dx+(z-p.a[1])*dz)/den)) : 0;
    if (Math.hypot(x-p.a[0]-t*dx,z-p.a[1]-t*dz)<radius+p.width/2) return {ok:false,reason:'path'};
  }
  for (const o of obstacles) if (x+radius>o.minX && x-radius<o.maxX && z+radius>o.minZ && z-radius<o.maxZ) return {ok:false,reason:'obstacle'};
  for (const o of occupied) if (Math.hypot(x-o.x,z-o.z)<radius+o.radius) return {ok:false,reason:'collision'};
  return {ok:true,height:ground.height};
}

// Catalog entries reference independently verified asset-library manifests.
export async function createWorldDressing({catalogURL,terrain,placements,paths=[],obstacles=[],seed=1,fetch:fetcher=globalThis.fetch}) {
  if (!terrain || typeof terrain.sample!=='function' || !Array.isArray(placements)) throw new Error('Terrain and placements required');
  const catalogAddress=new URL(catalogURL,globalThis.location?.href || import.meta.url);
  const response=await fetcher(catalogAddress.href); if (!response.ok) throw new Error(`Catalog request failed: ${response.status}`);
  const catalog=await response.json();
  if (catalog.schema_version!==1 || !Array.isArray(catalog.assets)) throw new Error('Invalid dressing catalog');
  const entries=new Map();
  for (const asset of catalog.assets) {
    if (!asset.id || entries.has(asset.id) || !asset.manifest || !Number.isFinite(asset.radius) || asset.radius<=0 || !Array.isArray(asset.anchor) || asset.anchor.length!==3 || !asset.anchor.every(Number.isFinite)) throw new Error('Invalid catalog asset');
    entries.set(asset.id,asset);
  }
  const library=createAssetLibrary({fetch:fetcher}); const group=new THREE.Group();group.name='World dressing';
  const occupied=[], accepted=[], rejected=[];let state=seed>>>0;
  const random=()=>{state=(Math.imul(state,1664525)+1013904223)>>>0;return state/4294967296;};
  try {
    const loaded=new Map();
    for (const placement of placements) {
      const entry=entries.get(placement.asset);if(!entry) throw new Error(`Unknown catalog asset: ${placement.asset}`);
      const scale=placement.scale ?? 1;if (!Number.isFinite(scale) || scale<=0) throw new Error('Invalid placement scale');
      const result=validatePlacement({x:placement.x,z:placement.z,radius:entry.radius*scale,terrain,paths,obstacles,occupied,maxSlope:placement.maxSlope??.15});
      if(!result.ok){rejected.push({...placement,reason:result.reason});continue;}
      if (!loaded.has(entry.id)) {
        const asset=await library.load(new URL(entry.manifest,catalogAddress).href);
        if(asset.manifest.asset_id!==entry.id) throw new Error(`Catalog asset ID mismatch: ${entry.id}`);
        loaded.set(entry.id,asset);
      }
      const asset=loaded.get(entry.id),instance=asset.instantiate();
      const angle=(placement.rotation ?? 0)+(random()-.5)*(placement.rotationJitter ?? .1);
      instance.scale.setScalar(scale);instance.rotation.y=angle;
      const anchor=new THREE.Vector3(...entry.anchor).multiplyScalar(scale).applyAxisAngle(new THREE.Vector3(0,1,0),angle);
      instance.position.set(placement.x-anchor.x,result.height-anchor.y,placement.z-anchor.z);
      instance.userData.story=placement.story || '';instance.userData.cluster=placement.cluster || '';
      group.add(instance);occupied.push({x:placement.x,z:placement.z,radius:entry.radius*scale});accepted.push({...placement,height:result.height});
    }
    const worn=accepted.filter(item=>item.wear);
    let wearGeometry,wearMaterial;
    if(worn.length){
      wearGeometry=new THREE.CircleGeometry(1,16);
      wearMaterial=new THREE.MeshStandardMaterial({color:0x5d4a34,roughness:1,transparent:true,opacity:.42,depthWrite:false,polygonOffset:true,polygonOffsetFactor:-1});
      const wear=new THREE.InstancedMesh(wearGeometry,wearMaterial,worn.length),transform=new THREE.Object3D();wear.name='Worn ground at working positions';
      worn.forEach((item,i)=>{transform.position.set(item.x,item.height+.015,item.z);transform.rotation.set(-Math.PI/2,0,0);transform.scale.set(.75,.52,1);transform.updateMatrix();wear.setMatrixAt(i,transform.matrix);});
      wear.instanceMatrix.needsUpdate=true;group.add(wear);
    }
    return {group,accepted,rejected,dispose(){group.removeFromParent();group.clear();wearGeometry?.dispose();wearMaterial?.dispose();library.dispose();}};
  } catch (error) {library.dispose();throw error;}
}
