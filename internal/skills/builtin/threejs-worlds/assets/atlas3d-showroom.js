/**
 * ATLAS-AGENT Three.js Interactive Showroom, Hotspot & Configurator Kit.
 *
 * Zero-dependency ES module (pass `THREE` from r187+):
 * - `createShowroomFloor`: glossy studio floor + soft radial contact shadow disc
 * - `createHotspotManager`: 3D-to-2D projected interactive HTML hotspot pins
 * - `createAnimationController`: AnimationMixer wrapper with clamp toggle for doors/hoods
 * - `createShowroomHUD`: minimal glassmorphism paint/camera/toggle configurator bar
 */

export function createShowroomFloor(THREE, opts = {}) {
  const {
    radius = 12,
    floorColor = 0x101318,
    roughness = 0.24,
    clearcoat = 0.85,
    clearcoatRoughness = 0.14,
    shadowRadius = 2.6,
    shadowOpacity = 0.72,
    y = 0,
  } = opts;

  const group = new THREE.Group();
  group.name = 'AtlasShowroomFloor';
  group.position.y = y;

  const discGeo = new THREE.CircleGeometry(radius, 96);
  discGeo.rotateX(-Math.PI / 2);
  const discMat = new THREE.MeshPhysicalMaterial({
    color: floorColor,
    roughness,
    metalness: 0.12,
    clearcoat,
    clearcoatRoughness,
    envMapIntensity: 0.9,
  });
  const floorMesh = new THREE.Mesh(discGeo, discMat);
  floorMesh.receiveShadow = true;
  group.add(floorMesh);

  // Soft radial contact shadow canvas texture.
  const canvas = document.createElement('canvas');
  canvas.width = 512;
  canvas.height = 512;
  const ctx = canvas.getContext('2d');
  const grad = ctx.createRadialGradient(256, 256, 28, 256, 256, 248);
  grad.addColorStop(0.0, `rgba(0,0,0,${shadowOpacity})`);
  grad.addColorStop(0.55, `rgba(0,0,0,${(shadowOpacity * 0.45).toFixed(3)})`);
  grad.addColorStop(1.0, 'rgba(0,0,0,0)');
  ctx.fillStyle = grad;
  ctx.fillRect(0, 0, 512, 512);

  const shadowTex = new THREE.CanvasTexture(canvas);
  const shadowGeo = new THREE.PlaneGeometry(shadowRadius * 2, shadowRadius * 2);
  shadowGeo.rotateX(-Math.PI / 2);
  const shadowMat = new THREE.MeshBasicMaterial({
    map: shadowTex,
    transparent: true,
    depthWrite: false,
  });
  const shadowMesh = new THREE.Mesh(shadowGeo, shadowMat);
  shadowMesh.position.y = 0.002;
  group.add(shadowMesh);

  return {
    group,
    floorMesh,
    shadowMesh,
    dispose() {
      discGeo.dispose();
      discMat.dispose();
      shadowGeo.dispose();
      shadowMat.dispose();
      shadowTex.dispose();
    },
  };
}

export function createHotspotManager(THREE, { camera, domElement, container = document.body } = {}) {
  const overlay = document.createElement('div');
  overlay.style.cssText = 'position:absolute;inset:0;pointer-events:none;overflow:hidden;z-index:20;';
  const host = container || (domElement && domElement.parentElement) || document.body;
  if (getComputedStyle(host).position === 'static') {
    host.style.position = 'relative';
  }
  host.appendChild(overlay);

  const items = [];
  const proj = new THREE.Vector3();

  function addHotspot({ id, label, position, onClick }) {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.dataset.hotspotId = id || '';
    btn.textContent = label || '+';
    btn.style.cssText = [
      'position:absolute',
      'transform:translate(-50%,-50%)',
      'pointer-events:auto',
      'padding:5px 10px',
      'border-radius:999px',
      'border:1px solid rgba(255,255,255,0.35)',
      'background:rgba(15,18,24,0.78)',
      'backdrop-filter:blur(8px)',
      'color:#f4f6f8',
      'font:600 11px/1.2 system-ui,sans-serif',
      'cursor:pointer',
      'transition:transform 0.15s ease,background 0.15s ease',
    ].join(';');
    btn.addEventListener('mouseenter', () => {
      btn.style.background = 'rgba(220,38,38,0.88)';
    });
    btn.addEventListener('mouseleave', () => {
      btn.style.background = 'rgba(15,18,24,0.78)';
    });
    if (typeof onClick === 'function') {
      btn.addEventListener('click', (e) => {
        e.stopPropagation();
        onClick(id);
      });
    }
    overlay.appendChild(btn);

    const posVec = position instanceof THREE.Vector3
      ? position.clone()
      : new THREE.Vector3(position[0], position[1], position[2]);
    items.push({ id, posVec, btn });
    return btn;
  }

  function update() {
    if (!camera || !domElement) return;
    const width = domElement.clientWidth || window.innerWidth;
    const height = domElement.clientHeight || window.innerHeight;
    for (const item of items) {
      proj.copy(item.posVec).project(camera);
      if (proj.z > 1 || proj.z < -1) {
        item.btn.style.display = 'none';
        continue;
      }
      const x = (proj.x * 0.5 + 0.5) * width;
      const y = (-proj.y * 0.5 + 0.5) * height;
      item.btn.style.display = 'block';
      item.btn.style.left = `${x.toFixed(1)}px`;
      item.btn.style.top = `${y.toFixed(1)}px`;
    }
  }

  function dispose() {
    overlay.remove();
    items.length = 0;
  }

  return { addHotspot, update, dispose, overlay };
}

