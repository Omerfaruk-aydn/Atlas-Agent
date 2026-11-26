// Atlas model kit: builders, procedural surface textures, PBR presets and
// model checks for detailed procedural models. Copy verbatim into the page's
// module script (source: atlas://skills/threejs-worlds/assets/model-kit.js):
//   const kit = createModelKit(THREE);
// Units are meters. Every builder returns a BufferGeometry or Mesh/Group.
function createModelKit(THREE) {
  const kit = {};

  // Seeded PRNG so textures and detail placement are reproducible.
  kit.rng = (seed = 1) => () => { let t = (seed += 0x6D2B79F5); t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61); return ((t ^ (t >>> 14)) >>> 0) / 4294967296; };

  // Rounded rectangle path centred on the origin.
  kit.roundedRect = (w, h, r) => {
    r = Math.max(0.0001, Math.min(r, w / 2 - 1e-4, h / 2 - 1e-4));
    const s = new THREE.Shape(), x = -w / 2, y = -h / 2;
    s.moveTo(x + r, y); s.lineTo(x + w - r, y); s.quadraticCurveTo(x + w, y, x + w, y + r);
    s.lineTo(x + w, y + h - r); s.quadraticCurveTo(x + w, y + h, x + w - r, y + h);
    s.lineTo(x + r, y + h); s.quadraticCurveTo(x, y + h, x, y + h - r);
    s.lineTo(x, y + r); s.quadraticCurveTo(x, y, x + r, y);
    return s;
  };

  // Box with rounded vertical corners and bevelled top/bottom edges,
  // centred like BoxGeometry. bevel is the edge radius in meters.
  kit.bevelBox = (w, h, d, bevel = 0.02, segments = 3) => {
    const b = Math.max(0.0005, Math.min(bevel, w / 2.2, h / 2.2, d / 2.2));
    const g = new THREE.ExtrudeGeometry(kit.roundedRect(w - 2 * b, d - 2 * b, b * 0.5), {
      depth: h - 2 * b, bevelEnabled: true, bevelThickness: b, bevelSize: b, bevelSegments: segments, curveSegments: segments * 2,
    });
    g.rotateX(-Math.PI / 2); g.translate(0, -(h - 2 * b) / 2, 0);
    return kit.finish(g);
  };

  // Extruded outline with bevel: panels, slabs, signs, roofs, fins.
  kit.panel = (shape, depth, bevel = 0.01, segments = 2) =>
    kit.finish(new THREE.ExtrudeGeometry(shape, { depth, bevelEnabled: bevel > 0, bevelThickness: bevel, bevelSize: bevel, bevelSegments: segments, curveSegments: 24 }));

  // Lathe from [[radius, y], ...] bottom to top. Rounds sharp profile corners
  // with a small fillet so highlights roll over edges.
  kit.lathe = (profile, segments = 48, fillet = 0) => {
    let pts = profile.map(([r, y]) => new THREE.Vector2(Math.max(0, r), y));
    if (fillet > 0) pts = kit.filletPolyline(pts, fillet, 3);
    return kit.finish(new THREE.LatheGeometry(pts, segments));
  };

  // Replace each interior corner of a polyline by a short arc.
  kit.filletPolyline = (pts, radius, steps = 3) => {
    const out = [pts[0]];
    for (let i = 1; i < pts.length - 1; i++) {
      const p = pts[i], a = pts[i - 1].clone().sub(p), b = pts[i + 1].clone().sub(p);
      const r = Math.min(radius, a.length() / 2, b.length() / 2);
      a.normalize(); b.normalize();
      const p0 = p.clone().addScaledVector(a, r), p1 = p.clone().addScaledVector(b, r);
      for (let s = 0; s <= steps; s++) {
        const t = s / steps, u = 1 - t; // quadratic Bezier through the corner
        out.push(new THREE.Vector2(u * u * p0.x + 2 * u * t * p.x + t * t * p1.x, u * u * p0.y + 2 * u * t * p.y + t * t * p1.y));
      }
    }
    out.push(pts[pts.length - 1]);
    return out;
  };

  // Tube along points (cables, rails, pipes, handles). closed for rings.
  kit.tube = (points, radius = 0.02, radial = 12, closed = false) => {
    const curve = new THREE.CatmullRomCurve3(points.map((p) => (p.isVector3 ? p : new THREE.Vector3(...p))), closed, 'catmullrom', 0.5);
    return kit.finish(new THREE.TubeGeometry(curve, Math.max(16, points.length * 12), radius, radial, closed));
  };

  // Torus-like ring with rectangular-ish section, e.g. tyres, rims, trims.
  kit.ring = (radius, tube, radial = 16, tubular = 64) => kit.finish(new THREE.TorusGeometry(radius, tube, radial, tubular));

  // Repeat a geometry along a line or grid (bolts, vents, slats, windows):
  // returns one merged geometry, so detail costs one draw call.
  kit.array = (geometry, { count = [1, 1, 1], step = [0, 0, 0], offset = [0, 0, 0] } = {}) => {
    const parts = [];
    for (let i = 0; i < count[0]; i++) for (let j = 0; j < count[1]; j++) for (let k = 0; k < count[2]; k++) {
      const g = geometry.clone();
      g.translate(offset[0] + i * step[0], offset[1] + j * step[1], offset[2] + k * step[2]);
      parts.push(g);
    }
    return kit.merge(parts);
  };

  // Merge geometries that share one material (attributes must match).
  kit.merge = (geometries) => {
    const norm = geometries.map((g) => (g.index ? g.toNonIndexed() : g));
    for (const g of norm) { for (const name of Object.keys(g.attributes)) if (!['position', 'normal', 'uv'].includes(name)) g.deleteAttribute(name); if (!g.attributes.uv) kit.boxUV(g, 1); }
    let total = 0; for (const g of norm) total += g.attributes.position.count;
    const out = new THREE.BufferGeometry();
    for (const [name, size] of [['position', 3], ['normal', 3], ['uv', 2]]) {
      const arr = new Float32Array(total * size); let o = 0;
      for (const g of norm) { arr.set(g.attributes[name].array, o); o += g.attributes[name].array.length; }
      out.setAttribute(name, new THREE.BufferAttribute(arr, size));
    }
    return kit.finish(out, false);
  };

  // World-scale box-projected UVs (1 UV unit = `scale` meters), so textures
  // never stretch with an object's size.
  kit.boxUV = (g, scale = 1) => {
    const p = g.attributes.position, n = g.attributes.normal;
    if (!n) g.computeVertexNormals();
    const nn = g.attributes.normal, uv = new Float32Array(p.count * 2);
    for (let i = 0; i < p.count; i++) {
      const ax = Math.abs(nn.getX(i)), ay = Math.abs(nn.getY(i)), az = Math.abs(nn.getZ(i));
      const x = p.getX(i), y = p.getY(i), z = p.getZ(i);
      const [u, v] = ax >= ay && ax >= az ? [z, y] : ay >= az ? [x, z] : [x, y];
      uv[i * 2] = u / scale; uv[i * 2 + 1] = v / scale;
    }
    g.setAttribute('uv', new THREE.BufferAttribute(uv, 2));
    return g;
  };

  kit.finish = (g, normals = true) => {
    if (normals && !g.attributes.normal) g.computeVertexNormals();
    g.computeBoundingBox(); g.computeBoundingSphere();
    return g;
  };

  // Value noise and fBm on a tileable grid.
  function noise2(size, cells, rnd) {
    const grid = new Float32Array(cells * cells).map(() => rnd());
    const at = (i, j) => grid[((j % cells) + cells) % cells * cells + (((i % cells) + cells) % cells)];
    const out = new Float32Array(size * size);
    for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) {
      const fx = (x / size) * cells, fy = (y / size) * cells, i = Math.floor(fx), j = Math.floor(fy);
      const tx = fx - i, ty = fy - j, sx = tx * tx * (3 - 2 * tx), sy = ty * ty * (3 - 2 * ty);
      const a = at(i, j) + (at(i + 1, j) - at(i, j)) * sx, b = at(i, j + 1) + (at(i + 1, j + 1) - at(i, j + 1)) * sx;
      out[y * size + x] = a + (b - a) * sy;
    }
    return out;
  }
  kit.fbm = (size = 256, { seed = 1, octaves = 5, base = 4, gain = 0.5 } = {}) => {
    const rnd = kit.rng(seed), out = new Float32Array(size * size);
    let amp = 1, norm = 0;
    for (let o = 0; o < octaves; o++) {
      const n = noise2(size, base << o, rnd);
      for (let i = 0; i < out.length; i++) out[i] += n[i] * amp;
      norm += amp; amp *= gain;
    }
    for (let i = 0; i < out.length; i++) out[i] /= norm;
    return out;
  };

  const canvasOf = (size, paint) => {
    const c = document.createElement('canvas'); c.width = c.height = size;
    const ctx = c.getContext('2d'), img = ctx.createImageData(size, size);
    paint(img.data); ctx.putImageData(img, 0, 0); return c;
  };
  const texture = (canvas, srgb, repeat) => {
    const t = new THREE.CanvasTexture(canvas);
    t.wrapS = t.wrapT = THREE.RepeatWrapping; t.anisotropy = 8; t.repeat.set(repeat, repeat);
    t.colorSpace = srgb ? THREE.SRGBColorSpace : THREE.NoColorSpace;
    return t;
  };

  // A full procedural surface: albedo with tonal variation, roughness
  // variation, and a normal map derived from a height field (grain, pits,
  // brush strokes). kind: 'stone' | 'metal' | 'brushed' | 'wood' | 'fabric' | 'plastic' | 'concrete'.
  kit.surface = ({ kind = 'stone', color = 0xb4afa1, seed = 1, size = 256, repeat = 1, variation = 0.12, roughness = 0.8, bump = 1 } = {}) => {
    const rnd = kit.rng(seed), h = kit.fbm(size, { seed, octaves: 5, base: kind === 'fabric' ? 32 : 4 });
    const fine = kit.fbm(size, { seed: seed + 7, octaves: 3, base: 32 });
    const height = new Float32Array(size * size);
    for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) {
      const i = y * size + x; let v = h[i] * 0.7 + fine[i] * 0.3;
      if (kind === 'brushed') v = fine[i] * 0.2 + kit.fbm.lineCache(size, seed)[y] * 0.8;
      if (kind === 'wood') { const ring = Math.sin((x / size) * 40 + h[i] * 12); v = 0.5 + 0.35 * ring + 0.15 * fine[i]; }
      if (kind === 'fabric') v = 0.5 + 0.25 * Math.sin(x * 0.9) * Math.sin(y * 0.9) + 0.25 * fine[i];
      if (kind === 'concrete' && rnd() < 0.004) v -= 0.5; // pits
      height[i] = v;
    }
    const base = new THREE.Color(color), c = new THREE.Color();
    const albedo = canvasOf(size, (d) => {
      for (let i = 0; i < size * size; i++) {
        const k = 1 + (height[i] - 0.5) * 2 * variation;
        c.copy(base).multiplyScalar(k).convertLinearToSRGB();
        d[i * 4] = Math.min(255, c.r * 255); d[i * 4 + 1] = Math.min(255, c.g * 255); d[i * 4 + 2] = Math.min(255, c.b * 255); d[i * 4 + 3] = 255;
      }
    });
    const rough = canvasOf(size, (d) => {
      for (let i = 0; i < size * size; i++) { const v = Math.max(0, Math.min(1, roughness + (fine[i] - 0.5) * 0.25)) * 255; d[i * 4] = d[i * 4 + 1] = d[i * 4 + 2] = v; d[i * 4 + 3] = 255; }
    });
    const normal = canvasOf(size, (d) => {
      const at = (x, y) => height[((y + size) % size) * size + ((x + size) % size)];
      for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) {
        const dx = (at(x + 1, y) - at(x - 1, y)) * bump * 4, dy = (at(x, y + 1) - at(x, y - 1)) * bump * 4;
        const len = Math.hypot(dx, dy, 1), i = (y * size + x) * 4;
        d[i] = (-dx / len * 0.5 + 0.5) * 255; d[i + 1] = (dy / len * 0.5 + 0.5) * 255; d[i + 2] = (1 / len * 0.5 + 0.5) * 255; d[i + 3] = 255;
      }
    });
    return { map: texture(albedo, true, repeat), roughnessMap: texture(rough, false, repeat), normalMap: texture(normal, false, repeat) };
  };
  kit.fbm.lineCache = (size, seed) => {
    const key = size + ':' + seed; kit._lines = kit._lines || {};
    if (!kit._lines[key]) { const r = kit.rng(seed + 3); kit._lines[key] = new Float32Array(size).map(() => r()); }
    return kit._lines[key];
  };

  // PBR presets. Pass a texture set from kit.surface for close-up detail.
  kit.material = (preset, overrides = {}) => {
    const P = {
      paint: { type: 'physical', color: 0x8a1c1c, roughness: 0.35, metalness: 0.1, clearcoat: 1, clearcoatRoughness: 0.08 },
      metal: { color: 0xb8bcc2, roughness: 0.32, metalness: 1 },
      brushed: { color: 0xa9adb3, roughness: 0.45, metalness: 1 },
      chrome: { color: 0xf0f2f5, roughness: 0.05, metalness: 1 },
      rubber: { color: 0x1c1c1e, roughness: 0.9, metalness: 0 },
      plastic: { color: 0x2b2f36, roughness: 0.55, metalness: 0 },
      ceramic: { type: 'physical', color: 0xeeeae2, roughness: 0.25, metalness: 0, clearcoat: 0.6, clearcoatRoughness: 0.2 },
      glass: { type: 'physical', color: 0xffffff, roughness: 0.05, metalness: 0, transmission: 1, thickness: 0.02, ior: 1.5, transparent: true },
      tinted: { type: 'physical', color: 0x22303a, roughness: 0.08, metalness: 0.2, transmission: 0.35, thickness: 0.01, transparent: true },
      wood: { color: 0x8a5a36, roughness: 0.65, metalness: 0 },
      fabric: { type: 'physical', color: 0x5a6478, roughness: 0.95, metalness: 0, sheen: 1, sheenRoughness: 0.6, sheenColor: 0xaab4c8 },
      stone: { color: 0xb4afa1, roughness: 0.85, metalness: 0 },
      concrete: { color: 0x9a968c, roughness: 0.92, metalness: 0 },
      emissive: { color: 0x111111, roughness: 0.4, metalness: 0, emissive: 0xffd9a0, emissiveIntensity: 2.5 },
    }[preset];
    if (!P) throw new Error('unknown material preset ' + preset);
    const { type, ...rest } = { ...P, ...overrides };
    // A surface map already carries the colour; tint it only when asked.
    if (rest.map && overrides.color === undefined) rest.color = 0xffffff;
    return type === 'physical' ? new THREE.MeshPhysicalMaterial(rest) : new THREE.MeshStandardMaterial(rest);
  };

  // Vertex-colour ambient occlusion from height within the object and from
  // downward-facing normals: grounds a model without post-processing. The
  // mesh's material needs vertexColors: true, so give it its own material
  // (a shared material turns every mesh without colours black or grey).
  kit.bakeAO = (g, { strength = 0.35, height = null } = {}) => {
    g.computeBoundingBox();
    const p = g.attributes.position, n = g.attributes.normal, bb = g.boundingBox;
    const span = height || Math.max(1e-6, bb.max.y - bb.min.y), col = new Float32Array(p.count * 3);
    for (let i = 0; i < p.count; i++) {
      const t = Math.min(1, (p.getY(i) - bb.min.y) / span), down = n ? Math.max(0, -n.getY(i)) : 0;
      const v = 1 - strength * (1 - t) ** 2 - strength * 0.5 * down;
      col[i * 3] = col[i * 3 + 1] = col[i * 3 + 2] = v;
    }
    g.setAttribute('color', new THREE.BufferAttribute(col, 3));
    return g;
  };

  // Place an object so its lowest point rests on y = groundY.
  kit.ground = (object, groundY = 0) => {
    object.updateMatrixWorld(true);
    const box = new THREE.Box3().setFromObject(object);
    object.position.y += groundY - box.min.y; object.updateMatrixWorld(true);
    return object;
  };

  // Studio for looking at a single model: environment, key/fill/rim, ground
  // with contact shadow. Returns the lights so a page can adjust them.
  kit.studio = (renderer, scene, { RoomEnvironment, size = 4, background = 0xd9dbe0 } = {}) => {
    if (RoomEnvironment) scene.environment = new THREE.PMREMGenerator(renderer).fromScene(new RoomEnvironment(), 0.04).texture;
    scene.background = new THREE.Color(background);
    renderer.shadowMap.enabled = true; renderer.shadowMap.type = THREE.PCFShadowMap;
    const key = new THREE.DirectionalLight(0xfff1e0, 2.6); key.position.set(size * 1.2, size * 2, size * 1.4);
    key.castShadow = true; key.shadow.mapSize.set(2048, 2048); key.shadow.radius = 3; key.shadow.normalBias = 0.02;
    Object.assign(key.shadow.camera, { left: -size, right: size, top: size, bottom: -size, near: 0.1, far: size * 8 });
    const fill = new THREE.HemisphereLight(0xcfe0ff, 0x6a5c4e, 0.6);
    const rim = new THREE.DirectionalLight(0xcfe0ff, 1.2); rim.position.set(-size * 1.5, size, -size * 1.5);
    const floor = new THREE.Mesh(new THREE.CircleGeometry(size * 3, 64), new THREE.MeshStandardMaterial({ color: background, roughness: 0.95 }));
    floor.rotation.x = -Math.PI / 2; floor.receiveShadow = true; floor.name = 'studio-floor';
    scene.add(key, fill, rim, floor);
    return { key, fill, rim, floor };
  };

  // Camera presets around a model's bounds: front, three-quarter, side,
  // back, top and a close-up. Use with __atlas3d.setState({ view }).
  kit.views = (object, camera, { fov = 35, margin = 1.0 } = {}) => {
    const box = new THREE.Box3().setFromObject(object), c = box.getCenter(new THREE.Vector3());
    const r = box.getBoundingSphere(new THREE.Sphere()).radius;
    const dist = (r / Math.sin(THREE.MathUtils.degToRad(fov) / 2)) * margin;
    const dir = { front: [0, 0.15, 1], threeQuarter: [0.75, 0.35, 0.75], side: [1, 0.1, 0], back: [-0.2, 0.2, -1], top: [0.01, 1, 0.01], closeUp: [0.5, 0.25, 0.6] };
    const views = {};
    for (const [name, d] of Object.entries(dir)) {
      const v = new THREE.Vector3(...d).normalize().multiplyScalar(name === 'closeUp' ? dist * 0.45 : dist);
      views[name] = { position: c.clone().add(v), target: name === 'closeUp' ? c.clone().add(new THREE.Vector3(0, r * 0.2, 0)) : c.clone() };
    }
    // Frame the bounds: project the box corners, re-centre on their screen
    // extent and move closer or further until they fill about 80 percent.
    const corners = [];
    for (const x of [box.min.x, box.max.x]) for (const y of [box.min.y, box.max.y]) for (const z of [box.min.z, box.max.z]) corners.push(new THREE.Vector3(x, y, z));
    views.apply = (name) => {
      const v = views[name]; if (!v) throw new Error('unknown view ' + name);
      camera.fov = fov; camera.updateProjectionMatrix();
      const target = v.target.clone(), offset = v.position.clone().sub(v.target);
      for (let i = 0; i < 4 && name !== 'closeUp'; i++) {
        camera.position.copy(target).add(offset); camera.lookAt(target); camera.updateMatrixWorld();
        let x0 = Infinity, x1 = -Infinity, y0 = Infinity, y1 = -Infinity;
        for (const c of corners) { const p = c.clone().project(camera); x0 = Math.min(x0, p.x); x1 = Math.max(x1, p.x); y0 = Math.min(y0, p.y); y1 = Math.max(y1, p.y); }
        const right = new THREE.Vector3().setFromMatrixColumn(camera.matrixWorld, 0), up = new THREE.Vector3().setFromMatrixColumn(camera.matrixWorld, 1);
        const d = offset.length(), halfH = Math.tan(THREE.MathUtils.degToRad(fov) / 2) * d, halfW = halfH * camera.aspect;
        target.addScaledVector(right, ((x0 + x1) / 2) * halfW).addScaledVector(up, ((y0 + y1) / 2) * halfH);
        offset.multiplyScalar(Math.max((x1 - x0) / 2, (y1 - y0) / 2) / (0.8 * margin));
      }
      camera.position.copy(target).add(offset); camera.lookAt(target); camera.updateMatrixWorld();
      return name;
    };
    return views;
  };

  // Model checks for installAtlas3D({ checks: kit.checks(model) }):
  // floating parts, parts sunk through the ground, parts fully inside
  // another part, faceted curved surfaces, degenerate triangles, size.
  kit.checks = (model, { groundY = 0, tolerance = 0.01, expectSize = null, minTriangles = 0 } = {}) => {
    const parts = () => {
      const out = []; model.updateMatrixWorld(true);
      model.traverse((o) => { if (o.isMesh && o.visible && o.name !== 'studio-floor') out.push({ o, box: new THREE.Box3().setFromObject(o) }); });
      return out;
    };
    const near = (a, b) => a.box.clone().expandByScalar(tolerance).intersectsBox(b.box);
    return {
      model_connected: () => {
        const ps = parts(); if (!ps.length) return { ok: false, detail: 'no visible meshes in the model' };
        const grounded = (p) => p.box.min.y <= groundY + tolerance;
        const seen = new Set(), queue = ps.filter(grounded); queue.forEach((p) => seen.add(p));
        while (queue.length) { const p = queue.pop(); for (const q of ps) if (!seen.has(q) && near(p, q)) { seen.add(q); queue.push(q); } }
        const floating = ps.filter((p) => !seen.has(p)).map((p) => p.o.name || p.o.type);
        return { ok: floating.length === 0, detail: floating.length ? 'not connected to the ground or another part: ' + floating.slice(0, 8).join(', ') : `${ps.length} parts connected` };
      },
      model_not_sunk: () => {
        const sunk = parts().filter((p) => p.box.min.y < groundY - 0.02 && p.box.max.y < groundY + 0.02).map((p) => p.o.name || p.o.type);
        return { ok: sunk.length === 0, detail: sunk.length ? 'below the ground: ' + sunk.join(', ') : '' };
      },
      // A part is hidden when rays from its surface points, cast in every
      // direction, all hit another opaque part: it is enclosed and never
      // seen (wasted triangles, or z-fighting where it pokes through). A
      // bulb under an open shade is not hidden, because rays escape
      // through the opening.
      model_no_hidden_parts: () => {
        const ps = parts(), opaque = ps.filter((p) => !(Array.isArray(p.o.material) ? p.o.material.every((m) => m.transparent) : p.o.material.transparent)).map((p) => p.o);
        const mats = new Map();
        for (const o of opaque) for (const m of [].concat(o.material)) if (!mats.has(m)) { mats.set(m, m.side); m.side = THREE.DoubleSide; }
        const dirs = []; const golden = Math.PI * (3 - Math.sqrt(5));
        for (let i = 0; i < 26; i++) { const y = 1 - (i + 0.5) * 2 / 26, r = Math.sqrt(1 - y * y); dirs.push(new THREE.Vector3(Math.cos(golden * i) * r, y, Math.sin(golden * i) * r)); }
        const ray = new THREE.Raycaster(), origin = new THREE.Vector3(), hidden = [];
        const size = new THREE.Vector3();
        try {
          for (const p of ps) {
            if (p.o.isInstancedMesh) continue;
            const pos = p.o.geometry.attributes.position; if (!pos || !pos.count) continue;
            const others = opaque.filter((o) => o !== p.o); if (!others.length) continue;
            const eps = Math.max(1e-4, p.box.getSize(size).length() * 1e-3);
            const samples = Math.min(12, pos.count), step = pos.count / samples;
            let seen = false;
            for (let s = 0; s < samples && !seen; s++) {
              origin.fromBufferAttribute(pos, Math.floor(s * step)).applyMatrix4(p.o.matrixWorld);
              for (const d of dirs) {
                if (d.y < -0.2 && origin.y <= groundY + eps * 4) continue;
                ray.set(origin.clone().addScaledVector(d, eps), d);
                if (!ray.intersectObjects(others, false).length) { seen = true; break; }
              }
            }
            if (!seen) hidden.push(p.o.name || p.o.type);
          }
        } finally {
          for (const [m, side] of mats) m.side = side;
        }
        return { ok: hidden.length === 0, detail: hidden.length ? 'enclosed by other parts, never visible (wasted, or z-fighting): ' + hidden.slice(0, 8).join(', ') : '' };
      },
      model_geometry_clean: () => {
        let degenerate = 0, tris = 0; const a = new THREE.Vector3(), b = new THREE.Vector3(), c = new THREE.Vector3();
        model.traverse((o) => {
          if (!o.isMesh) return; const g = o.geometry, p = g.attributes.position, idx = g.index;
          const n = idx ? idx.count / 3 : p.count / 3; tris += n;
          for (let t = 0; t < Math.min(n, 20000); t++) {
            const i0 = idx ? idx.getX(t * 3) : t * 3, i1 = idx ? idx.getX(t * 3 + 1) : t * 3 + 1, i2 = idx ? idx.getX(t * 3 + 2) : t * 3 + 2;
            a.fromBufferAttribute(p, i0); b.fromBufferAttribute(p, i1); c.fromBufferAttribute(p, i2);
            // Coincident vertices (lathe and sphere poles) are harmless;
            // three distinct points on one line are a modelling error.
            if (a.distanceToSquared(b) < 1e-14 || b.distanceToSquared(c) < 1e-14 || a.distanceToSquared(c) < 1e-14) continue;
            if (b.clone().sub(a).cross(c.clone().sub(a)).lengthSq() < 1e-16) degenerate++;
          }
        });
        const ok = tris >= minTriangles && degenerate / Math.max(1, tris) < 0.02;
        return { ok, detail: `${tris | 0} triangles, ${degenerate} degenerate` + (tris < minTriangles ? `, below the ${minTriangles} detail target` : '') };
      },
      model_size: () => {
        if (!expectSize) return true;
        const s = new THREE.Box3().setFromObject(model).getSize(new THREE.Vector3()).toArray();
        const bad = s.map((v, i) => expectSize[i] && Math.abs(v - expectSize[i]) / expectSize[i] > 0.15);
        return { ok: !bad.includes(true), detail: `size ${s.map((v) => v.toFixed(2)).join(' x ')} m, expected ${expectSize.join(' x ')} m` };
      },
    };
  };

  return kit;
}
