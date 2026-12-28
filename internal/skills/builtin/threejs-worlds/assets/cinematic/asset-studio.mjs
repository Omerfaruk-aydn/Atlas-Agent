import * as THREE from 'three';
import { createAssetLibrary } from './asset-library.mjs';

const params=new URLSearchParams(location.search), path=params.get('manifest') || './assets/water-wheel/manifest.json';
const library=createAssetLibrary();
try {
  const asset=await library.load(path), {manifest}=asset, size=new THREE.Vector3().subVectors(new THREE.Vector3(...manifest.bounds.max),new THREE.Vector3(...manifest.bounds.min));
  const center=new THREE.Vector3().addVectors(new THREE.Vector3(...manifest.bounds.min),new THREE.Vector3(...manifest.bounds.max)).multiplyScalar(.5), span=Math.max(size.x,size.y,size.z);
  const scene=new THREE.Scene();scene.background=new THREE.Color(0xc5c7c8);
  const renderer=new THREE.WebGLRenderer({canvas:document.querySelector('#scene'),antialias:true});renderer.setPixelRatio(Math.min(devicePixelRatio,2));renderer.shadowMap.enabled=true;renderer.shadowMap.type=THREE.PCFSoftShadowMap;renderer.outputColorSpace=THREE.SRGBColorSpace;renderer.toneMapping=THREE.ACESFilmicToneMapping;renderer.toneMappingExposure=1.2;
  const camera=new THREE.PerspectiveCamera(32,1,.01,span*100);camera.position.copy(center).add(new THREE.Vector3(.7,.48,1).normalize().multiplyScalar(span*3.1));camera.lookAt(center);
  scene.add(new THREE.HemisphereLight(0xffffff,0x8d9193,2));
  function light(position,intensity,shadow=false){const l=new THREE.DirectionalLight(0xffffff,intensity);l.position.copy(center).add(position.clone().multiplyScalar(span));scene.add(l);l.target.position.copy(center);scene.add(l.target);if(shadow){l.castShadow=true;l.shadow.mapSize.set(2048,2048);Object.assign(l.shadow.camera,{left:-span*2,right:span*2,top:span*2,bottom:-span*2,near:.1,far:span*15});l.shadow.bias=-.0002;l.shadow.normalBias=.015;l.shadow.radius=4;}return l;}
  light(new THREE.Vector3(1.5,3,4),3.2,true);light(new THREE.Vector3(-3,1,3),1.5);light(new THREE.Vector3(-1,3,-3),1.4);
  const floor=new THREE.Mesh(new THREE.PlaneGeometry(span*30,span*30),new THREE.MeshStandardMaterial({color:0xb4b7b7,roughness:1}));floor.rotation.x=-Math.PI/2;floor.position.y=manifest.bounds.min[1]-.015*span;floor.receiveShadow=true;scene.add(floor);
  const model=asset.instantiate();model.autoUpdate=false;scene.add(model);
  const select=document.querySelector('#lod');manifest.lods.forEach((entry,i)=>{const option=document.createElement('option');option.value=i;option.textContent=`${i} · ${entry.triangles.toLocaleString()} triangles`;select.append(option);});
  const requested=Number(params.get('lod') || 0);if(!Number.isInteger(requested)||requested<0||requested>=manifest.lods.length)throw new Error('Invalid LOD');select.value=requested;
  function render(){renderer.setSize(innerWidth,innerHeight,false);camera.aspect=innerWidth/innerHeight;camera.updateProjectionMatrix();const level=Number(select.value);model.levels.forEach((item,i)=>item.object.visible=i===level);document.querySelector('#info').textContent=`${manifest.asset_id} · ${size.toArray().map(n=>n.toFixed(2)).join(' × ')} m`;renderer.render(scene,camera);}
  select.addEventListener('change',render);addEventListener('resize',render);addEventListener('pagehide',()=>{library.dispose();floor.geometry.dispose();floor.material.dispose();renderer.dispose();},{once:true});render();window.__assetStudio={manifest,model,render};
} catch(error) { library.dispose();document.querySelector('#error').textContent=error.message;throw error; }
