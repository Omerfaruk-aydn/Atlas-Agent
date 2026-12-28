import * as THREE from 'three';

// Geometry is in metres: X runs along the quay, Y is up and +Z is the front.
export function createStationArchitecture({ seed = 1, arches = 3, span = 3, pier = 0.7, depth = 1.2, springHeight = 2.4, upperHeight = 2.8, materials = {} } = {}) {
  if (!Number.isInteger(arches) || arches < 1 || arches > 12 || !Number.isFinite(seed) || ![span, pier, depth, springHeight, upperHeight].every(v => Number.isFinite(v) && v >= 0.3 && v <= 30)) throw new RangeError('Invalid station dimensions');
  const group = new THREE.Group(); group.name = 'stone ferry station';
  const owned = new Set();
  const makeMaterial = (key, options) => {
    if (materials[key]) return materials[key];
    const material = new THREE.MeshStandardMaterial(options); owned.add(material); return material;
  };
  const stone = makeMaterial('stone', { color: 0x899091, roughness: 0.91 });
  const trim = makeMaterial('trim', { color: 0xb2a99b, roughness: 0.85 });
  const frame = makeMaterial('frame', { color: 0x40362e, roughness: 0.65 });
  const glass = makeMaterial('glass', { color: 0xb2c6c6, roughness: 0.2, metalness: 0.05, transparent: true, opacity: 0.32, depthWrite: false });
  const interior = makeMaterial('interior', { color: 0xc99350, emissive: 0xffa64a, emissiveIntensity: 0.8, roughness: 0.8 });
  const roofMaterial = makeMaterial('roof', { color: 0x303a3c, roughness: 0.72, metalness: 0.45 });
  const mortar = makeMaterial('mortar', { color: 0x666a66, roughness: 1 });
  const curtain = makeMaterial('curtain', { color: 0x997d59, roughness: 1, side: THREE.DoubleSide });
  let random = seed >>> 0;
  function next() { random = (Math.imul(random, 1664525) + 1013904223) >>> 0; return random / 4294967296; }
  function geometry(shape, d) { const result = new THREE.ExtrudeGeometry(shape, { depth: d, bevelEnabled: false, curveSegments: 16 }); owned.add(result); return result; }
  const boxBatches = new Map();
  function box(w, h, d, material, x, y, z, name) {
    const id = `${w}:${h}:${d}:${material.uuid}:${name}`;
    let batch = boxBatches.get(id);
    if (!batch) { batch = { w, h, d, material, name, positions: [] }; boxBatches.set(id, batch); }
    batch.positions.push([x, y, z]);
  }
  const radius = span / 2, pitch = span + pier, totalWidth = arches * span + (arches + 1) * pier;
  const band = Math.min(pier * 0.62, radius * 0.3), crown = springHeight + radius + band;
  const upperFloor = crown + 0.18, top = upperFloor + upperHeight;
  const front = depth / 2;

  // Each wedge has a separate mortar joint, including an identifiable key.
  const count = 13, gap = 0.018, angle = Math.PI / count;
  const shape = new THREE.Shape();
  const wedge = [[radius, -angle / 2 + gap / 2], [radius + band, -angle / 2 + gap / 2], [radius + band, angle / 2 - gap / 2], [radius, angle / 2 - gap / 2]];
  wedge.forEach(([r, a], i) => { const x = r * Math.cos(a), y = r * Math.sin(a); if (i) shape.lineTo(x, y); else shape.moveTo(x, y); }); shape.closePath();
  const wedgeGeometry = geometry(shape, depth);
  const voussoirs = new THREE.InstancedMesh(wedgeGeometry, stone, arches * (count - 1));
  voussoirs.name = 'jointed voussoirs and keystones'; voussoirs.castShadow = voussoirs.receiveShadow = true;
  const matrix = new THREE.Matrix4(), position = new THREE.Vector3(), rotation = new THREE.Quaternion(), scale = new THREE.Vector3(1, 1, 1), axis = new THREE.Vector3(0, 0, 1), color = new THREE.Color();
  for (let arch = 0; arch < arches; arch++) {
    const cx = (arch - (arches - 1) / 2) * pitch;
    // Recessed mortar closes the joints while leaving the entire arch void open.
    const backing = new THREE.Shape();
    backing.moveTo(radius, 0);
    for (let j = 1; j <= 48; j++) { const a = j * Math.PI / 48; backing.lineTo(radius * Math.cos(a), radius * Math.sin(a)); }
    for (let j = 48; j >= 0; j--) { const a = j * Math.PI / 48; backing.lineTo((radius + band) * Math.cos(a), (radius + band) * Math.sin(a)); }
    backing.closePath();
    const mortarMesh = new THREE.Mesh(geometry(backing, depth - Math.min(depth * 0.2, 0.08)), mortar);
    mortarMesh.position.set(cx, springHeight, -front + Math.min(depth * 0.1, 0.04)); mortarMesh.name = 'recessed arch mortar'; group.add(mortarMesh);
    for (let j = 0; j < count; j++) {
      const theta = (j + 0.5) * angle;
      if (j === Math.floor(count / 2)) {
        const key = new THREE.Mesh(wedgeGeometry, trim); key.position.set(cx, springHeight, -front); key.rotation.z = theta;
        key.name = 'keystone'; key.castShadow = key.receiveShadow = true; group.add(key); continue;
      }
      position.set(cx, springHeight, -front); rotation.setFromAxisAngle(axis, theta);
      matrix.compose(position, rotation, scale); const index = arch * (count - 1) + j - (j > count / 2 ? 1 : 0);
      voussoirs.setMatrixAt(index, matrix); const shade = 0.88 + next() * 0.2; color.setRGB(shade, shade, shade); voussoirs.setColorAt(index, color);
    }
    // Spandrels stop above the arch ring; the opening remains empty.
    const sp = new THREE.Shape(); sp.moveTo(-radius - band, radius + band); sp.lineTo(radius + band, radius + band);
    for (let j = 0; j <= 32; j++) { const a = j * Math.PI / 32; sp.lineTo(Math.cos(a) * (radius + band), Math.sin(a) * (radius + band)); }
    sp.closePath(); const m = new THREE.Mesh(geometry(sp, depth), stone); m.position.set(cx, springHeight, -front); m.name = 'arch spandrel'; m.castShadow = m.receiveShadow = true; group.add(m);
  }
  voussoirs.instanceMatrix.needsUpdate = true; if (voussoirs.instanceColor) voussoirs.instanceColor.needsUpdate = true; voussoirs.computeBoundingSphere(); group.add(voussoirs);
  // Quoin blocks have narrow mortar joints and stable seeded tone variation.
  const courses = Math.max(3, Math.ceil(springHeight / 0.38));
  const courseHeight = springHeight / courses;
  const blockGeometry = new THREE.BoxGeometry(pier, courseHeight - 0.012, depth); owned.add(blockGeometry);
  const blocks = new THREE.InstancedMesh(blockGeometry, stone, (arches + 1) * courses); blocks.name = 'masonry pier courses'; blocks.castShadow = blocks.receiveShadow = true;
  for (let p = 0; p <= arches; p++) for (let c = 0; c < courses; c++) {
    const idx = p * courses + c; position.set(-totalWidth / 2 + pier / 2 + p * pitch, (c + 0.5) * courseHeight, 0);
    matrix.compose(position, new THREE.Quaternion(), scale); blocks.setMatrixAt(idx, matrix);
    const shade = 0.87 + next() * 0.2; color.setRGB(shade, shade, shade); blocks.setColorAt(idx, color);
  }
  blocks.instanceMatrix.needsUpdate = true; if (blocks.instanceColor) blocks.instanceColor.needsUpdate = true; blocks.computeBoundingSphere(); group.add(blocks);
  box(totalWidth, 0.16, depth + 0.18, trim, 0, upperFloor - 0.08, 0, 'floor cornice');

  // Recessed panes sit in real wall openings, with frames ahead of the glass.
  const bay = totalWidth / arches, openingWidth = Math.min(span * 0.67, bay - 0.45), openingHeight = upperHeight * 0.62;
  const sillY = upperFloor + upperHeight * 0.2, headY = sillY + openingHeight;
  const trimWidth = Math.min(0.12, openingWidth / 8), paneZ = front - Math.min(0.24, depth * 0.25);
  for (let i = 0; i < arches; i++) {
    const cx = (i - (arches - 1) / 2) * bay;
    const side = (bay - openingWidth) / 2;
    for (const sign of [-1, 1]) box(side, upperHeight, depth, stone, cx + sign * (openingWidth / 2 + side / 2), upperFloor + upperHeight / 2, 0, 'window masonry pier');
    box(openingWidth, sillY - upperFloor, depth, stone, cx, (sillY + upperFloor) / 2, 0, 'window apron');
    box(openingWidth, top - headY, depth, stone, cx, (headY + top) / 2, 0, 'window lintel');
    const interiorVariant = interior.clone(); owned.add(interiorVariant);
    interiorVariant.emissiveIntensity = (interior.emissiveIntensity ?? 0) * (0.72 + next() * 0.55);
    box(openingWidth - 0.04, openingHeight - 0.04, 0.025, interiorVariant, cx, (sillY + headY) / 2, paneZ - 0.10, 'lit interior');
    box(openingWidth - 0.04, openingHeight - 0.04, 0.018, glass, cx, (sillY + headY) / 2, paneZ, 'recessed glass');
    for (const sign of [-1, 1]) box(openingWidth * 0.13, openingHeight * (0.65 + next() * 0.2), 0.012, curtain, cx + sign * openingWidth * 0.4, sillY + openingHeight * 0.52, paneZ - 0.045, 'interior curtain');
    for (const sign of [-1, 1]) box(trimWidth, openingHeight + 0.15, 0.12, trim, cx + sign * (openingWidth / 2 + trimWidth / 2), (sillY + headY) / 2, front + 0.03, 'deep window jamb');
    for (const y of [sillY, headY]) box(openingWidth + 2 * trimWidth, 0.12, 0.18, trim, cx, y, front + 0.06, 'window sill or lintel');
    for (const x of [-openingWidth / 2 + 0.055, 0, openingWidth / 2 - 0.055]) box(0.06, openingHeight, 0.06, frame, cx + x, (sillY + headY) / 2, paneZ + 0.05, 'window mullion');
    box(openingWidth, 0.06, 0.06, frame, cx, sillY + openingHeight * 0.55, paneZ + 0.05, 'window transom');
    for (const sign of [-1, 1]) {
      const x = cx + sign * (bay / 2 - 0.08);
      box(0.1, upperHeight - 0.1, 0.08, frame, x, upperFloor + upperHeight / 2, front + 0.045, 'timber facade upright');
      box(0.16, 0.18, 0.32, frame, x, upperFloor + 0.07, front + 0.12, 'timber support bracket');
    }
  }
  let eaveY = top;
  for (const [h, overhang] of [[0.12, 0.12], [0.14, 0.24], [0.1, 0.32]]) {
    box(totalWidth + overhang * 2, h, depth + overhang * 2, trim, 0, eaveY + h / 2, 0, 'layered eave');
    eaveY += h;
  }
  // Gabled standing-seam roof: the ridge runs along the quay.
  const roofRise = 0.9, roofHalfDepth = front + 0.35;
  const roofShape = new THREE.Shape(); roofShape.moveTo(-roofHalfDepth, 0); roofShape.lineTo(0, roofRise); roofShape.lineTo(roofHalfDepth, 0); roofShape.lineTo(roofHalfDepth, -0.1); roofShape.lineTo(-roofHalfDepth, -0.1); roofShape.closePath();
  const roof = new THREE.Mesh(geometry(roofShape, totalWidth + 0.5), roofMaterial);
  roof.rotation.y = Math.PI / 2; roof.position.set(-totalWidth / 2 - 0.25, eaveY + 0.1, 0); roof.name = 'pitched metal roof'; roof.castShadow = roof.receiveShadow = true; group.add(roof);
  box(totalWidth + 0.55, 0.1, 0.12, roofMaterial, 0, eaveY + roofRise + 0.1, 0, 'roof ridge');
  const seamCount = Math.ceil(totalWidth / 0.65), seamLength = Math.hypot(roofHalfDepth, roofRise);
  const seamGeometry = new THREE.BoxGeometry(0.025, 0.025, seamLength); owned.add(seamGeometry);
  const seams = new THREE.InstancedMesh(seamGeometry, frame, (seamCount + 1) * 2); seams.name = 'standing roof seams';
  for (let i = 0; i <= seamCount; i++) for (let s = 0; s < 2; s++) {
    const sign = s ? 1 : -1; position.set(-totalWidth / 2 + totalWidth * i / seamCount, eaveY + 0.1 + roofRise / 2 + 0.02, sign * roofHalfDepth / 2);
    rotation.setFromAxisAngle(new THREE.Vector3(1, 0, 0), sign * Math.atan2(roofRise, roofHalfDepth)); matrix.compose(position, rotation, scale); seams.setMatrixAt(i * 2 + s, matrix);
  }
  seams.instanceMatrix.needsUpdate = true; seams.computeBoundingSphere(); group.add(seams);
  box(0.42, 0.9, 0.42, stone, -totalWidth * 0.28, eaveY + 0.8, -0.15, 'chimney');
  box(0.56, 0.12, 0.56, trim, -totalWidth * 0.28, eaveY + 1.3, -0.15, 'chimney cap');
  box(totalWidth + 0.5, 0.1, 0.12, roofMaterial, 0, eaveY + 0.02, front + 0.31, 'front gutter');
  // Side shutter is offset from the end wall so it cannot z-fight.
  box(0.06, upperHeight * 0.42, 0.65, frame, totalWidth / 2 + 0.04, upperFloor + upperHeight * 0.55, 0, 'side shutter');
  if (typeof document !== 'undefined') {
    const canvas = document.createElement('canvas'); canvas.width = 512; canvas.height = 96;
    const ctx = canvas.getContext('2d'); ctx.fillStyle = '#242f2d'; ctx.fillRect(0, 0, 512, 96);
    ctx.fillStyle = '#e9d2a3'; ctx.textAlign = 'center'; ctx.textBaseline = 'middle'; ctx.font = 'bold 58px Georgia, serif'; ctx.fillText('İSKELE', 256, 50);
    const label = new THREE.CanvasTexture(canvas); label.colorSpace = THREE.SRGBColorSpace; owned.add(label);
    const signMaterial = new THREE.MeshStandardMaterial({ map: label, roughness: 0.8 }); owned.add(signMaterial);
    box(1.6, 0.3, 0.035, signMaterial, 0, upperFloor - 0.1, front + 0.13, 'station name sign');
  }
  for (const batch of boxBatches.values()) {
    const g = new THREE.BoxGeometry(batch.w, batch.h, batch.d); owned.add(g);
    const mesh = new THREE.InstancedMesh(g, batch.material, batch.positions.length); mesh.name = batch.name; mesh.castShadow = mesh.receiveShadow = true;
    batch.positions.forEach(([x, y, z], i) => { matrix.makeTranslation(x, y, z); mesh.setMatrixAt(i, matrix); });
    mesh.instanceMatrix.needsUpdate = true; mesh.computeBoundingSphere(); group.add(mesh);
  }
  const dimensions = { width: totalWidth, depth: depth + 0.7, height: eaveY + 1.36, openingWidth: span, openingHeight: springHeight + radius, upperFloor };
  let disposed = false;
  return { group, dimensions, dispose() { if (disposed) return; disposed = true; group.removeFromParent(); for (const resource of owned) resource.dispose(); owned.clear(); } };
}
