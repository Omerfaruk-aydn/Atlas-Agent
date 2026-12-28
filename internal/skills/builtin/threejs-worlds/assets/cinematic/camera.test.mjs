import test from 'node:test';
import assert from 'node:assert/strict';
import { cameraPose, frameTime, validateShots } from './camera.mjs';

test('camera pose is deterministic, bounded and shot-specific', () => {
  assert.deepEqual(cameraPose('motion', 4, 8), cameraPose('motion', 4, 8));
  assert.deepEqual(cameraPose('motion', -1, 8), cameraPose('motion', 0, 8));
  assert.deepEqual(cameraPose('motion', 9, 8), cameraPose('motion', 8, 8));
  assert.notDeepEqual(cameraPose('wide', 0, 8), cameraPose('detail', 0, 8));
  assert.notDeepEqual(cameraPose('motion', 0, 8), cameraPose('motion', 8, 8));
  assert.throws(() => cameraPose('missing', 0, 8), RangeError);
  assert.throws(() => cameraPose('wide', NaN, 8), RangeError);
});

test('authored shots interpolate lens and position and support cuts', () => {
  const shots = validateShots({ product: [
    { time: 0, position: [0, 0, 4], target: [0, 0, 0], fov: 40 },
    { time: 2, position: [2, 0, 4], target: [0, 0, 0], fov: 60, easing: 'linear' },
    { time: 4, position: [8, 0, 4], target: [0, 0, 0], fov: 30, cut: true },
  ] }, 4);
  assert.equal(cameraPose('product', 1, 4, shots).position[0], 1);
  assert.equal(cameraPose('product', 1, 4, shots).fov, 50);
  assert.equal(cameraPose('product', 3.99, 4, shots).position[0], 2);
  assert.equal(cameraPose('product', 4, 4, shots).position[0], 8);
  const eased = validateShots({ motion: [
    { time: 0, position: [0, 0, 4], target: [0, 0, 0], fov: 40 },
    { time: 4, position: [4, 0, 4], target: [0, 0, 0], fov: 40, easing: 'smooth' },
  ] }, 4);
  assert.equal(cameraPose('motion', 1, 4, eased).position[0], 0.625);
  assert.throws(() => validateShots({ bad: [{ time: 0, position: [0, 0, 0], target: [0, 0, 0], fov: 45 }] }, 4), RangeError);
  assert.throws(() => validateShots({ bad: [{ time: 0, position: [1, 0, 0], target: [0, 0, 0], fov: 180 }] }, 4), RangeError);
  assert.throws(() => validateShots({ bad: [{ time: 0, position: [1, 0, 0], target: [0, 0, 0], fov: 45 }, { time: 0, position: [1, 0, 0], target: [0, 0, 0], fov: 45 }] }, 4), RangeError);
});

test('frame sampling uses an exact frame clock and clamps to duration', () => {
  assert.equal(frameTime(12, 24, 8), 0.5);
  assert.equal(frameTime(999, 24, 8), 8);
  assert.throws(() => frameTime(-1, 24, 8), RangeError);
  assert.throws(() => frameTime(1.5, 24, 8), RangeError);
  assert.throws(() => frameTime(1, 0, 8), RangeError);
});
