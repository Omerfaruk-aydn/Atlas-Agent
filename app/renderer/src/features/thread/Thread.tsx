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
import { findInTurns } from "../../lib/thread-search";
import { buildTurns, turnPreview, type Turn } from "../../lib/turns";
import { IconArrowDown } from "../../primitives/icons";
import { Modal } from "../../primitives/ui";
import { useApp } from "../../stores/app";
import { SelectionToolbar } from "./SelectionToolbar";
import { ThreadFind } from "./ThreadFind";
import { CompactionRunning, TurnView, UserBubble, Working } from "./Turn";

// Engage only when the reader is actually at the bottom, and release only
// after a real gap. A single threshold oscillates: one pixel of growth snaps
// the view back and the wheel never gets anywhere.
const PIN_ENGAGE = 24;
const PIN_RELEASE = 96;
const TO_BOTTOM_DISTANCE = 120;
const USER_SCROLL_HOLD = 320;
const PAGE = 24;
const MAX_MOUNTED = 60;
const LOAD_MARGIN = 600;
const MAX_TICKS = 72;
const CARD_HEIGHT = 92;
const NO_MESSAGES: Message[] = [];

function turnMeta(turn: Turn): { hasEdits: boolean; hasError: boolean } {
  const hasEdits = turn.changes.length > 0;
  const hasError =
    turn.finish?.reason === "error" ||
    turn.steps.some((step) => {
      if (step.kind === "tool") return !!step.result?.is_error;
      if (step.kind === "group") return step.calls.some((c) => !!c.result?.is_error);
      if (step.kind === "shell") return step.exitCode !== 0;
      return false;
    });
  return { hasEdits, hasError };
}

