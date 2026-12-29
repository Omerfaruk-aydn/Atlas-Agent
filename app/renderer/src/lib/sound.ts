// Optional subtle Web Audio API cues (zero external assets). Plays a gentle
// two-tone harmonic on long turn completion or permission attention, strictly
// gated by the user's notifySound preference and reducedMotion().

import { reducedMotion } from "./motion";

export type CueKind = "done" | "attention";

interface SoundOptions {
  enabled?: boolean;
  respectReducedMotion?: boolean;
}

let audioCtx: AudioContext | null = null;

function getContext(): AudioContext | null {
  if (typeof window === "undefined") return null;
  const Ctor =
    window.AudioContext ??
    (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
  if (!Ctor) return null;
  if (!audioCtx) {
    try {
      audioCtx = new Ctor();
    } catch {
      return null;
    }
  }
  if (audioCtx.state === "suspended") {
    void audioCtx.resume().catch(() => {});
  }
  return audioCtx;
}

export function shouldPlayCue(options: SoundOptions = {}): boolean {
  if (!options.enabled) return false;
  if (options.respectReducedMotion !== false && reducedMotion()) return false;
  return true;
}

export function playCue(kind: CueKind, options: SoundOptions = {}): boolean {
  if (!shouldPlayCue(options)) return false;
  const ctx = getContext();
  if (!ctx) return false;

  const now = ctx.currentTime;
  // Gentle ascending harmonic for completion, calm warm fifth for attention.
  const notes = kind === "done" ? [523.25, 783.99] : [440, 587.33];
  const peak = kind === "done" ? 0.08 : 0.09;

  notes.forEach((freq, i) => {
    const start = now + i * 0.055;
    const osc = ctx.createOscillator();
    const gain = ctx.createGain();
    osc.type = "sine";
    osc.frequency.setValueAtTime(freq, start);
    gain.gain.setValueAtTime(0.0001, start);
    gain.gain.linearRampToValueAtTime(peak, start + 0.014);
    gain.gain.exponentialRampToValueAtTime(0.0001, start + 0.14);
    osc.connect(gain);
    gain.connect(ctx.destination);
    osc.start(start);
    osc.stop(start + 0.16);
  });
  return true;
}
