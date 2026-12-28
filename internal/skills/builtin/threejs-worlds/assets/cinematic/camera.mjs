// Keyframe times are seconds from the start of the scene.
export function defaultShots(duration) {
  return {
    wide: [{ time: 0, position: [8, 5, 10], target: [0, 1, 0], fov: 45 }],
    detail: [{ time: 0, position: [4, 2.5, 5.1], target: [0, 1, 0], fov: 34 }],
    motion: [{ time: 0, position: [7, 3.6, 8], target: [0, 1, 0], fov: 42 },
      { time: duration, position: [4, 3.1, 6], target: [0, 1, 0], fov: 42, easing: 'smooth' }],
  };
}

export function validateShots(shots, duration) {
  if (!shots || typeof shots !== 'object' || Array.isArray(shots) || !Object.keys(shots).length || !Number.isFinite(duration) || duration <= 0) throw new RangeError('Invalid shots or duration');
  const copy = Object.create(null);
  for (const [name, frames] of Object.entries(shots)) {
    if (!name || !Array.isArray(frames) || !frames.length) throw new RangeError('A shot needs keyframes');
    let previous = -1;
    copy[name] = frames.map(frame => {
      if (!frame || !Number.isFinite(frame.time) || frame.time < 0 || frame.time > duration || frame.time <= previous) throw new RangeError('Keyframe times must increase within duration');
      previous = frame.time;
      for (const vector of [frame.position, frame.target]) if (!Array.isArray(vector) || vector.length !== 3 || !vector.every(Number.isFinite)) throw new RangeError('Position and target must be finite 3-vectors');
      if (frame.position.every((v, i) => v === frame.target[i])) throw new RangeError('Camera position and target must differ');
      if (!Number.isFinite(frame.fov) || frame.fov <= 0 || frame.fov >= 180) throw new RangeError('FOV must be between 0 and 180 degrees');
      if (frame.easing !== undefined && !['linear', 'smooth', 'hold'].includes(frame.easing)) throw new RangeError('Unknown easing');
      if (frame.cut !== undefined && typeof frame.cut !== 'boolean') throw new RangeError('Cut must be boolean');
      return { ...frame, position: [...frame.position], target: [...frame.target] };
    });
  }
  return copy;
}

export function cameraPose(name, seconds, duration, shots = defaultShots(duration)) {
  if (!Number.isFinite(seconds) || !Number.isFinite(duration) || duration <= 0) throw new RangeError('Invalid time or duration');
  const frames = shots[name];
  if (!Object.hasOwn(shots, name) || !frames) throw new RangeError(`Unknown shot: ${name}`);
  const t = Math.max(0, Math.min(duration, seconds));
  let end = frames.findIndex(frame => frame.time > t);
  if (end < 0) end = frames.length;
  const a = frames[Math.max(0, end - 1)], b = frames[end];
  if (!b || end === 0 || b.cut || b.easing === 'hold') return { position: [...a.position], target: [...a.target], fov: a.fov };
  let u = (t - a.time) / (b.time - a.time);
  if (b.easing === 'smooth') u = u * u * (3 - 2 * u);
  const lerp = (x, y) => x + (y - x) * u;
  return { position: a.position.map((v, i) => lerp(v, b.position[i])), target: a.target.map((v, i) => lerp(v, b.target[i])), fov: lerp(a.fov, b.fov) };
}

export function frameTime(frame, fps, duration) {
  if (!Number.isInteger(frame) || frame < 0 || !Number.isFinite(fps) || fps <= 0 || !Number.isFinite(duration) || duration <= 0) throw new RangeError('Invalid frame, fps or duration');
  return Math.min(frame / fps, duration);
}
