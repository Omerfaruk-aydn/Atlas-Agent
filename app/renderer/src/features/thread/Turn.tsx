// One user message and everything the agent did for it. While it runs the
// steps flow in the open; once done, long turns fold under "Worked for 2m 34s"
// and only the closing answer and the changed files stay visible.

import { memo, useContext, useEffect, useLayoutEffect, useRef, useState } from "react";
import type { Message } from "../../api/types";
import { clock, duration } from "../../lib/format";
import { lang, t } from "../../lib/i18n";
import { reducedMotion } from "../../lib/motion";
import { SideScope } from "../../lib/scope";
import { category } from "../../lib/tools";
import { finalTextStart, toolCalls, userAttachments, userFiles, userText, type PlanFallback, type Step, type Turn, type TurnContinuation, type UserFile } from "../../lib/turns";
import { IconAlert, IconChevron, IconFile, IconPencil, IconRewind, IconShield } from "../../primitives/icons";
import { LazyImage } from "../../primitives/LazyImage";
import { Collapse, Shimmer, ThinkingDots, useElapsed } from "../../primitives/motion";
import { Pop, Tip } from "../../primitives/ui";
import { useApp } from "../../stores/app";
import { EditCard } from "./EditCard";
import { CopyButton, Markdown } from "./Markdown";
import { MessageActions } from "./MessageActions";
import { SiteIcon } from "./SiteIcon";
import { StepView } from "./Steps";

const FOLD_MIN_TOOLS = 3;
const FOLD_MIN_MS = 15_000;
const STUCK_HEIGHT = 34;
// The sent message scrolls away with its turn; it does not pin to the
// top or follow the reader down the thread. (PIN_USER_MESSAGE gates
// the shrink-to-strip behavior in UserBubble.)
const PIN_USER_MESSAGE = false;
const EDITOR_MAX_HEIGHT = 320;

interface BubbleProps {
  text: string;
  files?: UserFile[];
  pendingFiles?: number;
  enter?: boolean;
  /** The stored message; without it the bubble offers no actions. */
  message?: Message;
}

function FileList({ files, pending = 0 }: { files: UserFile[]; pending?: number }) {
  return (
    <div className="user-files">
      {files.map((f, i) =>
        f.image ? (
          <LazyImage key={i} className="user-image" src={f.image} alt={f.name} />
        ) : (
          <span key={i} className="user-file">
            <IconFile />
            {f.name}
          </span>
        ),
      )}
      {pending > 0 && (
        <span className="user-file">
          <IconFile />
          {pending}
        </span>
      )}
    </div>
  );
}

/** The message turned into an input. Sending branches the chat from here. */
function MessageEditor({ text, files, onCancel, onSend }: { text: string; files: UserFile[]; onCancel(): void; onSend(text: string): void }) {
  const [value, setValue] = useState(text);
  const input = useRef<HTMLTextAreaElement>(null);
  const empty = !value.trim() && files.length === 0;

  useLayoutEffect(() => {
    const el = input.current;
    if (!el) return;
    el.style.blockSize = "auto";
    el.style.blockSize = `${Math.min(el.scrollHeight, EDITOR_MAX_HEIGHT)}px`;
  }, [value]);

  useEffect(() => {
    const el = input.current;
    el?.focus();
    el?.setSelectionRange(el.value.length, el.value.length);
  }, []);

  return (
    <div className="user-edit">
      {files.length > 0 && <FileList files={files} />}
      <textarea
        ref={input}
        rows={1}
        value={value}
        aria-label={t("edit.action")}
        onChange={(e) => setValue(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            e.preventDefault();
            e.stopPropagation();
            onCancel();
          } else if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
            e.preventDefault();
            if (!empty) onSend(value);
          }
        }}
      />
      <div className="user-edit-bar">
        <span className="user-edit-hint">{t("edit.hint")}</span>
        <button type="button" className="button" onClick={onCancel}>
          {t("common.cancel")}
        </button>
        <button type="button" className="button" data-variant="primary" disabled={empty} onClick={() => onSend(value)}>
          {t("edit.send")}
        </button>
      </div>
    </div>
  );
}

