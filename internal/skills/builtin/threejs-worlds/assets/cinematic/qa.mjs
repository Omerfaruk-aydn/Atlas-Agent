import * as THREE from 'three';

export function withinRenderBudget(calls, triangles, { maxCalls = 320, maxTriangles } = {}) {
  return calls <= maxCalls && (maxTriangles === undefined || triangles <= maxTriangles);
}

// Report scene health at the current deterministic frame.
export function installQA(runtime, errors, budget = {}) {
  const { renderer, scene, camera } = runtime;
  let t = 0, view = runtime.status().shot;
  const report = () => {
    renderer.info.autoReset = false;
    renderer.info.reset();
    try { runtime.renderAt(t); } catch { /* Report the recorded render error below. */ }
    const gl = renderer.getContext(), w = gl.drawingBufferWidth, h = gl.drawingBufferHeight;
    const pixels = new Uint8Array(w * h * 4);
    gl.readPixels(0, 0, w, h, gl.RGBA, gl.UNSIGNED_BYTE, pixels);
    let sum = 0, sum2 = 0, n = 0;
    const stride = Math.max(1, Math.floor(Math.sqrt(w * h / 20000)));
    for (let y = 0; y < h; y += stride) for (let x = 0; x < w; x += stride) {
      const i = (y * w + x) * 4, l = .2126 * pixels[i] + .7152 * pixels[i + 1] + .0722 * pixels[i + 2];
      sum += l; sum2 += l * l; n++;
    }
    const std = Math.sqrt(Math.max(0, sum2 / n - (sum / n) ** 2));
    const failed = [], details = {};
    const check = (ok, key, detail) => { if (!ok) { failed.push(key); details[key] = detail; } };
    check(std >= 3, 'nonblank', `luminance deviation ${std.toFixed(2)}`);
    check(!errors.length, 'console_errors', errors[0]);
    const status = runtime.status();
    check(!status.renderError, 'render_error', status.renderError);
    check(status.pendingAssets === 0, 'assets_pending', `${status.pendingAssets} asset(s) still loading`);
    check(status.assetErrors.length === 0, 'asset_errors', status.assetErrors.map(e => `${e.kind}: ${e.message}`).join('; '));
    check(renderer.outputColorSpace === THREE.SRGBColorSpace && renderer.toneMapping !== THREE.NoToneMapping, 'colour_pipeline', 'sRGB and tone mapping required');
    check(!!scene.environment || scene.children.some(o => o.isLight && o.intensity > 0), 'lighting', 'light or environment required');
    let finite = true, visible = false;
    camera.updateMatrixWorld();
    const frustum = new THREE.Frustum().setFromProjectionMatrix(new THREE.Matrix4().multiplyMatrices(camera.projectionMatrix, camera.matrixWorldInverse));
    scene.traverseVisible(o => {
      if (!o.isMesh || !o.geometry) return;
      const p = o.geometry.getAttribute('position');
      if (p) for (let i = 0; i < p.array.length; i++) if (!Number.isFinite(p.array[i])) { finite = false; break; }
      if (!o.geometry.boundingSphere) o.geometry.computeBoundingSphere();
      if (o.geometry.boundingSphere && frustum.intersectsSphere(o.geometry.boundingSphere.clone().applyMatrix4(o.matrixWorld))) visible = true;
    });
    check(finite, 'geometry_nan', 'non-finite vertex');
    check(visible, 'in_view', 'no mesh in camera frustum');
    const rect = renderer.domElement.getBoundingClientRect();
    check(rect.width > 0 && rect.height > 0 && Math.abs(rect.width - w / renderer.getPixelRatio()) < 2 && Math.abs(rect.height - h / renderer.getPixelRatio()) < 2, 'viewport_fit', 'canvas and drawing buffer differ');
    const overlay = [...document.querySelectorAll('body *')].some(el => {
      if (el === renderer.domElement || el.contains(renderer.domElement) || /^(SCRIPT|STYLE)$/.test(el.tagName)) return false;
      const r = el.getBoundingClientRect(), s = getComputedStyle(el);
      return r.width * r.height >= rect.width * rect.height * .5 && s.display !== 'none' && s.visibility !== 'hidden' && +s.opacity > .05;
    });
    check(!overlay, 'overlay_cleared', 'large overlay covers canvas');
    const { calls, triangles } = renderer.info.render;
    check(withinRenderBudget(calls, triangles, budget), 'budget', `${calls} calls / ${triangles} triangles`);
    return { atlas3d: 1, ok: !failed.length, failed, details, warnings: [], renderer: { calls, triangles }, pixels: { lumStd: std }, state: { t: status.time, view: status.shot, duration: runtime.duration, fps: runtime.fps, renders: status.renders }, assets: { pending: status.pendingAssets, loaded: status.loadedAssets, errors: status.assetErrors } };
  };
  const ready = (async () => { for (let i = 0; i < 3; i++) { runtime.renderAt(t); await new Promise(requestAnimationFrame); } return true; })();
  window.__atlas3d = { ready, report, setState(state = {}) { if (state.view !== undefined) { runtime.setShot(state.view); view = state.view; } if (state.t !== undefined) t = Number(state.t); return report(); } };
  return window.__atlas3d;
}
