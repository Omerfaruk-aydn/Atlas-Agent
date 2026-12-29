import { useEffect, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { reducedMotion, tokenMs, usePresence } from "../lib/motion";

/** Text with a light sweeping through it: one element and one gradient, however long the text. */
export function Shimmer({ text }: { text: string }) {
  return <span className="shimmer">{text}</span>;
}

/** Three dots that rise in turn: the quiet "thinking" mark. */
export function ThinkingDots() {
  return (
    <span className="think-dots" aria-hidden="true">
      <i style={{ "--i": 0 } as CSSProperties} />
      <i style={{ "--i": 1 } as CSSProperties} />
      <i style={{ "--i": 2 } as CSSProperties} />
    </span>
  );
}

/** Height animation without measuring: the grid row goes from 0fr to 1fr.
 *  Keeps children mounted during the closing animation so exits never snap. */
export function Collapse({
  open,
  children,
  keepMounted = false,
}: {
  open: boolean;
  children: ReactNode;
  keepMounted?: boolean;
}) {
  const duration = reducedMotion() ? 0 : tokenMs("--atlas-dur-moderate", 220);
  const { mounted, on } = usePresence(open, duration);
  const visible = keepMounted || mounted;
  const shown = open && on;
  return (
    <div className="collapse" data-open={shown || undefined}>
      <div className="collapse-inner" inert={!open || undefined}>
        {visible ? children : null}
      </div>
    </div>
  );
}

/** Milliseconds since `from`, updated once a second while mounted. */
export function useElapsed(from: number): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, []);
  return Math.max(0, now - from);
}

/** A count that eases to its new value instead of jumping (done/total). */
export function AnimatedNumber({ value, className }: { value: number; className?: string }) {
  const [display, setDisplay] = useState(value);
  const fromRef = useRef(value);
  useEffect(() => {
    const from = fromRef.current;
    if (from === value) return;
    if (reducedMotion()) {
      fromRef.current = value;
      setDisplay(value);
      return;
    }
    let raf = 0;
    const started = performance.now();
    const tick = (now: number) => {
      const t = Math.min(1, (now - started) / 280);
      const eased = 1 - (1 - t) * (1 - t) * (1 - t);
      const current = Math.round(from + (value - from) * eased);
      setDisplay(current);
      fromRef.current = current;
      if (t < 1) raf = requestAnimationFrame(tick);
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, [value]);
  return <span className={className ? `animated-number ${className}` : "animated-number"}>{display}</span>;
}