export function UserBubble({ text, files = [], pendingFiles = 0, enter, message }: BubbleProps) {
  const row = useRef<HTMLDivElement>(null);
  const sentinel = useRef<HTMLDivElement>(null);
  const bubble = useRef<HTMLDivElement>(null);
  const body = useRef<HTMLDivElement>(null);
  const atTopRef = useRef(false);
  const [atTop, setAtTop] = useState(false);
  const [saved, setSaved] = useState(0);
  const [editing, setEditing] = useState(false);
  const [clipped, setClipped] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const askRewind = useApp((s) => s.askRewind);
  const editMessage = useApp((s) => s.editMessage);
  const busy = useApp((s) => !!s.currentId && !!s.busy[s.currentId]);
  // An opened message stays open: the reader asked to see all of it.
  const stuck = atTop && !editing && !expanded;

  // The bubble shrinks to one line once it sticks to the top of the thread.
  // The height it gives up moves into its margin, so the thread below stays
  // put; otherwise the shrink itself would unstick it and it would flicker.
  useEffect(() => {
    const el = sentinel.current;
    const root = el?.closest(".thread-scroll");
    if (!PIN_USER_MESSAGE || !el || !root) return;
    const observer = new IntersectionObserver(
      ([entry]) => {
        if (!entry) return;
        const rootTop = entry.rootBounds?.top ?? 0;
        const top = entry.boundingClientRect.top;
        const stuck = atTopRef.current;
        // Stay collapsed until the sentinel is clearly back in view. A
        // one-pixel anchoring nudge used to flip the bubble, change its
        // height, and shake the thread so a scroll never landed.
        const next = stuck ? top <= rootTop + 24 : top < rootTop - 1 && !entry.isIntersecting;
        if (next === stuck) return;
        if (next) setSaved(Math.max(0, (bubble.current?.offsetHeight ?? 0) - STUCK_HEIGHT));
        atTopRef.current = next;
        setAtTop(next);
      },
      { root },
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  // Long text folds to a few lines. An off-screen turn has no layout yet, so
  // the size is watched rather than read once.
  useEffect(() => {
    const el = body.current;
    if (!el) return;
    const observer = new ResizeObserver(() => {
      if (!el.hasAttribute("data-open")) setClipped(el.scrollHeight > el.clientHeight + 1);
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, [text, editing]);

  if (editing && message) {
    return (
      <>
        <div ref={sentinel} className="user-sentinel" />
        <div className="user-row" ref={row} data-editing="">
          <MessageEditor
            text={text}
            files={files}
            onCancel={() => setEditing(false)}
            onSend={(next) => {
              setEditing(false);
              void editMessage(message.id, { text: next, attachments: userAttachments(message) });
            }}
          />
        </div>
      </>
    );
  }

  return (
    <>
      <div ref={sentinel} className="user-sentinel" />
      <div className="user-row" ref={row} data-stuck={stuck || undefined} style={stuck ? { marginBlockEnd: `calc(${saved}px - var(--atlas-space-2))` } : undefined}>
        {message && !stuck && (
          <div className="user-actions">
            <Tip label={t("rewind.action")}>
              <button type="button" className="icon-button" data-size="sm" aria-label={t("rewind.action")} onClick={() => void askRewind(message.id)}>
                <IconRewind />
              </button>
            </Tip>
            {!busy && (
              <Tip label={t("edit.action")}>
                <button type="button" className="icon-button" data-size="sm" aria-label={t("edit.action")} onClick={() => setEditing(true)}>
                  <IconPencil />
                </button>
              </Tip>
            )}
            <CopyButton text={text} />
          </div>
        )}
        <div
          ref={bubble}
          className="user-bubble"
          data-enter={enter || undefined}
          onClick={() => {
            if (stuck) row.current?.closest(".turn")?.scrollIntoView({ block: "start", behavior: reducedMotion() ? "auto" : "smooth" });
          }}
        >
          {(files.length > 0 || pendingFiles > 0) && !stuck && <FileList files={files} pending={pendingFiles} />}
          <div ref={body} className="user-text" data-open={expanded || undefined}>
            {text}
          </div>
          {(clipped || expanded) && !stuck && (
            <button type="button" className="user-more" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
              {t(expanded ? "thread.showLess" : "thread.showMore")}
            </button>
          )}
        </div>
      </div>
    </>
  );
}

const GATE_KINDS = new Set([
  "contract",
  "diff_guard",
  "plan_review",
  "review",
  "checklist",
  "stop_hook",
  "quality",
  "workers",
  "product_verify",
  "swarm",
  "truncation",
  "task_contract",
  "browser_contract",
  "workflow_queue",
  "continuation",
]);

function gateTitle(kind: string): string {
  if (GATE_KINDS.has(kind)) return t(`gate.kind.${kind}` as Parameters<typeof t>[0]);
  return t("gate.kind.continuation");
}

/** An automatic gate continuation: shown as a labelled notice, not the user's bubble. */
function ContinuationNote({ continuation, text }: { continuation: TurnContinuation; text: string }) {
  const [open, setOpen] = useState(false);
  return (
    <div className="gate-note" role="note">
      <div className="gate-note-row">
        <span className="gate-note-icon" aria-hidden="true">
          <IconShield />
        </span>
        <span className="gate-note-kicker">{t("gate.title")}</span>
        <span className="gate-note-kind">{gateTitle(continuation.kind)}</span>
        <span className="gate-note-reason" title={continuation.reason || undefined}>
          {continuation.reason || t("gate.reasonFallback")}
        </span>
        {text && (
          <button type="button" className="gate-note-toggle" aria-expanded={open} onClick={() => setOpen(!open)}>
            {t(open ? "gate.hideDetails" : "gate.showDetails")}
            <IconChevron className="chevron" />
          </button>
        )}
      </div>
      {text && (
        <Collapse open={open}>
          <div className="gate-note-body">{text}</div>
        </Collapse>
      )}
    </div>
  );
}

export function Working({ from }: { from: number }) {
  const elapsed = useElapsed(from);
  return (
    <div className="working" role="status">
      <ThinkingDots />
      <Shimmer text={t("thread.working")} />
      {elapsed >= 2000 && <span className="working-time">{clock(elapsed)}</span>}
    </div>
  );
}

/** "3 edits, 9 files read, 1 command". */
function summarize(turn: Turn): string {
  const counts: Record<string, number> = {};
  for (const { call } of toolCalls(turn.steps)) {
    const cat = category(call.name);
    counts[cat] = (counts[cat] ?? 0) + 1;
  }
  const tr = lang === "tr";
  const parts: string[] = [];
  const add = (cat: string, trLabel: string, enLabel: string) => {
    const n = counts[cat];
    if (n) parts.push(`${n} ${tr ? trLabel : enLabel}`);
  };
  add("edit", "düzenleme", "edits");
  add("write", "yeni dosya", "new files");
  add("read", "dosya okundu", "files read");
  add("search", "arama", "searches");
  add("shell", "komut", "commands");
  add("test", "kontrol", "checks");
  add("web", "web araması", "web searches");
  add("fetch", "sayfa", "pages");
  add("agent", "alt ajan", "subagents");
  return parts.join(", ");
}

function Sources({ turn }: { turn: Turn }) {
  const shown = turn.sources.slice(0, 3);
  return (
    <Pop
      className="sources"
      side="top"
      trigger={
        <button type="button" className="sources-chip">
          <span className="sources-stack">
            {shown.map((s) => (
              <SiteIcon key={s.url} host={s.host} />
            ))}
          </span>
          {turn.sources.length} {t("thread.sources")}
        </button>
      }
    >
      <div className="sources-list">
        {turn.sources.map((s) => (
          <button key={s.url} type="button" className="source-row" title={s.url} onClick={() => void window.atlas?.openExternal(s.url)}>
            <SiteIcon host={s.host} />
            <span className="source-title">{s.title}</span>
            <span className="source-host">{s.host}</span>
          </button>
        ))}
      </div>
    </Pop>
  );
}

function answerText(turn: Turn): string {
  return turn.steps
    .slice(finalTextStart(turn.steps))
    .flatMap((s) => (s.kind === "text" ? [s.text] : []))
    .join("\n\n");
}

function modelName(id: string): string {
  const catalog = useApp.getState().catalog;
  return catalog?.providers?.flatMap((p) => p.models).find((m) => m.id === id)?.name ?? id;
}

function TurnMeta({ turn, worked, last }: { turn: Turn; worked: number; last: boolean }) {
  const send = useApp((s) => s.send);
  const branchFrom = useApp((s) => s.branchFrom);
  const busy = useApp((s) => !!s.currentId && !!s.busy[s.currentId]);
  const side = useContext(SideScope);
  const answer = answerText(turn);
  const prompt = turn.user ? userText(turn.user) : "";
  const closing = [...turn.messages].reverse().find((m) => m.role === "assistant");
  return (
    <div className="turn-meta">
      {answer && closing && (
        <MessageActions
          messageId={closing.id}
          markdown={answer}
          onRegenerate={last && prompt && !busy && !turn.continuation ? () => void send(prompt) : undefined}
          onBranch={!busy && !side ? () => void branchFrom(closing.id) : undefined}
        />
      )}
      {turn.sources.length > 0 && <Sources turn={turn} />}
      <span className="turn-meta-text">
        {turn.model && modelName(turn.model)}
        {turn.model && worked >= 1000 && " · "}
        {worked >= 1000 && duration(worked)}
      </span>
    </div>
  );
}

/** The conversation was folded into a summary to free context. */
function Compaction({ turn, running }: { turn: Turn; running: boolean }) {
  const [open, setOpen] = useState(false);
  const summary = turn.steps.flatMap((s) => (s.kind === "text" ? [s.text] : [])).join("\n\n");
  return (
    <div className="compaction-wrap">
      <div className="compaction" data-running={running || undefined} role="status">
        <span className="compaction-line" />
        <span className="compaction-label">{running ? t("compact.running") : t("compact.done")}</span>
        {!running && summary && (
          <button type="button" className="compaction-link" aria-expanded={open} onClick={() => setOpen(!open)}>
            {t("compact.show")}
          </button>
        )}
        <span className="compaction-line" />
      </div>
      <Collapse open={open}><Markdown text={summary} streaming={false} /></Collapse>
    </div>
  );
}

export function CompactionRunning() {
  return (
    <div className="compaction" data-running="" role="status">
      <span className="compaction-line" />
      <span className="compaction-label">{t("compact.running")}</span>
      <span className="compaction-line" />
    </div>
  );
}

interface TurnProps {
  turn: Turn;
  index: number;
  active: boolean;
  last: boolean;
  waiting: Set<string>;
  unfoldAll: boolean;
}

/** The one-line note of a turn that went on with another model. */
function fallbackNote(f: PlanFallback): string {
  const base = f.until ? t("thread.planFallbackUntil") : t("thread.planFallback");
  let time = "";
  if (f.until) {
    const at = new Date(f.until * 1000);
    const sameDay = at.toDateString() === new Date().toDateString();
    time = at.toLocaleString(lang === "tr" ? "tr-TR" : "en-US", sameDay ? { hour: "2-digit", minute: "2-digit" } : { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
  }
  return base.replace("{from}", f.from).replace("{to}", f.to).replace("{time}", time);
}

function TurnBase({ turn, index, active, last, waiting, unfoldAll }: TurnProps) {
  const foldTurns = useApp((s) => s.ui.foldTurns);
  const showThinking = useApp((s) => s.ui.showThinking);
  const side = useContext(SideScope);
  const [unfolded, setUnfolded] = useState<boolean | null>(null);
  const [liveExpanded, setLiveExpanded] = useState(false);
  const worked = turn.endedAt - turn.startedAt;
  const foldable = foldTurns && !active && (turn.tools >= FOLD_MIN_TOOLS || (turn.tools > 0 && worked >= FOLD_MIN_MS));
  const finalAt = finalTextStart(turn.steps);
  // A turn that ended without an answer keeps its steps in view: they are the
  // only account of what happened.
  const open = unfolded ?? (unfoldAll || finalAt === turn.steps.length);
  const failed = turn.finish?.reason === "error";
  const stopped = turn.finish?.reason === "canceled";

  // Completion morph: when a live turn ends, its steps stay mounted-open
  // for one beat (the "Worked for …" header fades in above them), then the
  // Collapse closes them at the slow token instead of unmounting at once.
  const [justFinished, setJustFinished] = useState(false);
  const [holdOpen, setHoldOpen] = useState(false);
  const wasActive = useRef(active);
  useEffect(() => {
    const was = wasActive.current;
    wasActive.current = active;
    if (!was || active) return;
    setJustFinished(true);
    setHoldOpen(true);
    const foldAt = window.setTimeout(() => setHoldOpen(false), 280);
    const doneAt = window.setTimeout(() => setJustFinished(false), 950);
    return () => {
      window.clearTimeout(foldAt);
      window.clearTimeout(doneAt);
    };
  }, [active]);
  const stepsOpen = open || holdOpen;

  if (turn.summary) return <Compaction turn={turn} running={active} />;

  const renderSteps = (steps: Step[]) =>
    steps.map((step, i) => <StepView key={step.id} step={step} active={active} last={i === steps.length - 1} waiting={waiting} showThinking={showThinking} />);

  const liveCollapse = active && turn.steps.length > 4;
  const earlierSteps = liveCollapse ? turn.steps.slice(0, -2) : [];
  const recentSteps = liveCollapse ? turn.steps.slice(-2) : turn.steps;

  return (
    <section className="turn" data-turn={index} data-last={last || undefined} data-just-finished={justFinished || undefined}>
      {turn.user && turn.continuation && <ContinuationNote continuation={turn.continuation} text={userText(turn.user)} />}
      {turn.user && !turn.continuation && userText(turn.user) && (
        <UserBubble text={userText(turn.user)} files={userFiles(turn.user)} message={active || side ? undefined : turn.user} />
      )}
      <div className="turn-body">
        {foldable ? (
          <>
            <button type="button" className="worked" aria-expanded={stepsOpen} onClick={() => setUnfolded(!stepsOpen)}>
              {worked >= 1000 && <span className="worked-time">{lang === "tr" ? `${duration(worked)} ${t("thread.worked")}` : `${t("thread.worked")} ${duration(worked)}`}</span>}
              <span className="worked-summary">{summarize(turn)}</span>
              <IconChevron className="chevron" />
            </button>
            <Collapse open={stepsOpen}><div className="worked-steps">{renderSteps(turn.steps.slice(0, finalAt))}</div></Collapse>
            {renderSteps(turn.steps.slice(finalAt))}
          </>
        ) : liveCollapse ? (
          <>
            <button type="button" className="worked live-steps-toggle" aria-expanded={liveExpanded} onClick={() => setLiveExpanded((v) => !v)}>
              <span className="worked-summary">
                {t("thread.earlierSteps").replace("{count}", String(earlierSteps.length))}
              </span>
              <IconChevron className="chevron" />
            </button>
            <Collapse open={liveExpanded}><div className="worked-steps">{renderSteps(earlierSteps)}</div></Collapse>
            {renderSteps(recentSteps)}
          </>
        ) : (
          renderSteps(turn.steps)
        )}
        {turn.fallback && <div className="note-inline">{fallbackNote(turn.fallback)}</div>}
        {active && <Working from={turn.startedAt} />}
        {!active && stopped && (
          <div className="note-inline note-with-actions">
            <span>{t("thread.stopped")}</span>
            {last && !side && (
              <button
                type="button"
                className="turn-recovery-btn"
                onClick={() => void useApp.getState().send(t("turn.continuePrompt"))}
              >
                {t("turn.continue")}
              </button>
            )}
          </div>
        )}
        {!active && failed && (
          <div className="turn-error" role="alert">
            <IconAlert />
            <div className="turn-error-body">
              <div>{turn.finish?.message || t("tool.error")}</div>
              {turn.finish?.details && <div className="turn-error-details">{turn.finish.details}</div>}
              {!side && (
                <div className="turn-recovery-actions">
                  {turn.user && userText(turn.user).trim() && (
                    <button
                      type="button"
                      className="turn-recovery-btn"
                      onClick={() => void useApp.getState().send(userText(turn.user!))}
                    >
                      {t("turn.retry")}
                    </button>
                  )}
                  {/context|token|length|limit|overflow/i.test(`${turn.finish?.message ?? ""} ${turn.finish?.details ?? ""}`) && (
                    <button
                      type="button"
                      className="turn-recovery-btn"
                      onClick={() => {
                        void useApp.getState().summarize().then(() => {
                          if (turn.user && userText(turn.user).trim()) {
                            void useApp.getState().send(userText(turn.user));
                          }
                        });
                      }}
                    >
                      {t("turn.compactRetry")}
                    </button>
                  )}
                  <button
                    type="button"
                    className="turn-recovery-btn"
                    onClick={() => useApp.getState().openDialog("models")}
                  >
                    {t("turn.switchModel")}
                  </button>
                </div>
              )}
            </div>
          </div>
        )}
        {!active && turn.changes.length > 0 && <EditCard turn={turn} />}
        {!active && turn.model && <TurnMeta turn={turn} worked={worked} last={last} />}
      </div>
    </section>
  );
}

const sameMessages = (a: TurnProps, b: TurnProps) =>
  a.active === b.active &&
  a.last === b.last &&
  a.index === b.index &&
  a.unfoldAll === b.unfoldAll &&
  a.waiting === b.waiting &&
  a.turn.messages.length === b.turn.messages.length &&
  a.turn.messages.every((m, i) => m === b.turn.messages[i]);

export const TurnView = memo(TurnBase, sameMessages);
