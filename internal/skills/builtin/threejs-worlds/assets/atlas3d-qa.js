// Atlas 3D QA hook. Copy this function verbatim into the page's module script
// (source: atlas://skills/threejs-worlds/assets/atlas3d-qa.js), then call
//   installAtlas3D({ THREE, renderer, scene, camera, render, setState, checks })
// window.__atlas3d.report() returns {"atlas3d":1,"ok":..., "failed":[...]}.
function installAtlas3D(opts) {
  const { THREE, renderer, scene } = opts;
  const camera = () => (typeof opts.camera === 'function' ? opts.camera() : opts.camera);
  const render = opts.render || (() => renderer.render(scene, camera()));
  const budget = Object.assign({ calls: 150, triangles: 1500000 }, opts.budget || {});
  const errors = [];
  const keep = (m) => { if (errors.length < 50) errors.push(String(m).slice(0, 300)); };
  const consoleError = console.error.bind(console);
  console.error = (...a) => { keep(a.map((x) => (x && x.message) || x).join(' ')); consoleError(...a); };
  addEventListener('error', (e) => keep(e.message || e));
  addEventListener('unhandledrejection', (e) => keep('unhandled rejection: ' + ((e.reason && e.reason.message) || e.reason)));
  let frames = 0;
  let state = {};
  const tick = () => { frames++; if (frames < 4) requestAnimationFrame(tick); };
  requestAnimationFrame(tick);

  const lit = (m) => m && (m.isMeshStandardMaterial || m.isMeshLambertMaterial || m.isMeshPhongMaterial || m.isMeshToonMaterial);
  const mats = (o) => (Array.isArray(o.material) ? o.material : [o.material]).filter(Boolean);

  function pixels() {
    const gl = renderer.getContext();
    const w = gl.drawingBufferWidth, h = gl.drawingBufferHeight;
    const buf = new Uint8Array(w * h * 4);
    gl.readPixels(0, 0, w, h, gl.RGBA, gl.UNSIGNED_BYTE, buf);
    const gx = 96, gy = 54, counts = new Map();
    let n = 0, sum = 0, sum2 = 0, edges = 0, pairs = 0, dark = 0, bright = 0;
    const lum = new Float32Array(gx * gy);
    for (let j = 0; j < gy; j++) {
      for (let i = 0; i < gx; i++) {
        const x = Math.floor(((i + 0.5) / gx) * w), y = Math.floor(((j + 0.5) / gy) * h);
        const k = (y * w + x) * 4, r = buf[k], g = buf[k + 1], b = buf[k + 2];
        const l = 0.2126 * r + 0.7152 * g + 0.0722 * b;
        lum[j * gx + i] = l; n++; sum += l; sum2 += l * l;
        if (l < 12) dark++;
        if (l > 245) bright++;
        const key = (r >> 4) << 8 | (g >> 4) << 4 | (b >> 4);
        counts.set(key, (counts.get(key) || 0) + 1);
        if (i > 0) { pairs++; if (Math.abs(l - lum[j * gx + i - 1]) > 12) edges++; }
        if (j > 0) { pairs++; if (Math.abs(l - lum[(j - 1) * gx + i]) > 12) edges++; }
      }
    }
    let entropy = 0, dominant = 0;
    for (const c of counts.values()) { const p = c / n; entropy -= p * Math.log2(p); dominant = Math.max(dominant, p); }
    const sorted = Array.from(lum).sort((a, b) => a - b);
    const mean = sum / n;
    return {
      lumMean: +mean.toFixed(1), lumStd: +Math.sqrt(Math.max(0, sum2 / n - mean * mean)).toFixed(1),
      contrast: +(sorted[Math.floor(n * 0.95)] - sorted[Math.floor(n * 0.05)]).toFixed(1),
      entropy: +entropy.toFixed(2), dominant: +dominant.toFixed(2), edgeDensity: +(edges / pairs).toFixed(3),
      blackRatio: +(dark / n).toFixed(2), whiteRatio: +(bright / n).toFixed(2),
    };
  }

  function report() {
    const checks = {};
    const add = (name, ok, detail, advisory) => { checks[name] = { ok: !!ok, detail: detail || '', advisory: !!advisory }; };
    const cam = camera();
    const gl = renderer.getContext();
    add('context', gl && !gl.isContextLost(), gl ? '' : 'no WebGL context');
    const info = renderer.info, autoReset = info.autoReset;
    let renderError = '';
    info.autoReset = false; info.reset();
    try { render(); } catch (e) { renderError = String((e && e.message) || e); }
    const glErr = gl && typeof gl.getError === 'function' ? gl.getError() : 0;
    const counts = { calls: info.render.calls, triangles: info.render.triangles, geometries: info.memory.geometries, textures: info.memory.textures, programs: (info.programs || []).length };
    try { render(); } catch (_) {}
    const memLeak = info.memory.geometries > counts.geometries || info.memory.textures > counts.textures;
    info.autoReset = autoReset;
    add('render', !renderError, renderError);
    add('webgl_errors', !gl || glErr === gl.NO_ERROR, glErr ? `gl.getError()=0x${glErr.toString(16)}` : '');
    add('memory_stability', !memLeak, memLeak ? `GPU memory grew per frame (geom ${counts.geometries}->${info.memory.geometries}, tex ${counts.textures}->${info.memory.textures})` : `${counts.geometries} geom, ${counts.textures} tex`, true);
    let px = null;
    try { px = pixels(); } catch (e) { add('pixels', false, String(e)); }
    if (px) {
      add('nonblank', px.lumStd > 3 && px.dominant < 0.97, `lumStd ${px.lumStd}, dominant colour ${px.dominant}`);
      add('clipping', px.blackRatio <= 0.90 && px.whiteRatio <= 0.35, `blackRatio ${px.blackRatio}, whiteRatio ${px.whiteRatio}`, true);
      add('detail', px.entropy >= 3 && px.dominant <= 0.6 && px.edgeDensity >= 0.03, `entropy ${px.entropy} bits, dominant ${px.dominant}, edges ${px.edgeDensity}`, true);
      add('exposure', px.lumMean > 18 && px.lumMean < 235 && px.contrast > 40, `mean ${px.lumMean}, p95-p5 ${px.contrast}`, true);
    }
    const broken = [], frustum = new THREE.Frustum(), sphere = new THREE.Sphere();
    frustum.setFromProjectionMatrix(new THREE.Matrix4().multiplyMatrices(cam.projectionMatrix, cam.matrixWorldInverse));
    let meshes = 0, inView = 0, litCount = 0, lights = 0, ambientOnly = true, canvasTex = 0;
    const bounds = new THREE.Box3();
    scene.updateMatrixWorld();
    scene.traverse((o) => {
      if (o.isLight) { lights++; if (!o.isAmbientLight) ambientOnly = false; }
      if (!(o.isMesh || o.isPoints || o.isLine) || !o.geometry) return;
      meshes++;
      const g = o.geometry;
      if (o.isInstancedMesh) { o.computeBoundingSphere(); sphere.copy(o.boundingSphere); } else { if (!g.boundingSphere) g.computeBoundingSphere(); sphere.copy(g.boundingSphere); }
      if (!Number.isFinite(sphere.radius) || !Number.isFinite(sphere.center.x)) { if (broken.length < 8) broken.push(o.name || o.type); return; }
      sphere.applyMatrix4(o.matrixWorld);
      if (o.visible && sphere.radius > 0 && frustum.intersectsSphere(sphere)) inView++;
      if (o.visible && sphere.radius < 1e5) bounds.expandByPoint(sphere.center);
      for (const m of mats(o)) {
        if (lit(m)) litCount++;
        if (m.vertexColors && !g.attributes.color && !o.isInstancedMesh && broken.length < 8) broken.push((o.name || o.type) + ' (vertexColors without a colour attribute)');
        if (m.map && m.map.isCanvasTexture && m.map.colorSpace !== THREE.SRGBColorSpace) canvasTex++;
      }
    });
    add('geometry', broken.length === 0, broken.length ? 'broken: ' + broken.join(', ') : `${meshes} drawables`);
    add('in_view', inView > 0, `${inView} of ${meshes} drawables intersect the camera frustum`);
    add('console_errors', errors.length === 0, errors.slice(-3).join(' | '));
    add('color_output', renderer.outputColorSpace === THREE.SRGBColorSpace, 'outputColorSpace ' + renderer.outputColorSpace);
    add('canvas_texture_color', canvasTex === 0, canvasTex ? `${canvasTex} colour canvas texture(s) not in SRGBColorSpace` : '', true);
    add('tone_mapping', renderer.toneMapping !== THREE.NoToneMapping || !!opts.toneMappedInPost, 'renderer.toneMapping ' + renderer.toneMapping, true);
    add('lighting', litCount === 0 || (lights > 0 && !ambientOnly) || !!scene.environment, litCount && ambientOnly ? 'lit materials with only ambient light and no environment map' : `${lights} light(s), environment ${!!scene.environment}`);
    // A resize handler that misses the camera or the drawing buffer shows a
    // stretched or blurred scene once the window is not its first size.
    const el = renderer.domElement, cw = el.clientWidth, ch = el.clientHeight;
    if (cw > 0 && ch > 0) {
      const issues = [];
      if (cam.isPerspectiveCamera && Math.abs(cam.aspect - cw / ch) > 0.02 * (cw / ch)) issues.push(`camera.aspect ${cam.aspect.toFixed(3)} but canvas ${cw}x${ch} (${(cw / ch).toFixed(3)})`);
      const bw = gl.drawingBufferWidth / renderer.getPixelRatio();
      if (Math.abs(bw - cw) > Math.max(2, cw * 0.05)) issues.push(`drawing buffer ${gl.drawingBufferWidth}px for a ${cw}px canvas`);
      if (el.getBoundingClientRect().right > innerWidth + 1 || document.documentElement.scrollWidth > innerWidth + 1) issues.push('page wider than the window');
      add('viewport_fit', issues.length === 0, issues.join('; ') || `${cw}x${ch}`);
    }
    add('budget', counts.calls <= budget.calls && counts.triangles <= budget.triangles, `${counts.calls} draw calls (max ${budget.calls}), ${counts.triangles} triangles (max ${budget.triangles})`);
    const span = bounds.isEmpty() ? 0 : bounds.getSize(new THREE.Vector3()).length();
    add('framing', meshes === 0 || span > 0.01, bounds.isEmpty() ? 'empty bounds' : `span ${span.toFixed(2)}, minY ${bounds.min.y.toFixed(2)}`, true);
    for (const [name, fn] of Object.entries(opts.checks || {})) {
      try {
        const r = fn();
        if (r && typeof r === 'object') add(name, r.ok, r.detail); else add(name, r === true, r === true ? '' : 'returned ' + JSON.stringify(r));
      } catch (e) { add(name, false, 'threw: ' + ((e && e.message) || e)); }
    }
    const failed = Object.keys(checks).filter((k) => !checks[k].ok && !checks[k].advisory);
    const warnings = Object.keys(checks).filter((k) => !checks[k].ok && checks[k].advisory);
    const size = bounds.isEmpty() ? null : bounds.getSize(new THREE.Vector3()).toArray().map((v) => +v.toFixed(1));
    const details = {};
    for (const k of [...failed, ...warnings]) details[k] = checks[k].detail;
    const passed = Object.keys(checks).filter((k) => checks[k].ok);
    return { atlas3d: 1, ok: failed.length === 0, failed, warnings, details, passed, renderer: counts, pixels: px, sceneSize: size,
      canvas: { width: gl.drawingBufferWidth, height: gl.drawingBufferHeight, dpr: renderer.getPixelRatio() }, state, errors: errors.slice(-10) };
  }

  window.__atlas3d = {
    get ready() { return frames >= 3 && (!opts.isReady || !!opts.isReady()); },
    get state() { return state; },
    // The page receives only the keys of this call, so an earlier
    // { time: 400 } is not applied again after a later { view: 'street' }.
    // state keeps the merged keys for the report.
    setState(s) { s = s || {}; state = Object.assign({}, state, s); if (opts.setState) opts.setState(s, state); render(); return state; },
    report,
  };
  return window.__atlas3d;
}
