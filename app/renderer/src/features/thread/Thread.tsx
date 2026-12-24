// The conversation column. It stays pinned to the bottom while content grows,
// until the reader scrolls up; then it holds still and offers a way back.
//
// Long chats mount only their newest turns; older ones join as the reader
// scrolls up. Turns are not size-contained: a guessed height, or a sticky
// bubble changing size, makes the scroller jump and shake instead of moving.

import { useEffect, useLayoutEffect, useMemo, useRef, useState, type PointerEvent as ReactPointerEvent } from "react";
import type { Message } from "../../api/types";
import { t } from "../../lib/i18n";
import { animateSpring, reducedMotion } from "../../lib/motion";
import { onThread } from "../../lib/thread-bus";
import { buildTurns, turnPreview, type Turn } from "../../lib/turns";
import { IconArrowDown } from "../../primitives/icons";
import { Modal } from "../../primitives/ui";
import { useApp } from "../../stores/app";
import { CompactionRunning, TurnView, UserBubble, Working } from "./Turn";

// Engage only when the reader is actually at the bottom, and release only
// after a real gap. A single threshold oscillates: one pixel of growth snaps
// the view back and the wheel never gets anywhere.
const PIN_ENGAGE = 24;
const PIN_RELEASE = 96;
const TO_BOTTOM_DISTANCE = 120;
const USER_SCROLL_HOLD = 320;
const PAGE = 24;
const LOAD_MARGIN = 600;
const MAX_TICKS = 72;
const CARD_HEIGHT = 92;
const NO_MESSAGES: Message[] = [];

function Scrubber({ turns, active, onJump }: { turns: Turn[]; active: number; onJump(index: number): void }) {
  const [hover, setHover] = useState<{ index: number; top: number } | null>(null);
  const scrubbing = useRef(false);
  const suppressClick = useRef(false);
  const shown = useMemo(() => {
    const all = turns.flatMap((turn, index) => (turn.user ? [{ index, ...turnPreview(turn) }] : []));
    if (all.length <= MAX_TICKS) return all;
    const at = Math.max(0, all.findIndex((x) => x.index >= active));
    const from = Math.min(Math.max(0, at - MAX_TICKS / 2), all.length - MAX_TICKS);
    return all.slice(from, from + MAX_TICKS);
  }, [turns, active]);
  if (shown.length < 2) return null;
  const card = hover ? shown.find((x) => x.index === hover.index) : undefined;

  const showTick = (nav: HTMLElement, tick: HTMLElement, index: number) => {
    setHover({ index, top: Math.max(0, Math.min(tick.offsetTop - 12, nav.clientHeight - CARD_HEIGHT)) });
  };
  // Dragging previews the card under the pointer; releasing jumps there.
  // The tick buttons keep their click behaviour for a plain press.
  const scrubTo = (nav: HTMLElement, clientY: number) => {
    const ticks = [...nav.querySelectorAll<HTMLElement>("[data-index]")];
    let best: HTMLElement | undefined;
    let bestDy = Infinity;
    for (const tick of ticks) {
      const box = tick.getBoundingClientRect();
      const dy = Math.abs(box.top + box.height / 2 - clientY);
      if (dy < bestDy) {
        bestDy = dy;
        best = tick;
      }
    }
    if (best) showTick(nav, best, Number(best.dataset.index));
  };
  const onPointerDown = (e: ReactPointerEvent<HTMLElement>) => {
    scrubbing.current = true;
    e.currentTarget.setPointerCapture(e.pointerId);
    scrubTo(e.currentTarget, e.clientY);
  };
  const onPointerMove = (e: ReactPointerEvent<HTMLElement>) => {
    if (scrubbing.current) scrubTo(e.currentTarget, e.clientY);
  };
  const endScrub = (e: ReactPointerEvent<HTMLElement>) => {
    if (!scrubbing.current) return;
    scrubbing.current = false;
    if (e.currentTarget.hasPointerCapture(e.pointerId)) e.currentTarget.releasePointerCapture(e.pointerId);
    suppressClick.current = true;
    if (hover) onJump(hover.index);
  };

  return (
    <nav
      className="scrubber"
      aria-label={t("thread.turns")}
      onMouseLeave={() => setHover(null)}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={endScrub}
      onPointerCancel={() => {
        scrubbing.current = false;
        setHover(null);
      }}
    >
      {shown.map(({ index, title }) => (
        <button
          key={index}
          type="button"
          className="tick"
          data-index={index}
          data-active={index === active || undefined}
          aria-label={title.slice(0, 80)}
          onMouseEnter={(e) => {
            const nav = e.currentTarget.parentElement as HTMLElement;
            showTick(nav, e.currentTarget, index);
          }}
          onClick={() => {
            if (suppressClick.current) {
              suppressClick.current = false;
              return;
            }
            onJump(index);
          }}
        />
      ))}
      {hover && card && (
        <div className="tick-card" style={{ insetBlockStart: hover.top }}>
          <div className="tick-title">{card.title}</div>
          {card.body && <div className="tick-body">{card.body}</div>}
        </div>
      )}
    </nav>
  );
}

