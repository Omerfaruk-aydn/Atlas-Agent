import * as THREE from 'three';

function rng(seed){let s=seed>>>0;return ()=>{s=(Math.imul(s,1664525)+1013904223)>>>0;return s/4294967296;};}

export function forestLayout({seed=1,count=100,terrain,bounds={minX:-38,maxX:38,minZ:-35,maxZ:-13}}={}){
 if(!Number.isInteger(seed)||!Number.isInteger(count)||count<0||count>400||!terrain||typeof terrain.sample!=='function')throw new RangeError('Invalid forest options');
 const r=rng(seed),out=[];
 for(let i=0;i<count;i++){const x=bounds.minX+r()*(bounds.maxX-bounds.minX),z=bounds.minZ+r()*(bounds.maxZ-bounds.minZ),sample=terrain.sample(x,z);if(sample.height<=.05||sample.slope>.6)continue;
  out.push({x,z,y:sample.height,height:7+r()*5,width:4+r()*2.5,angle:r()*Math.PI*2,variant:Math.floor(r()*6)});}
 return out;
}

function leafGeometry(){
 const g=new THREE.BufferGeometry();
 // A slightly folded, pointed leaf with a central ridge.
 g.setAttribute('position',new THREE.Float32BufferAttribute([0,0,0, -.09,.12,0, 0,.14,.025, .09,.12,0, 0,.27,0],3));
 g.setIndex([0,1,2,0,2,3,1,4,2,2,4,3]);g.computeVertexNormals();return g;
}

// Each trunk, branch and leaf is actual 3D geometry, shared by instancing.
export function createForest({terrain,seed=1,count=100,frameTree=null}={}){
 const layout=forestLayout({terrain,seed,count}),random=rng(seed+318),group=new THREE.Group();group.name='Natural branched woodland';
 if(frameTree){const s=terrain.sample(frameTree.x,frameTree.z);if(!Number.isFinite(s.height)||s.height<=.02)throw new RangeError('Frame tree needs dry ground');layout.push({x:frameTree.x,z:frameTree.z,y:s.height,height:frameTree.height??11,width:frameTree.width??8,angle:frameTree.angle??0,variant:2,frame:true});}
 const branchGeometry=new THREE.CylinderGeometry(.56,1,1,6,1);branchGeometry.translate(0,.5,0);
 const barkPixels=new Uint8Array(64*64*4);for(let y=0;y<64;y++)for(let x=0;x<64;x++){const i=(y*64+x)*4,grain=(Math.sin(x*1.8+Math.sin(y*.13))*0.5+0.5)*23+random()*10;barkPixels[i]=42+grain;barkPixels[i+1]=38+grain;barkPixels[i+2]=29+grain*.7;barkPixels[i+3]=255;}
 const barkMap=new THREE.DataTexture(barkPixels,64,64,THREE.RGBAFormat);barkMap.colorSpace=THREE.SRGBColorSpace;barkMap.needsUpdate=true;
 const leaf=leafGeometry(),bark=new THREE.MeshStandardMaterial({map:barkMap,roughness:1}),foliage=new THREE.MeshStandardMaterial({color:0xffffff,roughness:1,side:THREE.DoubleSide});
 const branchLimit=layout.length*58+8,leafLimit=layout.length*1296+288,branches=new THREE.InstancedMesh(branchGeometry,bark,branchLimit),leaves=new THREE.InstancedMesh(leaf,foliage,leafLimit);
 branches.name='Irregular trunks and branches';leaves.name='Individual woodland leaves';const transform=new THREE.Object3D(),up=new THREE.Vector3(0,1,0),color=new THREE.Color();let bi=0,li=0;
 function segment(start,end,radius){const dir=end.clone().sub(start);transform.position.copy(start);transform.quaternion.setFromUnitVectors(up,dir.clone().normalize());transform.scale.set(radius,dir.length(),radius);transform.updateMatrix();branches.setMatrixAt(bi++,transform.matrix);}
 function cluster(at,size){for(let j=0;j<48;j++){const angle=random()*Math.PI*2,r=Math.sqrt(random())*size,offset=new THREE.Vector3(Math.cos(angle)*r,(random()-.5)*size*.9,Math.sin(angle)*r);transform.position.copy(at).add(offset);transform.rotation.set((random()-.5)*2,random()*Math.PI*2,(random()-.5)*2);const scale=.65+random()*.55;transform.scale.setScalar(scale);transform.updateMatrix();leaves.setMatrixAt(li,transform.matrix);const autumn=random()<.09;color.setRGB(autumn?.28+random()*.15:.08+random()*.10,autumn?.25+random()*.1:.15+random()*.12,autumn?.08:.055+random()*.06);leaves.setColorAt(li++,color);}}
 for(const tree of layout){
  const origin=new THREE.Vector3(tree.x,tree.y,tree.z),height=tree.height,tilt=new THREE.Vector3((random()-.5)*.5,0,(random()-.5)*.5),trunkTop=origin.clone().add(new THREE.Vector3(tilt.x,height*.82,tilt.z));
  const middle=origin.clone().lerp(trunkTop,.5).add(new THREE.Vector3((random()-.5)*.18,0,(random()-.5)*.18));segment(origin,middle,height*.037);segment(middle,trunkTop,height*.023);
  cluster(trunkTop,.72);cluster(trunkTop.clone().add(new THREE.Vector3(.35,.2,-.2)),.55);
  if(random()<.4)cluster(origin.clone().add(new THREE.Vector3(.55,.35,-.25)),.7);
  for(let b=0;b<12;b++){
   const a=tree.angle+b*2.399963+(random()-.5)*.4,h=.38+b*.037,start=origin.clone().lerp(trunkTop,h),length=tree.width*(.26+random()*.2)*(1-(b/12)*.35);
   const end=start.clone().add(new THREE.Vector3(Math.cos(a)*length,height*(.12+random()*.1),Math.sin(a)*length));segment(start,end,height*.008*(1-b/18));
   for(let j=0;j<2;j++){const p=start.clone().lerp(end,.62+j*.27),a2=a+(j?1:-1)*(.35+random()*.6),tip=p.clone().add(new THREE.Vector3(Math.cos(a2)*length*.35,height*(.03+random()*.05),Math.sin(a2)*length*.35));segment(p,tip,height*.0035);cluster(tip,.6+random()*.25);}
  }
  if(tree.frame){const start=origin.clone().add(new THREE.Vector3(0,height*.72,0)),end=start.clone().add(new THREE.Vector3(tree.width*.70,height*.08,-1.5));segment(start,end,height*.025);for(let j=0;j<6;j++){const p=start.clone().lerp(end,.25+j*.13),tip=p.clone().add(new THREE.Vector3(.35,.25,(j%2?1:-1)*.65));segment(p,tip,height*.004);cluster(tip,.7);}}
 }
 branches.count=bi;leaves.count=li;branches.instanceMatrix.needsUpdate=leaves.instanceMatrix.needsUpdate=true;if(leaves.instanceColor)leaves.instanceColor.needsUpdate=true;branches.computeBoundingSphere();leaves.computeBoundingSphere();branches.castShadow=branches.receiveShadow=true;leaves.castShadow=leaves.receiveShadow=true;group.add(branches,leaves);
 let disposed=false;return {group,layout,stats:{trees:layout.length,branches:bi,leaves:li,triangles:bi*branchGeometry.index.count/3+li*4,drawCalls:2},dispose(){if(disposed)return;disposed=true;group.removeFromParent();branchGeometry.dispose();leaf.dispose();barkMap.dispose();bark.dispose();foliage.dispose();}};
}