export function createAnimationController(THREE, root, animations = []) {
  const mixer = new THREE.AnimationMixer(root);
  const actions = new Map();
  const states = new Map();

  for (const clip of animations) {
    const action = mixer.clipAction(clip);
    actions.set(clip.name, action);
    states.set(clip.name, false);
  }

  function listClips() {
    return Array.from(actions.keys());
  }

  function playClip(name, { loop = THREE.LoopRepeat, clamp = false, timeScale = 1 } = {}) {
    const action = actions.get(name);
    if (!action) return null;
    action.reset();
    action.setLoop(loop);
    action.clampWhenFinished = clamp;
    action.timeScale = timeScale;
    action.play();
    return action;
  }

  function toggleClip(name) {
    const action = actions.get(name);
    if (!action) return false;
    const isOpen = Boolean(states.get(name));
    action.setLoop(THREE.LoopOnce);
    action.clampWhenFinished = true;
    action.paused = false;
    action.timeScale = isOpen ? -1 : 1;
    if (isOpen && action.time === 0) {
      action.time = action.getClip().duration;
    }
    action.play();
    states.set(name, !isOpen);
    return !isOpen;
  }

  function update(dt) {
    mixer.update(dt);
  }

  return { mixer, listClips, playClip, toggleClip, update };
}

export function createShowroomHUD({
  title = 'ATLAS 3D Showroom',
  paints = [],
  presets = [],
  toggles = [],
  container = document.body,
} = {}) {
  const bar = document.createElement('div');
  bar.style.cssText = [
    'position:absolute',
    'left:50%',
    'bottom:18px',
    'transform:translateX(-50%)',
    'display:flex',
    'flex-wrap:wrap',
    'align-items:center',
    'gap:10px',
    'padding:8px 14px',
    'border-radius:14px',
    'background:rgba(12,15,20,0.76)',
    'backdrop-filter:blur(12px)',
    'border:1px solid rgba(255,255,255,0.14)',
    'color:#eef2f7',
    'font:500 12px/1.2 system-ui,sans-serif',
    'z-index:30',
  ].join(';');

  const labelEl = document.createElement('span');
  labelEl.textContent = title;
  labelEl.style.cssText = 'font-weight:700;letter-spacing:0.03em;margin-right:4px;opacity:0.9;';
  bar.appendChild(labelEl);

  for (const paint of paints) {
    const swatch = document.createElement('button');
    swatch.type = 'button';
    swatch.title = paint.name || 'Paint';
    swatch.style.cssText = `width:18px;height:18px;border-radius:50%;border:2px solid rgba(255,255,255,0.45);background:${paint.color};cursor:pointer;padding:0;`;
    if (typeof paint.onSelect === 'function') {
      swatch.addEventListener('click', () => paint.onSelect(paint));
    }
    bar.appendChild(swatch);
  }

  const mkPill = (text, onClick) => {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.textContent = text;
    btn.style.cssText = 'padding:5px 10px;border-radius:8px;border:1px solid rgba(255,255,255,0.2);background:rgba(255,255,255,0.08);color:#fff;font:500 11px/1.2 system-ui,sans-serif;cursor:pointer;';
    if (typeof onClick === 'function') {
      btn.addEventListener('click', () => onClick(btn));
    }
    bar.appendChild(btn);
  };

  for (const preset of presets) {
    mkPill(preset.label, preset.onSelect);
  }
  for (const tgl of toggles) {
    mkPill(tgl.label, tgl.onToggle);
  }

  container.appendChild(bar);
  return {
    element: bar,
    dispose() {
      bar.remove();
    },
  };
}
