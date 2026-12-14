// Atlas 3D Cinematic Camera & Composition Director (three.js r187).
// Applies 38-42 deg focal lengths (35-50mm lens), Rule-of-Thirds bounding-box
// hero framing, and smooth cubic-eased camera transitions.
export function createCinematicDirector(THREE, camera, controls, targetObject, opts = {}) {
  const fov = opts.fov ?? 40;
  if (camera.isPerspectiveCamera) {
    camera.fov = fov;
    camera.updateProjectionMatrix();
  }

  const box = new THREE.Box3().setFromObject(targetObject);
  const center = new THREE.Vector3();
  const size = new THREE.Vector3();
  box.getCenter(center);
  box.getSize(size);
  const radius = Math.max(0.5, size.length() * 0.5);
  const halfFovRad = THREE.MathUtils.degToRad(fov * 0.5);
  const fitDist = (radius / Math.sin(halfFovRad)) * (opts.margin ?? 1.18);

  const presets = {
    heroFront34: {
      pos: new THREE.Vector3(center.x + fitDist * 0.72, center.y + size.y * 0.28 + fitDist * 0.16, center.z + fitDist * 0.68),
      target: new THREE.Vector3(center.x, center.y + size.y * 0.04, center.z),
    },
    rear34: {
      pos: new THREE.Vector3(center.x - fitDist * 0.70, center.y + size.y * 0.28 + fitDist * 0.18, center.z - fitDist * 0.66),
      target: center.clone(),
    },
    sideProfile: {
      pos: new THREE.Vector3(center.x + fitDist * 0.96, center.y + size.y * 0.06, center.z + fitDist * 0.06),
      target: center.clone(),
    },
    lowDramatic: {
      pos: new THREE.Vector3(center.x + fitDist * 0.62, Math.max(0.28, box.min.y + size.y * 0.14), center.z + fitDist * 0.56),
      target: new THREE.Vector3(center.x, center.y + size.y * 0.12, center.z),
    },
    detailClose: {
      pos: new THREE.Vector3(center.x + fitDist * 0.42, center.y + size.y * 0.12, center.z + fitDist * 0.42),
      target: center.clone(),
    },
    topDown: {
      pos: new THREE.Vector3(center.x + 0.05, center.y + fitDist * 1.15, center.z + fitDist * 0.18),
      target: center.clone(),
    },
  };

  let anim = null;

  function applyPreset(name) {
    const p = presets[name] || presets.heroFront34;
    camera.position.copy(p.pos);
    if (controls) {
      controls.target.copy(p.target);
      controls.update();
    } else {
      camera.lookAt(p.target);
    }
  }

  function flyTo(name, durationSec = 1.1) {
    const p = presets[name] || presets.heroFront34;
    anim = {
      startPos: camera.position.clone(),
      endPos: p.pos.clone(),
      startTarget: controls ? controls.target.clone() : center.clone(),
      endTarget: p.target.clone(),
      elapsed: 0,
      duration: Math.max(0.05, durationSec),
    };
  }

  function update(dt) {
    if (!anim) return;
    anim.elapsed += dt;
    const t = Math.min(1, anim.elapsed / anim.duration);
    const ease = t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2;
    camera.position.lerpVectors(anim.startPos, anim.endPos, ease);
    if (controls) {
      controls.target.lerpVectors(anim.startTarget, anim.endTarget, ease);
      controls.update();
    } else {
      camera.lookAt(anim.endTarget);
    }
    if (t >= 1) anim = null;
  }

  applyPreset(opts.initialPreset || 'heroFront34');

  return { presets, applyPreset, flyTo, update, bounds: { center, size, radius, fitDist } };
}
