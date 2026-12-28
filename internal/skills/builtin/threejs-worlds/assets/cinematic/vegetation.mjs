// Procedural instanced vegetation. All randomness is local to the supplied seed.
function random(seed) {
  let n = seed >>> 0;
  return () => { n = (n + 0x6d2b79f5) >>> 0; let t = n; t = Math.imul(t ^ t >>> 15, t | 1); t ^= t + Math.imul(t ^ t >>> 7, t | 61); return ((t ^ t >>> 14) >>> 0) / 4294967296; };
}
const settings = { low: { branches: 10, leaves: 22, blades: 4, trees: 12, reeds: 150 }, medium: { branches: 18, leaves: 28, blades: 6, trees: 20, reeds: 300 }, high: { branches: 26, leaves: 34, blades: 8, trees: 30, reeds: 500 } };

function bladeGeometry(T, leaf = false) {
  // Curved ribbons have real volume directions and taper to a pointed tip.
  const positions = [], indices = [], segments = leaf ? 5 : 7;
  for (let i = 0; i <= segments; i++) {
    const t = i / segments, w = (leaf ? Math.sin(Math.PI * t) : (1 - t) * .5 + .04) * (leaf ? .5 : .08);
    const bend = t * t * (leaf ? .17 : .24);
    positions.push(-w, t, bend, w, t, bend);
    if (i < segments) { const j = i * 2; indices.push(j, j + 1, j + 2, j + 1, j + 3, j + 2); }
  }
  const g = new T.BufferGeometry(); g.setAttribute('position', new T.Float32BufferAttribute(positions, 3)); g.setIndex(indices); g.computeVertexNormals(); return g;
}

function applyWind(material, time, detail) {
  material.onBeforeCompile = shader => {
    shader.uniforms.atlasWindTime = time;
    shader.vertexShader = shader.vertexShader.replace('#include <common>', '#include <common>\nuniform float atlasWindTime;\n#ifdef USE_INSTANCING\nattribute float atlasRoot;\n#endif');
    shader.vertexShader = shader.vertexShader.replace('#include <project_vertex>', `
      vec4 mvPosition = vec4(transformed, 1.0);
      float atlasRootY = 0.0;
      #ifdef USE_INSTANCING
        mvPosition = instanceMatrix * mvPosition;
        atlasRootY = atlasRoot;
      #endif
      float atlasHeight = max(0.0, mvPosition.y - atlasRootY);
      float atlasBend = atlasHeight * atlasHeight / (1.0 + atlasHeight);
      float atlasPhase = dot(mvPosition.xz, vec2(.43, .29));
      mvPosition.x += atlasBend * .045 * sin(atlasWindTime * .75 + atlasPhase);
      mvPosition.z += atlasBend * .025 * sin(atlasWindTime * .55 + atlasPhase * 1.3);
      mvPosition.xz += vec2(sin(atlasWindTime * 2.1 + atlasPhase * 3.0), cos(atlasWindTime * 1.8 + atlasPhase * 2.2)) * ${detail.toFixed(3)} * atlasHeight / (1.0 + atlasHeight);
      mvPosition = modelViewMatrix * mvPosition;
      gl_Position = projectionMatrix * mvPosition;`);
  };
  material.customProgramCacheKey = () => `atlas-vegetation-${detail}`;
  return material;
}
function windMaterial(T, color, time, detail) {
  return applyWind(new T.MeshStandardMaterial({ color, roughness: .91, side: T.DoubleSide }), time, detail);
}

function addRoots(T, mesh, values) { mesh.geometry.setAttribute('atlasRoot', new T.InstancedBufferAttribute(Float32Array.from(values), 1)); }

