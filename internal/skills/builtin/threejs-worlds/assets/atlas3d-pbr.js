// Atlas 3D Procedural PBR Texture Set Generator (three.js r187).
// Generates matched map (SRGBColorSpace), normalMap (Sobel, NoColorSpace),
// roughnessMap (NoColorSpace), and aoMap (NoColorSpace) from a deterministic
// multi-octave FBM/Worley height field so materials have true surface depth.
export function createPBRTextureSet(THREE, preset = 'limestone', opts = {}) {
  const size = opts.size || 512;
  const seed = (opts.seed >>> 0) || 0x9e3779b9;
  const repeat = opts.repeat || [2, 2];

  const palettes = {
    limestone: { a: [196, 189, 174], b: [148, 140, 126], roughMin: 0.72, roughMax: 0.94, strength: 2.4, mode: 'stone' },
    basalt:    { a: [62, 66, 74],    b: [34, 37, 43],    roughMin: 0.65, roughMax: 0.92, strength: 3.1, mode: 'rock' },
    agedBrass: { a: [186, 152, 86],  b: [88, 108, 92],   roughMin: 0.24, roughMax: 0.58, strength: 1.4, mode: 'metal' },
    timber:    { a: [122, 86, 56],   b: [74, 49, 30],    roughMin: 0.62, roughMax: 0.88, strength: 2.0, mode: 'wood' },
    stucco:    { a: [216, 208, 194], b: [182, 172, 156], roughMin: 0.78, roughMax: 0.96, strength: 1.5, mode: 'fbm' },
    slate:     { a: [72, 82, 96],    b: [44, 51, 62],    roughMin: 0.52, roughMax: 0.82, strength: 2.2, mode: 'stone' },
  };
  const cfg = palettes[preset] || palettes.limestone;

  function mulberry32(s) {
    let a = s >>> 0;
    return function () {
      a |= 0;
      a = (a + 0x6d2b79f5) | 0;
      let t = Math.imul(a ^ (a >>> 15), 1 | a);
      t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }

  const rng = mulberry32(seed);
  const perm = new Uint8Array(512);
  const p = new Uint8Array(256);
  for (let i = 0; i < 256; i++) p[i] = i;
  for (let i = 255; i > 0; i--) {
    const j = Math.floor(rng() * (i + 1));
    const tmp = p[i]; p[i] = p[j]; p[j] = tmp;
  }
  for (let i = 0; i < 512; i++) perm[i] = p[i & 255];

  const fade = (t) => t * t * t * (t * (t * 6 - 15) + 10);
  const lerp = (a, b, t) => a + (b - a) * t;
  function grad(hash, x, y) {
    const h = hash & 7;
    const u = h < 4 ? x : y;
    const v = h < 4 ? y : x;
    return ((h & 1) ? -u : u) + ((h & 2) ? -2.0 * v : 2.0 * v);
  }
  function noise2D(x, y, period) {
    const xi0 = ((Math.floor(x) % period) + period) % period;
    const yi0 = ((Math.floor(y) % period) + period) % period;
    const xi1 = (xi0 + 1) % period;
    const yi1 = (yi0 + 1) % period;
    const xf = x - Math.floor(x);
    const yf = y - Math.floor(y);
    const u = fade(xf);
    const v = fade(yf);
    const aa = perm[perm[xi0 & 255] + (yi0 & 255)];
    const ab = perm[perm[xi0 & 255] + (yi1 & 255)];
    const ba = perm[perm[xi1 & 255] + (yi0 & 255)];
    const bb = perm[perm[xi1 & 255] + (yi1 & 255)];
    const x1 = lerp(grad(aa, xf, yf), grad(ba, xf - 1, yf), u);
    const x2 = lerp(grad(ab, xf, yf - 1), grad(bb, xf - 1, yf - 1), u);
    return 0.5 + 0.25 * lerp(x1, x2, v);
  }
  function fbm(u, v, baseFreq, octaves = 5) {
    let val = 0, amp = 0.5, freq = baseFreq, norm = 0;
    for (let o = 0; o < octaves; o++) {
      val += amp * noise2D(u * freq, v * freq, freq);
      norm += amp;
      amp *= 0.5;
      freq *= 2;
    }
    return val / norm;
  }

  const height = new Float32Array(size * size);
  for (let y = 0; y < size; y++) {
    const v = y / size;
    for (let x = 0; x < size; x++) {
      const u = x / size;
      let h = fbm(u, v, 8, 5);
      if (cfg.mode === 'wood') {
        const grain = Math.sin((u * 14 + fbm(u, v, 4, 3) * 2.2) * Math.PI * 2) * 0.5 + 0.5;
        h = h * 0.45 + grain * 0.55;
      } else if (cfg.mode === 'stone') {
        const row = Math.floor(v * 6);
        const shift = (row % 2) * 0.5;
        const fy = (v * 6) % 1;
        const fx = ((u * 4 + shift) % 1 + 1) % 1;
        const edge = Math.min(Math.min(fx, 1 - fx), Math.min(fy, 1 - fy));
        const mortarMask = Math.min(1, edge / 0.055);
        h = h * (0.45 + 0.55 * mortarMask);
      } else if (cfg.mode === 'rock') {
        const ridge = 1.0 - Math.abs(fbm(u, v, 6, 4) * 2.0 - 1.0);
        h = h * 0.5 + ridge * 0.5;
      }
      height[y * size + x] = Math.max(0, Math.min(1, h));
    }
  }

  const makeCanvas = () => {
    const c = document.createElement('canvas');
    c.width = size;
    c.height = size;
    return c;
  };
  const colCanvas = makeCanvas();
  const nrmCanvas = makeCanvas();
  const rghCanvas = makeCanvas();
  const aoCanvas = makeCanvas();

  const colCtx = colCanvas.getContext('2d');
  const nrmCtx = nrmCanvas.getContext('2d');
  const rghCtx = rghCanvas.getContext('2d');
  const aoCtx = aoCanvas.getContext('2d');

  const colImg = colCtx.createImageData(size, size);
  const nrmImg = nrmCtx.createImageData(size, size);
  const rghImg = rghCtx.createImageData(size, size);
  const aoImg = aoCtx.createImageData(size, size);

  const sampleH = (x, y) => height[((y + size) % size) * size + ((x + size) % size)];

  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      const idx = (y * size + x) * 4;
      const h = height[y * size + x];
      const t = Math.max(0, Math.min(1, h));

      colImg.data[idx]     = Math.round(lerp(cfg.b[0], cfg.a[0], t));
      colImg.data[idx + 1] = Math.round(lerp(cfg.b[1], cfg.a[1], t));
      colImg.data[idx + 2] = Math.round(lerp(cfg.b[2], cfg.a[2], t));
      colImg.data[idx + 3] = 255;

      const rVal = Math.round(lerp(cfg.roughMax, cfg.roughMin, t) * 255);
      rghImg.data[idx] = rghImg.data[idx + 1] = rghImg.data[idx + 2] = rVal;
      rghImg.data[idx + 3] = 255;

      const aoVal = Math.round(lerp(0.55, 1.0, Math.pow(t, 0.7)) * 255);
      aoImg.data[idx] = aoImg.data[idx + 1] = aoImg.data[idx + 2] = aoVal;
      aoImg.data[idx + 3] = 255;

      const tl = sampleH(x - 1, y - 1), tc = sampleH(x, y - 1), tr = sampleH(x + 1, y - 1);
      const ml = sampleH(x - 1, y),                             mr = sampleH(x + 1, y);
      const bl = sampleH(x - 1, y + 1), bc = sampleH(x, y + 1), br = sampleH(x + 1, y + 1);
      const dx = (tr + 2 * mr + br - tl - 2 * ml - bl) * cfg.strength;
      const dy = (bl + 2 * bc + br - tl - 2 * tc - tr) * cfg.strength;
      const dz = 1.0;
      const inv = 1.0 / Math.hypot(dx, dy, dz);
      nrmImg.data[idx]     = Math.round(((-dx * inv) * 0.5 + 0.5) * 255);
      nrmImg.data[idx + 1] = Math.round(((-dy * inv) * 0.5 + 0.5) * 255);
      nrmImg.data[idx + 2] = Math.round(((dz * inv) * 0.5 + 0.5) * 255);
      nrmImg.data[idx + 3] = 255;
    }
  }

  colCtx.putImageData(colImg, 0, 0);
  nrmCtx.putImageData(nrmImg, 0, 0);
  rghCtx.putImageData(rghImg, 0, 0);
  aoCtx.putImageData(aoImg, 0, 0);

  const toTex = (canvas, colorSpace) => {
    const tex = new THREE.CanvasTexture(canvas);
    tex.colorSpace = colorSpace;
    tex.wrapS = THREE.RepeatWrapping;
    tex.wrapT = THREE.RepeatWrapping;
    tex.repeat.set(repeat[0], repeat[1]);
    tex.anisotropy = 8;
    tex.needsUpdate = true;
    return tex;
  };

  return {
    map: toTex(colCanvas, THREE.SRGBColorSpace),
    normalMap: toTex(nrmCanvas, THREE.NoColorSpace),
    roughnessMap: toTex(rghCanvas, THREE.NoColorSpace),
    aoMap: toTex(aoCanvas, THREE.NoColorSpace),
    dispose() {
      this.map.dispose();
      this.normalMap.dispose();
      this.roughnessMap.dispose();
      this.aoMap.dispose();
    },
  };
}
