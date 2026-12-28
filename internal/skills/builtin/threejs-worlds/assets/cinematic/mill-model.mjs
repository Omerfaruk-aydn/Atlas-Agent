import * as THREE from 'three';
import { mergeGeometries } from 'three/addons/utils/BufferGeometryUtils.js';

// Mill: 6.4 × 5.2 m; eaves 4.6 m, ridge 6.6 m, wheel diameter 4 m.
export function createMill({ stone, wood, roof, metal, glass, interior, wheelAsset }) {
  const group=new THREE.Group(); group.name='river mill';
  function box(w,h,d,m,x,y,z,name) { const o=new THREE.Mesh(new THREE.BoxGeometry(w,h,d),m); o.position.set(x,y,z); o.name=name; o.castShadow=o.receiveShadow=true; group.add(o); return o; }
  function wall(width,height,holes,z) {
    const s=new THREE.Shape(); s.moveTo(-width/2,0); s.lineTo(width/2,0); s.lineTo(width/2,height); s.lineTo(-width/2,height); s.closePath();
    for(const [x,y,w,h] of holes) { const p=new THREE.Path(); p.moveTo(x-w/2,y);p.lineTo(x-w/2,y+h);p.lineTo(x+w/2,y+h);p.lineTo(x+w/2,y);p.closePath();s.holes.push(p); }
    const mesh=new THREE.Mesh(new THREE.ExtrudeGeometry(s,{depth:.35,bevelEnabled:false,curveSegments:6}),stone);mesh.position.z=z;mesh.castShadow=mesh.receiveShadow=true;group.add(mesh);return mesh;
  }
  const holes=[[-1.55,2.05,.9,1.15],[.05,2.05,.9,1.15],[1.7,2.05,.9,1.15],[2.25,0,.85,1.65]];
  wall(6.4,4.5,holes,2.45); wall(6.4,4.5,[],-2.8);
  const sideHole=[[.1,2,.9,1.1]];
  for(const x of [-3.2,2.85]) {const side=wall(5.25,4.5,sideHole,0);side.rotation.y=Math.PI/2;side.position.x=x;}
  const sideGlow=box(.04,1.1,.9,interior,2.7,2.55,-.1,'side recessed window');sideGlow.castShadow=false;
  for(const z of [-.55,-.1,.35]) box(.1,1.24,.06,wood,3.24,2.55,z,'side window frame');
  for(const y of [2,2.55,3.1]) box(.1,.06,1.0,wood,3.24,y,-.1,'side window sill');
  // The inset emissive planes sit behind actual wall openings and mullions.
  for(const [x,y,w,h] of holes.slice(0,3)) {
    box(w,h,.04,interior,x,y+h/2,2.28,'warm recessed window');
    const pane=box(w,h,.03,glass,x,y+h/2,2.40,'window glass'); pane.castShadow=false;
    for(const dx of [-w/2,0,w/2]) box(.065,h+.16,.1,wood,x+dx,y+h/2,2.82,'window jamb');
    for(const dy of [0,h*.52,h]) box(w+.12,.065,.1,wood,x,y+dy,2.82,'window crosspiece');
  }
  box(.8,1.6,.12,wood,2.25,.8,2.5,'plank door');
  for(let i=0;i<4;i++) box(.025,1.5,.04,metal,1.95+i*.2,.8,2.58,'door seam');
  const canopy=box(1.3,.13,.8,roof,2.25,1.85,3.13,'door rain canopy');canopy.rotation.x=.22;
  for(const x of [1.75,2.75]) {const brace=box(.08,.65,.08,wood,x,1.48,3.05,'canopy brace');brace.rotation.x=-.55;}
  const gable=new THREE.Shape();gable.moveTo(-3.2,4.5);gable.lineTo(3.2,4.5);gable.lineTo(0,6.6);gable.closePath();
  for(const z of [-2.8,2.45]) {const o=new THREE.Mesh(new THREE.ExtrudeGeometry(gable,{depth:.35,bevelEnabled:false}),stone);o.position.z=z;o.castShadow=o.receiveShadow=true;group.add(o);}
  // Each sloped panel is solid and the rows of overlapped tiles are instanced.
  const rise=2.1, run=3.5, length=Math.hypot(run,rise), angle=Math.atan2(rise,run);
  for(const side of [-1,1]) {
    const panel=box(length,.15,5.8,wood,side*run/2,5.55,0,'roof substrate'); panel.rotation.z=-side*angle;
    const tiles=new THREE.InstancedMesh(new THREE.BoxGeometry(.48,.07,.34),roof,11*17), o=new THREE.Object3D();let n=0;
    for(let row=0;row<11;row++) for(let col=0;col<17;col++){const t=(row+.5)/11;o.position.set(side*run*t,6.6-rise*t+.09,-2.7+col*.32+(row%2)*.15);o.rotation.z=-side*angle;o.updateMatrix();tiles.setMatrixAt(n++,o.matrix);}
    tiles.instanceMatrix.needsUpdate=true;tiles.castShadow=tiles.receiveShadow=true;tiles.name='overlapped roof tiles';group.add(tiles);
  }
  box(.68,2.3,.7,stone,1.55,6.05,-1.1,'chimney');box(.88,.16,.9,stone,1.55,7.22,-1.1,'chimney cap');
  // A gabled dormer and side casement interrupt the roof and wall silhouettes.
  box(1.15,.85,.7,wood,-.8,5.15,1.9,'dormer cheeks');
  box(.72,.55,.035,interior,-.8,5.18,2.28,'dormer recess');
  for(const x of [-1.18,-.8,-.42]) box(.05,.65,.06,wood,x,5.18,2.34,'dormer mullion');
  for(const side of [-1,1]) {const panel=box(.83,.09,.9,roof,-.8+side*.35,5.66,1.9,'dormer tile roof');panel.rotation.z=-side*.55;}
  for(const y of [.25,3.95]) box(6.45,.15,.15,wood,0,y,2.84,'weathered facade beam');
  // Merge static architecture with identical material and geometry attributes.
  const batches = new Map();
  for (const object of [...group.children]) {
    if (!object.isMesh || object.isInstancedMesh || Array.isArray(object.material)) continue;
    const geometry=object.geometry;const key=Object.keys(geometry.attributes).sort().join(',')+'|'+(geometry.index?'indexed':'plain');
    let byMaterial=batches.get(object.material);if(!byMaterial){byMaterial=new Map();batches.set(object.material,byMaterial);}
    if(!byMaterial.has(key))byMaterial.set(key,[]);byMaterial.get(key).push(object);
  }
  for(const [material,byMaterial] of batches) for(const objects of byMaterial.values()) {
    if(objects.length<2)continue;
    const geometries=objects.map(o=>{o.updateMatrix();return o.geometry.clone().applyMatrix4(o.matrix);});
    const merged=mergeGeometries(geometries);for(const g of geometries)g.dispose();if(!merged)continue;
    for(const object of objects){group.remove(object);object.geometry.dispose();}
    const mesh=new THREE.Mesh(merged,material);mesh.name='merged mill architecture';mesh.castShadow=mesh.receiveShadow=true;group.add(mesh);
  }
  // Wheel lies in the facade plane; both rings, axle, spokes and paddles turn together.
  const wheel=new THREE.Group();wheel.position.set(-4.05,1.85,2.95);wheel.name='driven water wheel';group.add(wheel);
  if (wheelAsset) { wheel.add(wheelAsset); } else {
  for(const z of [-.22,.22]) {const rim=new THREE.Mesh(new THREE.TorusGeometry(1.8,.1,8,48),wood);rim.position.z=z;wheel.add(rim);}
  const spokes=new THREE.InstancedMesh(new THREE.BoxGeometry(.12,1.7,.12),wood,12), paddles=new THREE.InstancedMesh(new THREE.BoxGeometry(.34,.18,.62),wood,12), transform=new THREE.Object3D();
  for(let i=0;i<12;i++) {const a=i*Math.PI/6;transform.position.set(Math.sin(a)*.85,Math.cos(a)*.85,0);transform.rotation.z=-a;transform.updateMatrix();spokes.setMatrixAt(i,transform.matrix);
    transform.position.set(Math.sin(a)*1.78,Math.cos(a)*1.78,0);transform.updateMatrix();paddles.setMatrixAt(i,transform.matrix);}
  spokes.instanceMatrix.needsUpdate=paddles.instanceMatrix.needsUpdate=true; wheel.add(spokes,paddles);
  const hub=new THREE.Mesh(new THREE.CylinderGeometry(.27,.27,.9,16),metal);hub.rotation.x=Math.PI/2;wheel.add(hub);
  const axle=new THREE.Mesh(new THREE.CylinderGeometry(.13,.13,1.5,12),wood);axle.rotation.x=Math.PI/2;wheel.add(axle);
  }
  return {group,wheel,update(t){wheel.rotation.z=-t*.45;}};
}