export function createVegetation(T, { seed = 1, trees = [], reeds = [], terrain = () => 0, mask = () => true, quality = 'medium' } = {}) {
  const q = settings[quality];
  if (!q || !Number.isInteger(seed) || !Array.isArray(trees) || !Array.isArray(reeds) || trees.length > q.trees || reeds.length > q.reeds || typeof terrain !== 'function' || typeof mask !== 'function') throw new RangeError('Invalid vegetation parameters or budget');
  const rand = random(seed), group = new T.Group(), time = { value: 0 }, owned = new Set();
  const own = resource => (owned.add(resource), resource);
  const foliage = own(windMaterial(T, 0xffffff, time, .045));
  const bark = own(windMaterial(T, 0x4a4038, time, 0));
  const reedMat = own(windMaterial(T, 0x807c52, time, .035));
  const headMat = own(windMaterial(T, 0x594937, time, .02));
  const shadows = new Map();
  function configureMesh(mesh, detail) {
    let pair = shadows.get(detail);
    if (!pair) {
      pair = { depth: own(applyWind(new T.MeshDepthMaterial({ depthPacking: T.RGBADepthPacking, side: T.DoubleSide }), time, detail)), distance: own(applyWind(new T.MeshDistanceMaterial({ side: T.DoubleSide }), time, detail)) };
      shadows.set(detail, pair);
    }
    mesh.customDepthMaterial = pair.depth; mesh.customDistanceMaterial = pair.distance;
    // Wind moves vertices beyond static instanced bounds; the caller's budget
    // limits the cost of conservatively keeping these meshes renderable.
    mesh.frustumCulled = false;
  }
  let treeCount = 0, reedCount = 0, leafCount = 0, branchCount = 0;
  const transform = new T.Object3D(), up = new T.Vector3(0, 1, 0), color = new T.Color();
  const validate = p => { if (!p || !Number.isFinite(p.x) || !Number.isFinite(p.z) || (p.scale !== undefined && (!Number.isFinite(p.scale) || p.scale <= 0))) throw new RangeError('Invalid plant placement'); };
  for (const p of trees) {
    validate(p); if (p.species !== undefined && !['broadleaf', 'willow'].includes(p.species)) throw new RangeError('Unknown tree species'); if (p.age !== undefined && !['young', 'mature'].includes(p.age)) throw new RangeError('Unknown tree age'); if (!mask(p.x, p.z, 'tree')) continue;
    const y = terrain(p.x, p.z); if (!Number.isFinite(y)) throw new RangeError('Invalid terrain height');
    const scale = (p.scale ?? 1) * (p.age === 'young' ? .58 : 1), willow = p.species === 'willow', tree = new T.Group(); tree.position.set(p.x, y, p.z); tree.scale.setScalar(scale); group.add(tree); treeCount++;
    const branchGeometry = own(new T.CylinderGeometry(.035, .075, 1, 6));
    const leafGeometry = own(bladeGeometry(T, true));
    const branches = new T.InstancedMesh(branchGeometry, bark, q.branches + 1);
    const leaves = new T.InstancedMesh(leafGeometry, foliage, q.branches * q.leaves);
    configureMesh(branches, 0); configureMesh(leaves, .045);
    const branchRoots = [], leafRoots = []; let li = 0;
    transform.position.set(0, 2.2, 0); transform.rotation.set(0, 0, 0); transform.scale.set(4.5, 4.4, 4.5); transform.updateMatrix(); branches.setMatrixAt(0, transform.matrix); branchRoots.push(0);
    for (let b = 0; b < q.branches; b++) {
      const tier = b / q.branches, angle = b * 2.399963 + rand() * .35, start = new T.Vector3(0, 1.65 + tier * 3.2, 0);
      const length = (1.4 + rand() * .9) * (1 - tier * .38) * (p.age === 'young' ? .68 : 1), end = new T.Vector3(Math.cos(angle) * length, start.y + (willow ? .1 : .55 + rand() * .5), Math.sin(angle) * length);
      const direction = end.clone().sub(start); transform.position.copy(start).add(end).multiplyScalar(.5); transform.quaternion.setFromUnitVectors(up, direction.clone().normalize()); transform.scale.setScalar(1); transform.scale.set(.55 * (1 - tier * .5), direction.length(), .55 * (1 - tier * .5)); transform.updateMatrix(); branches.setMatrixAt(b + 1, transform.matrix); branchRoots.push(0); branchCount++;
      for (let j = 0; j < q.leaves; j++) {
        const along = .3 + .7 * rand(), a = angle + (rand() - .5) * 1.4, spread = .18 + rand() * .55;
        transform.position.copy(start).lerp(end, along).add(new T.Vector3(Math.cos(a) * spread, (rand() - .5) * .65 - (willow ? along * .28 : 0), Math.sin(a) * spread));
        transform.rotation.set((rand() - .5) * 1.2, rand() * Math.PI * 2, (rand() - .5) * 1.5); const s = (.22 + rand() * .22) * (willow ? .8 : 1); transform.scale.set(s * .65, s, s); transform.updateMatrix(); leaves.setMatrixAt(li, transform.matrix);
        color.setHSL((willow ? .25 : .29) + (rand() - .5) * .035, .24 + rand() * .18, .20 + rand() * .17); leaves.setColorAt(li++, color); leafRoots.push(0);
      }
    }
    addRoots(T, branches, branchRoots); addRoots(T, leaves, leafRoots); leaves.instanceMatrix.needsUpdate = branches.instanceMatrix.needsUpdate = true; if (leaves.instanceColor) leaves.instanceColor.needsUpdate = true; tree.add(branches, leaves); leafCount += li;
  }
  const accepted = [];
  for (const p of reeds) { validate(p); if (!mask(p.x, p.z, 'reed')) continue; const y = terrain(p.x, p.z); if (!Number.isFinite(y)) throw new RangeError('Invalid terrain height'); accepted.push({ ...p, y }); }
  if (accepted.length) {
    const blade = own(bladeGeometry(T)), head = own(new T.CylinderGeometry(.025, .038, .28, 6));
    const blades = new T.InstancedMesh(blade, reedMat, accepted.length * q.blades), heads = new T.InstancedMesh(head, headMat, accepted.length);
    configureMesh(blades, .035); configureMesh(heads, .02);
    const bladeRoots = [], headRoots = []; let bi = 0;
    for (let i = 0; i < accepted.length; i++) {
      const p = accepted[i], scale = p.scale ?? 1, h = (.8 + rand() * .55) * scale;
      for (let j = 0; j < q.blades; j++) { const a = rand() * Math.PI * 2, r = rand() * .12 * scale; transform.position.set(p.x + Math.cos(a) * r, p.y, p.z + Math.sin(a) * r); transform.rotation.set((rand() - .5) * .15, a, (rand() - .5) * .25); transform.scale.set(scale, h * (.65 + rand() * .35), scale); transform.updateMatrix(); blades.setMatrixAt(bi++, transform.matrix); bladeRoots.push(p.y); }
      transform.position.set(p.x, p.y + h, p.z); transform.rotation.set(0, rand() * Math.PI, (rand() - .5) * .1); transform.scale.setScalar(scale); transform.updateMatrix(); heads.setMatrixAt(i, transform.matrix); headRoots.push(p.y); reedCount++;
    }
    addRoots(T, blades, bladeRoots); addRoots(T, heads, headRoots); blades.instanceMatrix.needsUpdate = heads.instanceMatrix.needsUpdate = true; group.add(blades, heads);
  }
  return { group, stats: { trees: treeCount, reedClumps: reedCount, branches: branchCount, leaves: leafCount, blades: reedCount * q.blades, drawCalls: treeCount * 2 + (reedCount ? 2 : 0) }, update(t) { if (!Number.isFinite(t)) throw new RangeError('Invalid vegetation time'); time.value = t; }, dispose() { for (const resource of owned) resource.dispose(); } };
}