export function RewindDialog() {
  const ask = useApp((s) => s.rewind);
  const close = useApp((s) => s.closeRewind);
  const confirm = useApp((s) => s.confirmRewind);
  const write = ask?.preview.files_to_write ?? 0;
  const remove = ask?.preview.files_to_delete ?? 0;
  return (
    <Modal open={!!ask} onClose={close} title={t(ask?.edit ? "edit.title" : "rewind.title")} description={t(ask?.edit ? "edit.body" : "rewind.body")} className="modal-sm">
      {write + remove > 0 ? (
        <p className="modal-text">
          {write} {t("rewind.write")}, {remove} {t("rewind.delete")}
        </p>
      ) : (
        <p className="modal-text">{t("rewind.noFiles")}</p>
      )}
      <div className="modal-actions">
        <button type="button" className="button" onClick={close}>
          {t("common.cancel")}
        </button>
        <button type="button" className="button" data-variant="primary" onClick={() => void confirm()}>
          {t(ask?.edit ? "edit.confirm" : "rewind.confirm")}
        </button>
      </div>
    </Modal>
  );
}

export function Thread({ sessionId }: { sessionId: string }) {
  const messages = useApp((s) => s.messages[sessionId] ?? NO_MESSAGES);
  const busy = useApp((s) => !!s.busy[sessionId]);
  const optimistic = useApp((s) => s.optimistic[sessionId]);
  const permissions = useApp((s) => s.permissions);
  const compacting = useApp((s) => !!s.compacting[sessionId]);
  const turns = useMemo(() => buildTurns(messages), [messages]);
  const waiting = useMemo(() => new Set(permissions.filter((p) => p.session_id === sessionId).map((p) => p.tool_call_id)), [permissions, sessionId]);

  const scroller = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const pinned = useRef(true);
  const [away, setAway] = useState(false);
  // Set while a gesture moves the reader up, so a resize cannot yank them
  // back to the bottom mid-scroll. Programmatic jumps do not arm it.
  const holdUntil = useRef(0);
  const adjusting = useRef(false);
  const lastTop = useRef(0);
  // How many of the newest turns are mounted.
  const [mounted, setMounted] = useState(PAGE);
  const [activeTurn, setActiveTurn] = useState(-1);
  const [unfoldAll, setUnfoldAll] = useState(false);
  const anchorHeight = useRef<number | null>(null);
  const pendingJump = useRef<number | null>(null);

  const first = Math.max(0, turns.length - mounted);
  const shownActive = activeTurn < 0 ? turns.length - 1 : activeTurn;

  // New turns must not push out what a reader further up is looking at.
  const known = useRef(turns.length);
  useEffect(() => {
    const added = turns.length - known.current;
    known.current = turns.length;
    if (added > 0 && !pinned.current) setMounted((n) => n + added);
  }, [turns.length]);

  const place = (top: number) => {
    const el = scroller.current;
    if (!el) return;
    cancelScroll.current?.();
    adjusting.current = true;
    el.scrollTop = top;
    lastTop.current = el.scrollTop;
    requestAnimationFrame(() => {
      adjusting.current = false;
    });
  };

  // Spring-driven scrolling: the chase keeps its velocity when the target
  // moves (streaming growth), and a jump glides instead of teleporting.
  // Any user gesture cancels it at once, so the reader always wins.
  const cancelScroll = useRef<(() => void) | null>(null);
  const springTo = (targetOf: (el: HTMLDivElement) => number, opts?: { maxDurationMs?: number; stiffness?: number; damping?: number }) => {
    const el = scroller.current;
    if (!el) return;
    if (reducedMotion()) {
      place(targetOf(el));
      return;
    }
    cancelScroll.current?.();
    const target = Math.max(0, targetOf(el));
    adjusting.current = true;
    cancelScroll.current = animateSpring(
      el.scrollTop,
      target,
      (value) => {
        const max = Math.max(0, el.scrollHeight - el.clientHeight);
        el.scrollTop = Math.min(Math.max(0, value), max);
        lastTop.current = el.scrollTop;
      },
      { stiffness: 170, damping: 29, maxDurationMs: 650, ...opts, onDone: () => {
        cancelScroll.current = null;
        adjusting.current = false;
      } },
    );
  };

  const toBottom = (animate = false) => {
    const el = scroller.current;
    if (!el) return;
    if (animate && !reducedMotion()) {
      springTo((node) => node.scrollHeight - node.clientHeight, { stiffness: 230, damping: 31, maxDurationMs: 420 });
    } else {
      place(el.scrollHeight);
    }
  };

  const animateToElement = (target: HTMLElement) => {
    const el = scroller.current;
    if (!el) return;
    const top = target.getBoundingClientRect().top - el.getBoundingClientRect().top + el.scrollTop;
    if (reducedMotion()) {
      place(top);
      return;
    }
    springTo(() => top, { stiffness: 150, damping: 27, maxDurationMs: 650 });
  };

  // A wheel or touch gesture takes the scroller back mid-flight.
  useEffect(() => {
    const el = scroller.current;
    if (!el) return;
    const stop = () => {
      cancelScroll.current?.();
      cancelScroll.current = null;
      adjusting.current = false;
    };
    el.addEventListener("wheel", stop, { passive: true });
    el.addEventListener("touchstart", stop, { passive: true });
    return () => {
      el.removeEventListener("wheel", stop);
      el.removeEventListener("touchstart", stop);
      stop();
    };
  }, []);

  useLayoutEffect(() => {
    pinned.current = true;
    setAway(false);
    toBottom();
  }, [sessionId]);

  useEffect(() => {
    if (!content.current) return;
    const observer = new ResizeObserver(() => {
      if (pinned.current && performance.now() >= holdUntil.current) toBottom(true);
    });
    observer.observe(content.current);
    return () => observer.disconnect();
  }, []);

  // Older turns went in above: keep what the reader is looking at in place.
  useLayoutEffect(() => {
    const el = scroller.current;
    if (el && anchorHeight.current !== null) {
      const next = el.scrollTop + (el.scrollHeight - anchorHeight.current);
      anchorHeight.current = null;
      place(next);
    }
    if (pendingJump.current !== null) {
      const index = pendingJump.current;
      pendingJump.current = null;
      const target = el?.querySelector<HTMLElement>(`[data-turn="${index}"]`);
      if (target) animateToElement(target);
    }
  }, [first]);

  const jump = (index: number) => {
    pinned.current = false;
    setAway(true);
    const target = scroller.current?.querySelector<HTMLElement>(`[data-turn="${index}"]`);
    if (target) {
      animateToElement(target);
      setActiveTurn(index);
      return;
    }
    pendingJump.current = index;
    setMounted(turns.length - index);
    setActiveTurn(index);
  };
  const jumpRef = useRef(jump);
  jumpRef.current = jump;

  const activeRef = useRef(shownActive);
  activeRef.current = shownActive;
  const lengthRef = useRef(turns.length);
  lengthRef.current = turns.length;

  useEffect(
    () =>
      onThread((command) => {
        const last = lengthRef.current - 1;
        if (command === "fold") setUnfoldAll((open) => !open);
        else if (command === "prev") jumpRef.current(Math.max(0, activeRef.current - 1));
        else jumpRef.current(Math.min(last, activeRef.current + 1));
      }),
    [],
  );

  const onScroll = () => {
    const el = scroller.current;
    if (!el) return;
    const distance = el.scrollHeight - el.scrollTop - el.clientHeight;
    // Scrolling up (smaller scrollTop) is the reader leaving the tail.
    // Scrolling down must not arm the hold, or the view refuses to follow.
    if (!adjusting.current && el.scrollTop < lastTop.current - 4) {
      holdUntil.current = performance.now() + USER_SCROLL_HOLD;
    }
    lastTop.current = el.scrollTop;
    if (distance <= PIN_ENGAGE) pinned.current = true;
    else if (distance >= PIN_RELEASE) pinned.current = false;
    setAway((shown) => (shown ? distance > PIN_ENGAGE : distance > TO_BOTTOM_DISTANCE));
    if (!adjusting.current && el.scrollTop < LOAD_MARGIN && first > 0) {
      anchorHeight.current = el.scrollHeight;
      setMounted((n) => n + PAGE);
    }
    // The turn at the reading line, for the scrubber.
    const top = el.getBoundingClientRect().top + 80;
    let found = activeRef.current;
    for (const section of el.querySelectorAll<HTMLElement>("[data-turn]")) {
      if (section.getBoundingClientRect().top <= top) found = Number(section.dataset.turn);
      else break;
    }
    if (found !== activeRef.current) setActiveTurn(found);
  };

  // The last turn is live while the session runs and no newer message waits.
  const lastIndex = turns.length - 1;

  return (
    <div className="thread">
      <Scrubber turns={turns} active={shownActive} onJump={jump} />
      <div className="thread-scroll" ref={scroller} onScroll={onScroll}>
        <div className="thread-column" ref={content}>
          {turns.slice(first).map((turn, i) => {
            const index = first + i;
            return <TurnView key={turn.id} turn={turn} index={index} active={busy && !optimistic && index === lastIndex} last={index === lastIndex} waiting={waiting} unfoldAll={unfoldAll} />;
          })}
          {optimistic && (
            <section className="turn" data-live="">
              <UserBubble text={optimistic.text} pendingFiles={optimistic.files} enter />
              <div className="turn-body">
                <Working from={optimistic.at} />
              </div>
            </section>
          )}
          {compacting && <CompactionRunning />}
        </div>
      </div>
      <button
        type="button"
        className="to-bottom"
        data-away={away || undefined}
        aria-hidden={!away}
        tabIndex={away ? 0 : -1}
        aria-label={t("thread.toBottom")}
        title={t("thread.toBottom")}
        onClick={() => {
          if (!away) return;
          pinned.current = true;
          holdUntil.current = 0;
          setAway(false);
          setActiveTurn(-1);
          toBottom(true);
        }}
      >
        <IconArrowDown />
      </button>
    </div>
  );
}
