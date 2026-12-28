// Seeded ground cover; all positions are in terrain metres.
export function createGroundCover(THREE, { terrain, seed = 73, bounds = { minX: -18, maxX: 18, minZ: -22, maxZ: 22 }, riverWidth = 4, building = null, exclusions = [], quality = 'medium', includeRocks = true } = {}) {
  const budgets = { low: [2400, 120, 60], medium: [8000, 350, 110], high: [16000, 900, 180] };
  if (!THREE || !terrain || typeof terrain.sample !== 'function' || typeof terrain.riverAt !== 'function' || !Number.isInteger(seed) || !Object.hasOwn(budgets, quality) || !Number.isFinite(riverWidth) || riverWidth <= 0) throw new RangeError('Invalid ground cover options');
  const validRect = r => r && [r.minX, r.maxX, r.minZ, r.maxZ].every(Number.isFinite) && r.minX < r.maxX && r.minZ < r.maxZ;
  if (!validRect(bounds) || (building && !validRect(building)) || !Array.isArray(exclusions) || exclusions.some(rect => !validRect(rect))) throw new RangeError('Invalid ground cover bounds');
  let state = seed >>> 0;
  function random() { state = (Math.imul(state, 1664525) + 1013904223) >>> 0; return state / 4294967296; }
  const group = new THREE.Group(); group.name = 'natural ground cover';
  const owned = [], dummy = new THREE.Object3D(), up = new THREE.Vector3(0, 1, 0), normal = new THREE.Vector3(), color = new THREE.Color();
  function allowed(x, z, margin = 0) { return [building, ...exclusions].filter(Boolean).every(rect => x < rect.minX - margin || x > rect.maxX + margin || z < rect.minZ - margin || z > rect.maxZ + margin); }
  function ground(x, z) { try { return terrain.sample(x, z); } catch (error) { if (error instanceof RangeError) return null; throw error; } }
  // Uneven, bent ribbons form a full tuft from multiple viewing angles.
  const verts = [], indices = [];
  for (let blade = 0; blade < 7; blade++) {
    const angle = blade * 2.399963, ca = Math.cos(angle), sa = Math.sin(angle), bend = 0.09 + (blade % 4) * 0.024, start = verts.length / 3;
    for (let row = 0; row <= 3; row++) {
      const t = row / 3, half = 0.028 * (1 - t) + 0.001, x = ca * bend * t * t, z = sa * bend * t * t;
      for (const side of [-1, 1]) verts.push(x - sa * half * side, t * (0.24 + (blade % 5) * 0.045), z + ca * half * side);
    }
    for (let row = 0; row < 3; row++) { const a = start + row * 2; indices.push(a, a + 1, a + 2, a + 1, a + 3, a + 2); }
  }
  const tuft = new THREE.BufferGeometry(); tuft.setAttribute('position', new THREE.Float32BufferAttribute(verts, 3)); tuft.setIndex(indices); tuft.computeVertexNormals(); owned.push(tuft);
  const grassMat = new THREE.MeshStandardMaterial({ color: 0xffffff, roughness: 1, side: THREE.DoubleSide }); owned.push(grassMat);
  const flowerGeometry = new THREE.IcosahedronGeometry(0.045, 1), flowerMat = new THREE.MeshStandardMaterial({ color: 0xffffff, roughness: 0.85 }); owned.push(flowerGeometry, flowerMat);
  const stemGeometry = new THREE.CylinderGeometry(0.007, 0.01, 0.32, 5); stemGeometry.translate(0, 0.16, 0);
  const stemMat = new THREE.MeshStandardMaterial({ color: 0x526a32, roughness: 1 }); owned.push(stemGeometry, stemMat);
  const rockGeometry = new THREE.SphereGeometry(1, 12, 8), rockPosition = rockGeometry.getAttribute('position');
  for (let i = 0; i < rockPosition.count; i++) { const x = rockPosition.getX(i), y = rockPosition.getY(i), z = rockPosition.getZ(i), factor = 0.9 + 0.1 * Math.sin(x * 4.3 + y * 2.1 + z * 5.7); rockPosition.setXYZ(i, x * factor, y * factor, z * factor); }
  rockGeometry.computeVertexNormals(); owned.push(rockGeometry);
  const rockMat = new THREE.MeshStandardMaterial({ color: 0xffffff, roughness: 0.95 }); owned.push(rockMat);
  const [grassCount, flowerCount, rockCount] = budgets[quality];
  const grasses = new THREE.InstancedMesh(tuft, grassMat, grassCount), flowers = new THREE.InstancedMesh(flowerGeometry, flowerMat, flowerCount), rocks = new THREE.InstancedMesh(rockGeometry, rockMat, rockCount);
  grasses.name = 'curved grass tufts'; flowers.name = 'wildflowers'; rocks.name = 'riverbank rocks';
  const placements = { grass: [], flowers: [], rocks: [] };
  function place(mesh, kind, wanted, draw) {
    let placed = 0;
    for (let tries = 0; placed < wanted && tries < wanted * 25; tries++) {
      const p = draw(), x = p.x, z = p.z;
      if (x < bounds.minX || x > bounds.maxX || z < bounds.minZ || z > bounds.maxZ || !allowed(x, z, 0.3)) continue;
      const distance = Math.abs(x - terrain.riverAt(z));
      if (kind !== 'rocks' && distance < riverWidth * 0.62) continue;
      if (kind === 'rocks' && (distance < riverWidth * 0.53 || distance > riverWidth * 1.3)) continue;
      const s = ground(x, z); if (!s || s.height < 0.015 || s.slope > 0.45) continue;
      normal.fromArray(s.normal).normalize(); dummy.position.set(x, s.height - (kind === 'rocks' ? 0.07 : 0.015), z);
      dummy.quaternion.setFromUnitVectors(up, normal);
      const spin = new THREE.Quaternion().setFromAxisAngle(up, random() * Math.PI * 2); dummy.quaternion.multiply(spin);
      if (kind === 'grass') { const scale = 0.55 + random() * 0.72; dummy.scale.set(scale, scale * (0.5 + random() * 0.55), scale); const dry=random()<.25; color.setRGB(dry?.30+random()*.10:.12+random()*.10, dry?.25+random()*.09:.22+random()*.12, dry?.10:.06+random()*.06); }
      else if (kind === 'flowers') { const h = 0.14 + random() * 0.2; dummy.position.y += h; const scale = 0.45 + random() * 0.65; dummy.scale.setScalar(scale); const warm = random() > 0.5; color.setRGB(warm ? 0.9 : 0.67, warm ? 0.75 : 0.63, warm ? 0.4 : 0.78); }
      else { const scale = 0.12 + Math.pow(random(), 2) * 0.46; dummy.scale.set(scale * (0.8 + random() * 0.5), scale * (0.45 + random() * 0.25), scale * (0.8 + random() * 0.6)); const c = 0.25 + random() * 0.24; color.setRGB(c, c * 1.03, c * 0.96); }
      dummy.updateMatrix(); mesh.setMatrixAt(placed, dummy.matrix); mesh.setColorAt(placed, color); placements[kind].push({ x, z, height: s.height }); placed++;
    }
    mesh.count = placed; mesh.instanceMatrix.needsUpdate = true; if (mesh.instanceColor) mesh.instanceColor.needsUpdate = true; mesh.computeBoundingSphere(); mesh.receiveShadow = true; mesh.castShadow = kind === 'rocks'; group.add(mesh);
    return placed;
  }
  const uniform = () => ({ x: bounds.minX + random() * (bounds.maxX - bounds.minX), z: bounds.minZ + random() * (bounds.maxZ - bounds.minZ) });
  const bank = () => { const z = bounds.minZ + random() * (bounds.maxZ - bounds.minZ), side = random() < 0.5 ? -1 : 1; return { x: terrain.riverAt(z) + side * riverWidth * (0.55 + random() * 0.7), z }; };
  const islands = Array.from({ length: 20 }, uniform);
  const clumped = () => {
    if (random() < 0.35) return uniform();
    const centre = islands[Math.floor(random() * islands.length)], angle = random() * Math.PI * 2, radius = Math.sqrt(random()) * 2.2;
    return { x: centre.x + Math.cos(angle) * radius, z: centre.z + Math.sin(angle) * radius };
  };
  const stats = { grass: place(grasses, 'grass', grassCount, clumped), flowers: place(flowers, 'flowers', flowerCount, clumped), rocks: includeRocks ? place(rocks, 'rocks', rockCount, bank) : 0, placements };
  const stems = new THREE.InstancedMesh(stemGeometry, stemMat, stats.flowers); stems.name = 'wildflower stems';
  const matrixForStem = new THREE.Matrix4();
  for (let i = 0; i < stats.flowers; i++) {
    flowers.getMatrixAt(i, matrixForStem); matrixForStem.decompose(dummy.position, dummy.quaternion, dummy.scale);
    const height = dummy.position.y - stats.placements.flowers[i].height;
    dummy.position.y = stats.placements.flowers[i].height - 0.01; dummy.scale.set(1, height / 0.32, 1);
    dummy.updateMatrix(); stems.setMatrixAt(i, dummy.matrix);
  }
  stems.instanceMatrix.needsUpdate = true; stems.computeBoundingSphere(); group.add(stems);
  // Paired leaflets form arching fronds; roots are sampled at the bank.
  const fernVertices=[];
  for(let f=0;f<9;f++){
    const a=f*Math.PI*2/9,dx=Math.cos(a),dz=Math.sin(a);
    for(let j=1;j<9;j++){
      const t=j/10,reach=t*.58,y=.08+Math.sin(t*Math.PI*.82)*.38,span=.12*Math.sin(Math.PI*t);
      for(const side of [-1,1]){
        const x=dx*reach,z=dz*reach;fernVertices.push(x,y,z,x+(-dz)*span*side,y+.025,z+dx*span*side,dx*(reach+.085),y+.025,dz*(reach+.085));
      }
    }
  }
  const fernGeometry=new THREE.BufferGeometry();fernGeometry.setAttribute('position',new THREE.Float32BufferAttribute(fernVertices,3));fernGeometry.computeVertexNormals();
  const fernMaterial=new THREE.MeshBasicMaterial({color:0xffffff,side:THREE.DoubleSide});owned.push(fernGeometry,fernMaterial);
  const fernCount=quality==='high'?150:quality==='medium'?100:60,ferns=new THREE.InstancedMesh(fernGeometry,fernMaterial,fernCount);ferns.name='riverbank ferns';let fp=0;stats.fernPositions=[];
  for(let i=0;i<fernCount*15&&fp<fernCount;i++){
    const z=bounds.minZ+random()*(bounds.maxZ-bounds.minZ),side=random()<.5?-1:1,centre=terrain.riverAt(z);let lo=0,hi=riverWidth*2.4;
    for(let n=0;n<12;n++){const mid=(lo+hi)/2,s=ground(centre+side*mid,z);if(!s||s.height<.05)lo=mid;else hi=mid;}
    const x=centre+side*(hi+.15+random()*1.8),s=ground(x,z);if(!s||s.height<.05||s.slope>.5||!allowed(x,z,.4)||x<bounds.minX||x>bounds.maxX)continue;
    dummy.position.set(x,s.height-.015,z);dummy.rotation.set(0,random()*Math.PI*2,0);const scale=.55+random()*.5;dummy.scale.setScalar(scale);dummy.updateMatrix();ferns.setMatrixAt(fp,dummy.matrix);color.setRGB(.07+random()*.06,.20+random()*.11,.05+random()*.05);ferns.setColorAt(fp,color);stats.fernPositions.push({x,z,height:s.height});fp++;
  }
  ferns.count=fp;ferns.instanceMatrix.needsUpdate=true;if(ferns.instanceColor)ferns.instanceColor.needsUpdate=true;ferns.computeBoundingSphere();group.add(ferns);stats.ferns=fp;
  let disposed = false;
  return { group, stats, dispose() { if (disposed) return; disposed = true; group.removeFromParent(); for (const item of owned) item.dispose(); } };
}