function Scrubber({
  turns,
  active,
  matchedTurns,
  onJump,
}: {
  turns: Turn[];
  active: number;
  matchedTurns?: Set<number>;
  onJump(index: number): void;
}) {
  const [hover, setHover] = useState<{ index: number; top: number } | null>(null);
  const scrubbing = useRef(false);
  const suppressClick = useRef(false);
  const shown = useMemo(() => {
    const all = turns.flatMap((turn, index) => (turn.user ? [{ index, ...turnPreview(turn), ...turnMeta(turn) }] : []));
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
      {shown.map(({ index, title, hasEdits, hasError }) => (
        <button
          key={index}
          type="button"
          className="tick"
          data-index={index}
          data-active={index === active || undefined}
          data-match={matchedTurns?.has(index) || undefined}
          data-edits={hasEdits || undefined}
          data-error={hasError || undefined}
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
          <div className="tick-title">
            {card.hasError && <span className="tick-badge" data-kind="error" aria-hidden="true" />}
            {!card.hasError && card.hasEdits && <span className="tick-badge" data-kind="edits" aria-hidden="true" />}
            <span>{card.title}</span>
          </div>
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

  const threadRef = useRef<HTMLDivElement>(null);
  const scroller = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const pinned = useRef(true);
  const [away, setAway] = useState(false);
  const [newWhileAway, setNewWhileAway] = useState(false);
  const [findOpen, setFindOpen] = useState(false);
  const [findQuery, setFindQuery] = useState("");
  const [findCase, setFindCase] = useState(false);
  const [findIndex, setFindIndex] = useState(0);
  // Set while a gesture moves the reader up, so a resize cannot yank them
  // back to the bottom mid-scroll. Programmatic jumps do not arm it.
  const holdUntil = useRef(0);
  const adjusting = useRef(false);
  const lastTop = useRef(0);
  // The turns mounted in the DOM right now: [start, end). Only the newest
  // page is mounted at first; scrolling or jumping slides the window while
  // keeping at most MAX_MOUNTED turns in the DOM, however long the chat is.
  const [view, setView] = useState<{ start: number; end: number }>({ start: 0, end: 0 });
  const viewRef = useRef(view);
  viewRef.current = view;
  const [activeTurn, setActiveTurn] = useState(-1);
  const [unfoldAll, setUnfoldAll] = useState(false);
  const anchorRef = useRef<{ index: number; offset: number } | null>(null);
  const stickBottom = useRef(false);
  const pendingJump = useRef<number | null>(null);

  const shownActive = activeTurn < 0 ? turns.length - 1 : activeTurn;

  const findMatches = useMemo(
    () => (findOpen && findQuery.trim() ? findInTurns(turns, findQuery, findCase) : []),
    [findOpen, findQuery, findCase, turns],
  );
  const matchedTurns = useMemo(() => {
    if (findMatches.length === 0) return undefined;
    return new Set(findMatches.map((m) => m.turnIndex));
  }, [findMatches]);
  const safeFindIndex = findMatches.length > 0 ? ((findIndex % findMatches.length) + findMatches.length) % findMatches.length : 0;

  useEffect(() => {
    setFindIndex(0);
  }, [findQuery, findCase, sessionId]);

  const prevMsgCount = useRef(messages.length);
  useEffect(() => {
    if (messages.length > prevMsgCount.current && away) {
      setNewWhileAway(true);
    }
    prevMsgCount.current = messages.length;
  }, [messages.length, away]);

  useEffect(() => {
    if (!away) setNewWhileAway(false);
  }, [away]);

  const liveToolCount = useMemo(() => {
    if (!busy || turns.length === 0) return 0;
    return turns[turns.length - 1]?.tools ?? 0;
  }, [busy, turns]);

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

  /** Remembers the topmost visible turn so a window change keeps it in place. */
  const captureAnchor = () => {
    const el = scroller.current;
    if (!el) return;
    const top = el.getBoundingClientRect().top;
    for (const node of el.querySelectorAll<HTMLElement>("[data-turn]")) {
      const box = node.getBoundingClientRect();
      if (box.bottom > top + 1) {
        anchorRef.current = { index: Number(node.dataset.turn), offset: box.top - top };
        return;
      }
    }
  };

  /** Slides the mounted turn window; clamped to the current turn count. */
  const moveView = (next: { start: number; end: number }, options: { anchor?: boolean; stick?: boolean } = {}) => {
    const len = turns.length;
    const start = Math.max(0, Math.min(next.start, len));
    const end = Math.max(start, Math.min(next.end, len));
    const cur = viewRef.current;
    if (start === cur.start && end === cur.end) return false;
    if (options.anchor) captureAnchor();
    if (options.stick) stickBottom.current = true;
    viewRef.current = { start, end };
    setView({ start, end });
    return true;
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
    setNewWhileAway(false);
    anchorRef.current = null;
    pendingJump.current = null;
    const next = { start: Math.max(0, turns.length - PAGE), end: turns.length };
    viewRef.current = next;
    stickBottom.current = true;
    setView(next);
  }, [sessionId]);

  // Keep the mounted window in step with the turn list: first data mounts the
  // newest page; new turns shift a pinned tail; while the reader is further up
  // the window stays put and the "new reply" pill offers the way back.
  useEffect(() => {
    const len = turns.length;
    const cur = viewRef.current;
    if (len === 0) {
      if (cur.start !== 0 || cur.end !== 0) {
        const empty = { start: 0, end: 0 };
        viewRef.current = empty;
        setView(empty);
      }
      return;
    }
    if (cur.end === 0 && cur.start === 0) {
      const next = { start: Math.max(0, len - PAGE), end: len };
      viewRef.current = next;
      stickBottom.current = pinned.current;
      setView(next);
      return;
    }
    if (cur.end > len || cur.start > len) {
      const start = Math.min(cur.start, Math.max(0, len - 1));
      const end = Math.max(start, Math.min(cur.end, len));
      const next = { start, end };
      viewRef.current = next;
      setView(next);
      return;
    }
    if (pinned.current && cur.end !== len) {
      const size = Math.min(MAX_MOUNTED, Math.max(PAGE, cur.end - cur.start));
      const next = { start: Math.max(0, len - size), end: len };
      viewRef.current = next;
      stickBottom.current = true;
      setView(next);
    }
  }, [turns.length]);

  useEffect(() => {
    if (!content.current) return;
    const observer = new ResizeObserver(() => {
      if (pinned.current && performance.now() >= holdUntil.current) toBottom(true);
    });
    observer.observe(content.current);
    return () => observer.disconnect();
  }, []);

  // The window moved: keep the turn at the reading line where it was (or
  // follow the tail when pinned), then glide to a jump target that was not
  // mounted until now.
  useLayoutEffect(() => {
    const el = scroller.current;
    if (!el) return;
    // Nothing mounted yet (the first data effect sets the window): keep the
    // pending tail flag for the commit that actually mounts the turns.
    if (view.start === 0 && view.end === 0) return;
    if (stickBottom.current) {
      stickBottom.current = false;
      place(el.scrollHeight);
    } else if (anchorRef.current) {
      const anchor = anchorRef.current;
      anchorRef.current = null;
      const target = el.querySelector<HTMLElement>(`[data-turn="${anchor.index}"]`);
      if (target) {
        const box = target.getBoundingClientRect();
        const top = box.top - el.getBoundingClientRect().top + el.scrollTop;
        place(top - anchor.offset);
      }
    }
    if (pendingJump.current !== null) {
      const index = pendingJump.current;
      pendingJump.current = null;
      const target = el.querySelector<HTMLElement>(`[data-turn="${index}"]`);
      if (target) animateToElement(target);
    }
  }, [view.start, view.end, sessionId]);

  const jump = (index: number) => {
    pinned.current = false;
    setAway(true);
    const target = scroller.current?.querySelector<HTMLElement>(`[data-turn="${index}"]`);
    if (target) {
      animateToElement(target);
      setActiveTurn(index);
      return;
    }
    const len = turns.length;
    const clamped = Math.max(0, Math.min(index, Math.max(0, len - 1)));
    pendingJump.current = clamped;
    moveView({ start: clamped, end: Math.min(len, clamped + PAGE) }, { anchor: false });
    setActiveTurn(clamped);
  };

  const jumpToBottom = () => {
    pinned.current = true;
    const len = turns.length;
    const cur = viewRef.current;
    const size = Math.min(MAX_MOUNTED, Math.max(PAGE, cur.end - cur.start || PAGE));
    const next = { start: Math.max(0, len - size), end: len };
    if (next.start === cur.start && next.end === cur.end) toBottom(true);
    else moveView(next, { stick: true });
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
        else if (command === "find") setFindOpen(true);
        else if (command === "prev") jumpRef.current(Math.max(0, activeRef.current - 1));
        else jumpRef.current(Math.min(last, activeRef.current + 1));
      }),
    [],
  );

  const stepFind = (delta: 1 | -1) => {
    if (findMatches.length === 0) return;
    const next = (safeFindIndex + delta + findMatches.length) % findMatches.length;
    setFindIndex(next);
    const target = findMatches[next];
    if (target && (target.turnIndex < view.start || target.turnIndex >= view.end)) {
      jump(target.turnIndex);
    }
  };

  const onScroll = () => {
    const el = scroller.current;
    if (!el) return;
    const len = turns.length;
    const cur = viewRef.current;
    const distance = el.scrollHeight - el.scrollTop - el.clientHeight;
    // Scrolling up (smaller scrollTop) is the reader leaving the tail.
    // Scrolling down must not arm the hold, or the view refuses to follow.
    if (!adjusting.current && el.scrollTop < lastTop.current - 4) {
      holdUntil.current = performance.now() + USER_SCROLL_HOLD;
    }
    lastTop.current = el.scrollTop;
    if (distance <= PIN_ENGAGE) {
      pinned.current = true;
      // The reader reached the bottom of the mounted window and there are
      // newer turns: slide one page down so they can keep reading.
      if (cur.end < len) {
        const size = Math.min(MAX_MOUNTED, Math.max(PAGE, cur.end - cur.start));
        const nextEnd = Math.min(len, cur.end + PAGE);
        moveView({ start: Math.max(0, nextEnd - size), end: nextEnd }, { anchor: true });
      }
    } else if (distance >= PIN_RELEASE) {
      pinned.current = false;
    }
    setAway((shown) => (shown ? distance > PIN_ENGAGE : distance > TO_BOTTOM_DISTANCE));
    if (!adjusting.current && el.scrollTop < LOAD_MARGIN && cur.start > 0) {
      const size = Math.min(MAX_MOUNTED, Math.max(PAGE, cur.end - cur.start) + PAGE);
      const nextStart = Math.max(0, cur.start - PAGE);
      moveView({ start: nextStart, end: Math.min(len, nextStart + size) }, { anchor: true });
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
  const pillMode = busy ? "live" : newWhileAway ? "new" : undefined;
  const stickyTurn = shownActive >= 0 && turns[shownActive]?.user ? turns[shownActive] : undefined;
  const stickyLabel = stickyTurn && away && !findOpen ? turnPreview(stickyTurn).title : "";

  return (
    <div className="thread" ref={threadRef}>
      <Scrubber turns={turns} active={shownActive} matchedTurns={matchedTurns} onJump={jump} />
      {stickyLabel && (
        <button
          type="button"
          className="thread-sticky-q"
          title={t("thread.jumpToQuestion")}
          onClick={() => jump(shownActive)}
        >
          <span className="thread-sticky-q-text">{stickyLabel}</span>
        </button>
      )}
      {findOpen && (
        <ThreadFind
          query={findQuery}
          caseSensitive={findCase}
          total={findMatches.length}
          activeIndex={safeFindIndex}
          containerRef={content}
          onQueryChange={setFindQuery}
          onToggleCase={() => setFindCase((v) => !v)}
          onPrev={() => stepFind(-1)}
          onNext={() => stepFind(1)}
          onClose={() => {
            setFindOpen(false);
            setFindQuery("");
          }}
        />
      )}
      <SelectionToolbar sessionId={sessionId} threadRef={threadRef} scrollRef={scroller} />
      <div className="thread-scroll" ref={scroller} onScroll={onScroll}>
        <div className="thread-column" ref={content}>
          {turns.slice(view.start, view.end).map((turn, i) => {
            const index = view.start + i;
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
        data-pill={pillMode}
        aria-hidden={!away}
        tabIndex={away ? 0 : -1}
        aria-label={t("thread.toBottom")}
        title={t("thread.toBottom")}
        onClick={() => {
          if (!away) return;
          pinned.current = true;
          holdUntil.current = 0;
          setAway(false);
          setNewWhileAway(false);
          setActiveTurn(-1);
          jumpToBottom();
        }}
      >
        {pillMode === "live" && (
          <>
            <span className="to-bottom-dot" aria-hidden="true" />
            <span className="to-bottom-label">
              {liveToolCount > 0
                ? t("thread.workingTools").replace("{0}", String(liveToolCount))
                : t("thread.workingLive")}
            </span>
          </>
        )}
        {pillMode === "new" && <span className="to-bottom-label">{t("thread.newReply")}</span>}
        <IconArrowDown />
      </button>
    </div>
  );
}
