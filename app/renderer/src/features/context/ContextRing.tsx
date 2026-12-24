// A progress ring used by the context meter, the Context tab header and
// the tab strip label.

import type { CSSProperties } from "react";

const RADIUS = 6;
const CIRCUMFERENCE = 2 * Math.PI * RADIUS;

export function ContextRing({ percent, size = 16, strokeWidth = 2, className, style }: { percent: number | null; size?: number; strokeWidth?: number; className?: string; style?: CSSProperties }) {
  const value = Math.max(0, Math.min(100, Number.isFinite(percent) ? (percent ?? 0) : 0));
  const dash = (value / 100) * CIRCUMFERENCE;
  return (
    <svg width={size} height={size} viewBox="0 0 16 16" className={`ctx-ring${className ? ` ${className}` : ""}`} style={style} aria-hidden="true" data-percent={Math.round(value)}>
      <circle cx="8" cy="8" r={RADIUS} className="ctx-ring-track" strokeWidth={strokeWidth} />
      <circle cx="8" cy="8" r={RADIUS} className="ctx-ring-fill" strokeWidth={strokeWidth} strokeDasharray={`${dash} ${CIRCUMFERENCE}`} transform="rotate(-90 8 8)" />
    </svg>
  );
}
