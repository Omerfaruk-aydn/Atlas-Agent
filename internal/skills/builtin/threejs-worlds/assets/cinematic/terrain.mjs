// A metre-scale height field with closed-boundary hydraulic transport.
export function createTerrain(THREE, { seed = 73, width = 80, depth = 80, resolution = 129, erosionIterations = 30, riverWidth = 4 } = {}) {
  if (!THREE || !Number.isInteger(seed) || !Number.isInteger(resolution) || resolution < 9 || resolution > 257 || !Number.isInteger(erosionIterations) || erosionIterations < 0 || erosionIterations > 120 || ![width, depth, riverWidth].every(Number.isFinite) || width < 8 || depth < 8 || width > 1000 || depth > 1000 || riverWidth <= 0 || riverWidth > width / 3) throw new RangeError('Invalid terrain parameters');
  const n = resolution, count = n * n, heights = new Float64Array(count), water = new Float64Array(count), sediment = new Float64Array(count);
  const waterDelta = new Float64Array(count), sedimentDelta = new Float64Array(count);
  const dx = width / (n - 1), dz = depth / (n - 1);
  const mix = (a, b, t) => a + (b - a) * t;
  const smooth = t => t * t * (3 - 2 * t);
  function hash(x, z, salt = 0) {
    let h = (Math.imul(x, 374761393) + Math.imul(z, 668265263) + Math.imul(seed, 1442695041) + salt) | 0;
    h = Math.imul(h ^ (h >>> 13), 1274126177); return ((h ^ (h >>> 16)) >>> 0) / 4294967295;
  }
  function noise(x, z, salt) {
    const ix = Math.floor(x), iz = Math.floor(z), fx = smooth(x - ix), fz = smooth(z - iz);
    return mix(mix(hash(ix, iz, salt), hash(ix + 1, iz, salt), fx), mix(hash(ix, iz + 1, salt), hash(ix + 1, iz + 1, salt), fx), fz);
  }
  const phase = (seed >>> 0) * 0.001;
  function riverAt(z) { if (!Number.isFinite(z)) throw new RangeError('Invalid river coordinate'); return Math.sin(z * 0.065 + phase) * width * 0.035 + Math.sin(z * 0.025 + phase * 0.7) * width * 0.018; }
  for (let j = 0; j < n; j++) for (let i = 0; i < n; i++) {
    const x = i * dx - width / 2, z = j * dz - depth / 2;
    let frequency = 0.025, amplitude = 2.8, height = 0;
    for (let octave = 0; octave < 5; octave++) { height += (noise(x * frequency, z * frequency, octave * 1013) - 0.5) * amplitude; frequency *= 2; amplitude *= 0.52; }
    const bankDistance = Math.abs(x - riverAt(z));
    heights[j * n + i] = 0.45 + height + Math.min(bankDistance / (width * 0.22), 1) * 2.3;
  }
  const before = heights.reduce((a, b) => a + b, 0);
  let transported = 0;
  const directions = [[-1, 0], [1, 0], [0, -1], [0, 1]];
  // Rain, move water and suspended sediment downhill, then erode/deposit.
  for (let step = 0; step < erosionIterations; step++) {
    waterDelta.fill(0); sedimentDelta.fill(0);
    for (let k = 0; k < count; k++) water[k] += 0.012;
    for (let j = 0; j < n; j++) for (let i = 0; i < n; i++) {
      const k = j * n + i, level = heights[k] + water[k];
      let best = -1, drop = 0;
      for (const [ox, oz] of directions) {
        const x = i + ox, z = j + oz;
        if (x < 0 || x >= n || z < 0 || z >= n) continue;
        const neighbor = z * n + x, difference = level - heights[neighbor] - water[neighbor];
        if (difference > drop) { drop = difference; best = neighbor; }
      }
      if (best < 0 || water[k] <= 1e-12) continue;
      const flow = Math.min(water[k] * 0.45, drop * 0.22), moved = sediment[k] * flow / water[k];
      waterDelta[k] -= flow; waterDelta[best] += flow; sedimentDelta[k] -= moved; sedimentDelta[best] += moved; transported += moved;
      const capacity = Math.min(0.15, flow * drop * 0.12);
      if (sediment[k] < capacity) { const amount = Math.min((capacity - sediment[k]) * 0.12, 0.025); heights[k] -= amount; sedimentDelta[k] += amount; }
      else { const amount = Math.min(sediment[k] - moved, (sediment[k] - capacity) * 0.15); heights[k] += amount; sedimentDelta[k] -= amount; }
    }
    for (let k = 0; k < count; k++) { water[k] = Math.max(0, (water[k] + waterDelta[k]) * 0.96); sediment[k] = Math.max(0, sediment[k] + sedimentDelta[k]); }
  }
  for (let k = 0; k < count; k++) heights[k] += sediment[k];
  const afterErosion = heights.reduce((a, b) => a + b, 0);
  // Carve a continuous bed below y=0 and blend into the eroded banks.
  const moisture = new Float32Array(count);
  for (let j = 0; j < n; j++) for (let i = 0; i < n; i++) {
    const k = j * n + i, x = i * dx - width / 2, z = j * dz - depth / 2, distance = Math.abs(x - riverAt(z));
    const blend = smooth(Math.min(1, Math.max(0, (distance - riverWidth * 0.35) / (riverWidth * 0.65))));
    heights[k] = mix(-0.65 + 0.1 * Math.cos(distance / riverWidth * Math.PI), Math.max(0.25, heights[k]), blend);
    moisture[k] = Math.max(0, Math.min(1, Math.exp(-distance / (riverWidth * 1.5)) * 0.8 + water[k] * 2));
  }
  const positions = new Float32Array(count * 3), colors = new Float32Array(count * 3), uv = new Float32Array(count * 2), indices = [];
  for (let j = 0; j < n; j++) for (let i = 0; i < n; i++) { const k = j * n + i; positions[k * 3] = i * dx - width / 2; positions[k * 3 + 1] = heights[k]; positions[k * 3 + 2] = j * dz - depth / 2; uv[k * 2] = (i * dx - width / 2) / 3; uv[k * 2 + 1] = (j * dz - depth / 2) / 3; }
  for (let j = 0; j < n - 1; j++) for (let i = 0; i < n - 1; i++) { const a = j * n + i, b = a + 1, c = a + n, d = c + 1; indices.push(a, c, b, b, c, d); }
  const geometry = new THREE.BufferGeometry(); geometry.setAttribute('position', new THREE.BufferAttribute(positions, 3)); geometry.setIndex(indices); geometry.computeVertexNormals();
  const normals = geometry.getAttribute('normal').array;
  for (let k = 0; k < count; k++) {
    const slope = 1 - Math.max(0, normals[k * 3 + 1]), wet = moisture[k];
    const x = positions[k * 3], z = positions[k * 3 + 2], patch = noise(x * 0.18, z * 0.18, 818);
    const rock = Math.max(0, Math.min(0.85, slope * 3 + Math.max(0, patch - 0.72) * 1.5));
    const soil = Math.max(0, Math.min(1 - rock, 0.35 + wet * 0.24 + Math.max(0, 0.50 - patch) * 0.8));
    const grass = 1 - rock - soil, variation = 0.58 + patch * 0.82;
    colors[k * 3] = (grass * 0.19 + soil * 0.25 + rock * 0.30) * variation;
    colors[k * 3 + 1] = (grass * 0.29 + soil * 0.19 + rock * 0.31) * variation;
    colors[k * 3 + 2] = (grass * 0.11 + soil * 0.10 + rock * 0.27) * variation;
  }
  geometry.setAttribute('color', new THREE.BufferAttribute(colors, 3)); geometry.setAttribute('uv', new THREE.BufferAttribute(uv, 2)); geometry.computeBoundingBox(); geometry.computeBoundingSphere();
  // Periodic, seed-controlled microrelief: no image resources or UV seams.
  const size = 128, relief = new Float32Array(size * size), albedo = new Uint8Array(size * size * 4), normalMap = new Uint8Array(size * size * 4);
  function periodic(x, y, cells, salt) {
    const px = x * cells / size, py = y * cells / size, ix = Math.floor(px), iy = Math.floor(py), u = smooth(px - ix), v = smooth(py - iy);
    const h = (a, b) => hash((a + cells) % cells, (b + cells) % cells, salt);
    return mix(mix(h(ix, iy), h(ix + 1, iy), u), mix(h(ix, iy + 1), h(ix + 1, iy + 1), u), v);
  }
  for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) {
    const k = y * size + x, value = periodic(x, y, 5, 431) * 0.55 + periodic(x, y, 13, 719) * 0.3 + periodic(x, y, 29, 997) * 0.15, soilFleck = Math.max(0, Math.min(1, (value - 0.48) * 2)), v = 0.92 + (value - 0.5) * 0.12;
    relief[k] = value;
    albedo[k * 4] = Math.round(mix(195, 177, soilFleck) * v); albedo[k * 4 + 1] = Math.round(mix(224, 187, soilFleck) * v); albedo[k * 4 + 2] = Math.round(mix(183, 145, soilFleck) * v); albedo[k * 4 + 3] = 255;
  }
  for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) {
    const k = y * size + x, gx = relief[y * size + (x + 1) % size] - relief[y * size + (x + size - 1) % size], gy = relief[((y + 1) % size) * size + x] - relief[((y + size - 1) % size) * size + x], length = Math.hypot(gx, gy, 3);
    normalMap[k * 4] = Math.round((0.5 - gx / length * 0.5) * 255); normalMap[k * 4 + 1] = Math.round((0.5 - gy / length * 0.5) * 255); normalMap[k * 4 + 2] = Math.round((0.5 + 3 / length * 0.5) * 255); normalMap[k * 4 + 3] = 255;
  }
  const map = new THREE.DataTexture(albedo, size, size, THREE.RGBAFormat), normalsTexture = new THREE.DataTexture(normalMap, size, size, THREE.RGBAFormat);
  for (const texture of [map, normalsTexture]) { texture.wrapS = texture.wrapT = THREE.RepeatWrapping; texture.magFilter = THREE.LinearFilter; texture.minFilter = THREE.LinearMipmapLinearFilter; texture.generateMipmaps = true; texture.needsUpdate = true; }
  map.colorSpace = THREE.SRGBColorSpace;
  const material = new THREE.MeshStandardMaterial({ vertexColors: true, map, normalMap: normalsTexture, normalScale: new THREE.Vector2(0.25, 0.25), roughness: 0.94 });
  const mesh = new THREE.Mesh(geometry, material); mesh.name = 'eroded river terrain'; mesh.receiveShadow = true; mesh.castShadow = true;
  function sample(x, z) {
    if (!Number.isFinite(x) || !Number.isFinite(z) || x < -width / 2 || x > width / 2 || z < -depth / 2 || z > depth / 2) throw new RangeError('Sample outside terrain');
    const gx = (x + width / 2) / dx, gz = (z + depth / 2) / dz, i = Math.min(n - 2, Math.floor(gx)), j = Math.min(n - 2, Math.floor(gz)), u = gx - i, v = gz - j;
    const a = j * n + i, b = a + 1, c = a + n, d = c + 1;
    const ids = u + v <= 1 ? [a, b, c] : [d, c, b], weights = u + v <= 1 ? [1 - u - v, u, v] : [u + v - 1, 1 - u, 1 - v];
    const interpolate = (arr, stride, offset = 0) => ids.reduce((sum, id, q) => sum + arr[id * stride + offset] * weights[q], 0);
    const normal = [0, 1, 2].map(axis => interpolate(normals, 3, axis)), length = Math.hypot(...normal); for (let axis = 0; axis < 3; axis++) normal[axis] /= length;
    return { height: interpolate(positions, 3, 1), normal, slope: 1 - normal[1], moisture: interpolate(moisture, 1) };
  }
  let disposed = false;
  return { mesh, sample, riverAt, stats: { vertices: count, triangles: indices.length / 3, erosionIterations, transportedSediment: transported, solidMassBefore: before, solidMassAfter: afterErosion }, dispose() { if (disposed) return; disposed = true; mesh.removeFromParent(); geometry.dispose(); material.dispose(); map.dispose(); normalsTexture.dispose(); } };
}
