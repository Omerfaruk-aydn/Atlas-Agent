// The frame Review and Files share: a resizable file sidebar at the start
// (a double click resets its width), the toggle pinned to the top corner, and
// the main pane beside it. The sidebar's open state and width are one
// preference for both panels, kept on this computer.

import { createContext, useContext, useEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import { t } from "../../../lib/i18n";
import { SIDEBAR_DEFAULT, SIDEBAR_MAX, SIDEBAR_MIN, useChanges } from "../../../stores/changes";
import { WorkTip } from "./WorkParts";
import { IconReview } from "./icons";

interface WorkLayoutValue {
  /** The pane is too narrow for a sidebar beside the content; it overlays instead. */
  compact: boolean;
  width: number;
}

const WorkLayout = createContext<WorkLayoutValue>({ compact: false, width: 0 });

export function useWorkLayout(): WorkLayoutValue {
  return useContext(WorkLayout);
}

/** Narrower than this the sidebar covers the content instead of squeezing it. */
const COMPACT_WIDTH = 440;

export function WorkFrame({ sidebar, main }: { sidebar: ReactNode; main: ReactNode }) {
  const pref = useChanges((s) => s.sidebar);
  const setSidebar = useChanges((s) => s.setSidebar);
  const toggle = useChanges((s) => s.toggleSidebar);
  const rootRef = useRef<HTMLDivElement>(null);
  const [container, setContainer] = useState(0);
  const [live, setLive] = useState<number | null>(null);
  const [dragging, setDragging] = useState(false);
  const drag = useRef<{ x: number; width: number } | null>(null);

  useEffect(() => {
    const el = rootRef.current;
    if (!el) return;
    const apply = () => setContainer(el.clientWidth);
    apply();
    const observer = new ResizeObserver(apply);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  const maxWidth = Math.min(SIDEBAR_MAX, Math.max(SIDEBAR_MIN, container * 0.6));
  const width = Math.min(live ?? pref.width, maxWidth);
  const shown = Math.round(Math.min(Math.max(width, SIDEBAR_MIN), maxWidth));
  const compact = container > 0 && container < COMPACT_WIDTH;
  const effective = pref.open && !compact ? shown : 0;
  const overlay = compact && pref.open;
  // In a narrow pane the open tree covers the whole pane for a moment.
  const overlayWidth = compact ? Math.max(SIDEBAR_MIN, container) : shown;

  const clamp = (value: number) => Math.round(Math.min(maxWidth, Math.max(SIDEBAR_MIN, value)));

  const onDown = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    drag.current = { x: e.clientX, width: shown };
    setLive(shown);
    setDragging(true);
    document.documentElement.dataset.resizing = "";
  };
  const onMove = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (!drag.current) return;
    setLive(clamp(drag.current.width + (e.clientX - drag.current.x)));
  };
  const onUp = () => {
    const start = drag.current;
    if (!start) return;
    drag.current = null;
    setDragging(false);
    delete document.documentElement.dataset.resizing;
    if (live != null) setSidebar({ width: clamp(live) });
    setLive(null);
  };
  const onKey = (e: ReactKeyboardEvent<HTMLDivElement>) => {
    const step = e.key === "ArrowLeft" ? -16 : e.key === "ArrowRight" ? 16 : 0;
    if (!step) return;
    e.preventDefault();
    setSidebar({ width: clamp(shown + step) });
  };

  return (
    <WorkLayout.Provider value={{ compact, width: container }}>
      <div
        className="rw"
        ref={rootRef}
        data-sidebar={pref.open ? "open" : "closed"}
        data-compact={overlay || undefined}
        data-dragging={dragging || undefined}
        style={{ ["--rw-side-w" as string]: `${shown}px` }}
      >
        <WorkTip label={t("rv.toggleTree")}>
          <button
            type="button"
            className="rw-toggle"
            data-open={pref.open || undefined}
            aria-label={t("rv.toggleTree")}
            aria-pressed={pref.open}
            onClick={toggle}
          >
            <IconReview />
          </button>
        </WorkTip>
        <aside className="rw-side" style={{ width: overlay ? overlayWidth : effective }} aria-hidden={!pref.open} inert={!pref.open}>
          <div className="rw-side-inner" style={{ width: overlay ? overlayWidth : shown }}>
            {sidebar}
          </div>
        </aside>
        {pref.open && !compact && (
          <div
            className="rw-resize"
            role="separator"
            aria-orientation="vertical"
            aria-label={t("rv.resizeTree")}
            aria-valuemin={SIDEBAR_MIN}
            aria-valuemax={Math.round(maxWidth)}
            aria-valuenow={shown}
            tabIndex={0}
            style={{ left: effective - 4 }}
            onPointerDown={onDown}
            onPointerMove={onMove}
            onPointerUp={onUp}
            onPointerCancel={onUp}
            onLostPointerCapture={onUp}
            onDoubleClick={() => setSidebar({ width: SIDEBAR_DEFAULT })}
            onKeyDown={onKey}
          />
        )}
        <div className="rw-main">{main}</div>
      </div>
    </WorkLayout.Provider>
  );
}
