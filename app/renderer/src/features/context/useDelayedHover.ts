// Hover state with a short leave delay, so sweeping across tiles and rows
// does not flicker between highlights.

import { useCallback, useEffect, useRef, useState } from "react";

export function useDelayedHover(delayMs = 115, resetKey?: string | number | null) {
  const [id, setId] = useState<string | null>(null);
  const timer = useRef<number | null>(null);
  const cancel = useCallback(() => {
    if (timer.current != null) {
      window.clearTimeout(timer.current);
      timer.current = null;
    }
  }, []);
  useEffect(() => cancel, [cancel]);
  useEffect(() => {
    cancel();
    setId(null);
  }, [cancel, resetKey]);
  const enter = useCallback(
    (next: string) => {
      cancel();
      setId((prev) => (prev === next ? prev : next));
    },
    [cancel],
  );
  const leave = useCallback(
    (leaving: string) => {
      cancel();
      timer.current = window.setTimeout(() => {
        timer.current = null;
        setId((prev) => (prev === leaving ? null : prev));
      }, delayMs);
    },
    [cancel, delayMs],
  );
  return { id, enter, leave, clear: cancel };
}
