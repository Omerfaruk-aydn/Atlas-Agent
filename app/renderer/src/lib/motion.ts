// Motion helpers. CSS does most of the work (see design/motion.css); these
// cover what CSS cannot: keeping a thing mounted while it leaves, and moving
// the page from one state to the next with the old and the new morphing.

import { useEffect, useState } from "react";
import { flushSync } from "react-dom";

/** True when the person (or the system) asked for less motion. */
export function reducedMotion(): boolean {
  const root = typeof document !== "undefined" ? document.documentElement : null;
  const mode = root?.dataset.motion;
  if (mode === "reduce") return true;
  if (mode === "full") return false;
  return typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
}

/** Milliseconds of a CSS duration token, for timers that must match the animation. */
export function tokenMs(name: string, fallback: number): number {
  if (typeof document === "undefined" || typeof getComputedStyle !== "function") return fallback;
  const raw = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  const value = parseFloat(raw);
  return Number.isFinite(value) ? (raw.endsWith("ms") ? value : value * 1000) : fallback;
}

/**
 * Interruptible spring motion. A spring keeps velocity, so retargeting it
 * mid-flight (a new streaming chunk arriving while the thread is still
 * chasing the tail) changes destination without restarting from zero —
 * the feel cubic-bezier keyframe animations cannot have. Integration is
 * semi-implicit Euler at a fixed substep, so the path is deterministic.
 */
export interface SpringOptions {
  stiffness?: number;
  damping?: number;
  mass?: number;
  /** Hard ceiling on the settle time, in ms. The value snaps at the end. */
  maxDurationMs?: number;
  /** Called once when the spring settles (not on cancel). */
  onDone?: () => void;
}

interface SpringState {
  x: number;
  v: number;
}

function springStep(state: SpringState, target: number, dt: number, opts: Required<Pick<SpringOptions, "stiffness" | "damping" | "mass">>): void {
  const force = -opts.stiffness * (state.x - target) - opts.damping * state.v;
  state.v += (force / opts.mass) * dt;
  state.x += state.v * dt;
}

const SPRING_SUBSTEP = 1 / 240;

/**
 * Precomputed spring samples from `from` to `to`, for WAAPI keyframes:
 * sample i is the value i/120 s in, ending exactly on `to` once settled
 * (position and velocity both negligible) or at the duration ceiling.
 */
export function springKeyframes(from: number, to: number, options: SpringOptions = {}): { values: number[]; duration: number } {
  const opts = { stiffness: 210, damping: 30, mass: 1, ...options };
  const maxDuration = options.maxDurationMs ?? 700;
  const state: SpringState = { x: from, v: 0 };
  const values = [from];
  let steps = 0;
  const stepMs = 1000 / 120;
  while (steps * stepMs < maxDuration) {
    for (let t = 0; t < stepMs / 1000; t += SPRING_SUBSTEP) springStep(state, to, SPRING_SUBSTEP, opts);
    steps += 1;
    values.push(state.x);
    if (Math.abs(state.x - to) < 0.05 && Math.abs(state.v) < 0.5) break;
  }
  values.push(to);
  return { values, duration: Math.min(steps * stepMs, maxDuration) };
}

/**
 * Drives a scalar with a spring, calling `onUpdate` every frame. Returns a
 * cancel function; retarget by cancelling and starting from the last value.
 * With reduced motion the caller should simply set the final value.
 */
export function animateSpring(
  from: number,
  to: number,
  onUpdate: (value: number) => void,
  options: SpringOptions = {},
): () => void {
  const opts = { stiffness: 210, damping: 30, mass: 1, ...options };
  const maxDuration = options.maxDurationMs ?? 700;
  const state: SpringState = { x: from, v: 0 };
  let raf = 0;
  let last = 0;
  let elapsed = 0;
  let cancelled = false;
  const tick = (now: number) => {
    if (cancelled) return;
    raf = requestAnimationFrame(tick);
    const dt = last ? Math.min((now - last) / 1000, 0.05) : 1 / 60;
    last = now;
    elapsed += dt * 1000;
    for (let t = 0; t < dt; t += SPRING_SUBSTEP) springStep(state, to, Math.min(SPRING_SUBSTEP, dt - t), opts);
    if (elapsed >= maxDuration || (Math.abs(state.x - to) < 0.05 && Math.abs(state.v) < 0.5)) {
      cancelled = true;
      cancelAnimationFrame(raf);
      onUpdate(to);
      options.onDone?.();
      return;
    }
    onUpdate(state.x);
  };
  raf = requestAnimationFrame(tick);
  return () => {
    cancelled = true;
    cancelAnimationFrame(raf);
  };
}

/**
 * Marks the page while its window is hidden or minimized, so CSS can pause
 * every animation instead of spending battery on something nobody sees.
 */
export function installVisibilityGate(): void {
  if (typeof document === "undefined") return;
  const root = document.documentElement;
  const sync = () => {
    if (document.hidden) root.dataset.hidden = "";
    else delete root.dataset.hidden;
  };
  document.addEventListener("visibilitychange", sync);
  sync();
}

let running: ViewTransition | null = null;

/**
 * Applies a state change as a view transition: elements with a
 * `view-transition-name` slide to their new place, new ones fade in and removed
 * ones fade out, all with the shared tokens. A change made while another is
 * running skips the old one to its end, so rapid changes never pile up. With
 * reduced motion, or without the API, the change is simply made.
 */
// While a view transition runs the page below is not hit-tested (a press lands
// on the root), so a press ends the transition: the page is live again at once.
if (typeof document !== "undefined" && typeof document.addEventListener === "function") {
  document.addEventListener(
    "pointerdown",
    (e) => {
      if (running && e.target === document.documentElement) running.skipTransition();
    },
    true,
  );
}

export function morph(update: () => void): void {
  if (reducedMotion() || typeof document.startViewTransition !== "function") {
    update();
    return;
  }
  running?.skipTransition();
  // The names are only on while a transition runs (see motion.css), so they
  // cost nothing, and change no stacking, the rest of the time.
  const root = document.documentElement;
  root.dataset.vt = "";
  const transition = document.startViewTransition(() => flushSync(update));
  running = transition;
  // A transition that was skipped rejects its promises; that is the normal end of one.
  transition.ready.catch(() => {});
  transition.updateCallbackDone.catch(() => {});
  transition.finished
    .catch(() => {})
    .finally(() => {
      if (running === transition) {
        running = null;
        delete root.dataset.vt;
      }
    });
}

/**
 * Presence for something that must play an exit: `mounted` stays true until
 * `ms` after `want` went false, and `on` is the state to draw (true one frame
 * after mounting, so the entry transition has something to start from).
 * Flipping `want` again mid-way reverses from where it is.
 */
export function usePresence(want: boolean, ms: number): { mounted: boolean; on: boolean } {
  const [state, setState] = useState({ mounted: want, on: want });
  useEffect(() => {
    if (want) {
      setState((s) => (s.mounted ? s : { ...s, mounted: true }));
      let second = 0;
      const first = requestAnimationFrame(() => {
        second = requestAnimationFrame(() => setState({ mounted: true, on: true }));
      });
      return () => {
        cancelAnimationFrame(first);
        cancelAnimationFrame(second);
      };
    }
    setState((s) => ({ ...s, on: false }));
    const timer = setTimeout(() => setState({ mounted: false, on: false }), ms);
    return () => clearTimeout(timer);
  }, [want, ms]);
  return state;
}
