// A tool call as one quiet line of text: a verb and a dim argument. Details
// open on click; errors open by themselves.

import { structuredPatch } from "diff";
import { memo, useEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from "react";
import type { ToolCall, ToolResult } from "../../api/types";
import { clock, duration } from "../../lib/format";
import { languageOfFile } from "../../lib/highlight";
import { t } from "../../lib/i18n";
import { category, groupLabel, isDenied, toolArg, toolCommand, toolFile, toolMeta, toolVerb, type ToolMeta } from "../../lib/tools";
import { IconAlert, IconBan, IconCheck, IconChevron, IconCopy, IconDiff } from "../../primitives/icons";
import { AnimatedNumber, Collapse, Shimmer, useElapsed } from "../../primitives/motion";
import { usePanel } from "../../stores/panel";
import { Code } from "./CodeView";
import { GeneratedImages } from "./GeneratedImages";
import { Markdown } from "./Markdown";
import { McpAppButton } from "./McpApp";

type State = "running" | "waiting" | "success" | "error" | "denied" | "stopped";

const MAX_PREVIEW_LINES = 40;

export interface DiffLine {
  kind: "add" | "del" | "ctx" | "hunk";
  text: string;
}

export function diffLines(meta: ToolMeta): DiffLine[] {
  if (meta.old_content !== undefined || meta.new_content !== undefined) {
    const patch = structuredPatch("", "", meta.old_content ?? "", meta.new_content ?? "", "", "", { context: 2 });
    return patch.hunks.flatMap((hunk) => [
      { kind: "hunk" as const, text: `@@ ${hunk.oldStart} @@` },
      ...hunk.lines.map((line): DiffLine => ({ kind: line[0] === "+" ? "add" : line[0] === "-" ? "del" : "ctx", text: line.slice(1) })),
    ]);
  }
  return (meta.diff ?? "")
    .split("\n")
    .filter((line) => !line.startsWith("---") && !line.startsWith("+++") && !line.startsWith("Index:") && !line.startsWith("==="))
    .map((line): DiffLine => {
      if (line.startsWith("@@")) return { kind: "hunk", text: line };
      if (line.startsWith("+")) return { kind: "add", text: line.slice(1) };
      if (line.startsWith("-")) return { kind: "del", text: line.slice(1) };
      return { kind: "ctx", text: line.slice(1) };
    });
}

function InlineCopy({ text }: { text: string }) {
  const [done, setDone] = useState(false);
  return (
    <button
      type="button"
      className="tool-foot-btn"
      onClick={() => {
        void navigator.clipboard.writeText(text).then(() => {
          setDone(true);
          window.setTimeout(() => setDone(false), 1200);
        });
      }}
    >
      {done ? <IconCheck /> : <IconCopy />}
      <span>{done ? t("thread.copied") : t("thread.copy")}</span>
    </button>
  );
}

export function Diff({ meta, full }: { meta: ToolMeta; full?: boolean }) {
  const [expanded, setExpanded] = useState(!!full);
  const lines = useMemo(() => diffLines(meta), [meta]);
  const showAll = full || expanded;
  const shown = showAll ? lines : lines.slice(0, MAX_PREVIEW_LINES);
  const hidden = lines.length - shown.length;
  const raw = useMemo(() => lines.map((l) => (l.kind === "add" ? `+${l.text}` : l.kind === "del" ? `-${l.text}` : l.text)).join("\n"), [lines]);
  return (
    <div className="diff">
      {shown.map((line, i) => (
        <div key={i} data-kind={line.kind} style={{ "--i": i >= MAX_PREVIEW_LINES ? Math.min(i - MAX_PREVIEW_LINES, 12) : Math.min(i, 12) } as CSSProperties}>
          {line.text || " "}
        </div>
      ))}
      <div className="tool-foot">
        {!full && lines.length > MAX_PREVIEW_LINES && (
          <button type="button" className="tool-foot-btn" onClick={() => setExpanded((v) => !v)}>
            <span>{expanded ? t("thread.showLess") : t("tool.showAllLines").replace("{0}", String(hidden))}</span>
          </button>
        )}
        <button type="button" className="tool-foot-btn" onClick={() => usePanel.getState().openTool("changes")}>
          <IconDiff />
          <span>{t("tool.openDiff")}</span>
        </button>
        <InlineCopy text={raw} />
      </div>
    </div>
  );
}

function Preview({ text, language = "" }: { text: string; language?: string }) {
  const [expanded, setExpanded] = useState(false);
  const lines = useMemo(() => text.split("\n"), [text]);
  const shown = expanded ? text : lines.slice(0, MAX_PREVIEW_LINES).join("\n");
  const rest = lines.length - MAX_PREVIEW_LINES;
  return (
    <div className="tool-preview-wrap">
      <pre className="tool-output">
        {language ? <Code code={shown} language={language} delay={0} /> : shown}
      </pre>
      {(rest > 0 || text.length > 0) && (
        <div className="tool-foot">
          {rest > 0 && (
            <button type="button" className="tool-foot-btn" onClick={() => setExpanded((v) => !v)}>
              <span>{expanded ? t("thread.showLess") : t("tool.showAllLines").replace("{0}", String(rest))}</span>
            </button>
          )}
          <InlineCopy text={text} />
        </div>
      )}
    </div>
  );
}

/** The view tool numbers its lines and wraps them in tags; the file is what reads. */
function viewedText(content: string): string {
  return content
    .replace(/^<file>\n?/, "")
    .replace(/\n?<\/file>[\s\S]*$/, "")
    .split("\n")
    .map((line) => line.replace(/^\s*\d+\|/, ""))
    .join("\n");
}

function Body({ call, result, meta }: { call: ToolCall; result?: ToolResult; meta: ToolMeta }) {
  const cat = category(call.name);
  if ((cat === "edit" || cat === "write") && !result?.is_error && (meta.diff || meta.new_content !== undefined)) return <Diff meta={meta} />;
  if (cat === "shell") {
    const command = toolCommand(call);
    return (
      <>
        {command && <pre className="tool-command">$ {command}</pre>}
        {(meta.output ?? result?.content) ? <Preview text={meta.output ?? result?.content ?? ""} /> : null}
      </>
    );
  }
  if (cat === "image" && result && !result.is_error) return <GeneratedImages result={result} />;
  if (!result?.content) return null;
  if (cat === "read" && !result.is_error) return <Preview text={viewedText(result.content)} language={languageOfFile(toolFile(call))} />;
  return <Preview text={result.content} />;
}

/** Shows after two seconds, so quick calls never flash a number. */
function LiveTime({ from }: { from: number }) {
  const elapsed = useElapsed(from);
  return elapsed >= 2000 ? <span className="tool-time">{clock(elapsed)}</span> : null;
}

export interface ToolRowProps {
  call: ToolCall;
  result?: ToolResult;
  active: boolean;
  waiting: boolean;
  /** Replaces the call's own details, as a sub-agent's work does. */
  detail?: ReactNode;
  /** A dim line before the badges: what a sub-agent is doing now. */
  hint?: string;
  /** Open until the person says otherwise; a sub-agent is open while it works. */
  defaultOpen?: boolean;
}

/** Running spinner hands over to a check that draws itself, then fades —
 *  the quiet row keeps its alignment, only the state change is felt. */
function ToolStatus({ state }: { state: State }) {
  if (state === "running") return <span className="tool-spin" key="running" aria-hidden="true" />;
  if (state === "success") {
    return (
      <span className="tool-flash" key="success" aria-hidden="true">
        <IconCheck className="tool-ind tool-check" />
      </span>
    );
  }
  if (state === "error") return <IconAlert className="tool-ind" key="error" />;
  if (state === "denied") return <IconBan className="tool-ind" key="denied" />;
  return null;
}

export const ToolRow = memo(function ToolRow({ call, result, active, waiting, detail, hint, defaultOpen }: ToolRowProps) {
  const state: State = waiting ? "waiting" : result ? (isDenied(result) ? "denied" : result.is_error ? "error" : "success") : active ? "running" : "stopped";
  const [open, setOpen] = useState<boolean | null>(null);
  // A picture the person asked for is shown without a click. Errors stay
  // closed like every other row: the red verb and exit chip say enough,
  // and a failed command's output can be hundreds of lines nobody asked
  // to see spilled across the thread.
  const expanded = open ?? (!!defaultOpen || (state === "success" && category(call.name) === "image"));
  const meta = useMemo(() => toolMeta(result), [result]);
  const verb = toolVerb(call.name, state !== "running" && state !== "waiting");
  const arg = toolArg(call);
  const expandable = !!detail || !!result || !!toolCommand(call);
  const exit = meta.exit_code;
  const started = useRef(Date.now());
  // Only animate entry for genuinely newly spawned calls, never completed ones
  // remounted when switching back to a busy tab.
  const [fresh, setFresh] = useState(() => active && !result);
  useEffect(() => {
    if (!fresh) return;
    const timer = window.setTimeout(() => setFresh(false), 350);
    return () => window.clearTimeout(timer);
  }, [fresh]);

  return (
    <div className="tool" data-state={state} data-fresh={fresh || undefined}>
      <button type="button" className="tool-row" aria-expanded={expanded} disabled={!expandable} onClick={() => setOpen(!expanded)}>
        <ToolStatus state={state} />
        <span className="tool-verb">{state === "running" ? <Shimmer text={verb} /> : verb}</span>
        {arg && <span className="tool-arg">{arg}</span>}
        <span className="tool-meta">
          {hint && <span className="tool-hint">{hint}</span>}
          {state === "running" && <LiveTime from={started.current} />}
          {!!meta.additions && <span className="add">+{meta.additions}</span>}
          {!!meta.removals && <span className="del">−{meta.removals}</span>}
          {exit !== undefined && exit !== 0 && <span className="chip" data-tone="danger">exit {exit}</span>}
          {state === "waiting" && <span className="chip" data-tone="warning">{t("tool.waiting")}</span>}
          {state === "denied" && <span className="chip">{t("tool.denied")}</span>}
          {state === "stopped" && <span className="chip">{t("tool.stopped")}</span>}
          {state === "error" && <span className="chip" data-tone="danger">{t("tool.error")}</span>}
        </span>
        {expandable && <IconChevron className="chevron" />}
      </button>
      <Collapse open={expanded}>{detail ? <div className="tool-body">{detail}</div> : <div className="tool-body"><Body call={call} result={result} meta={meta} />{result && call.name.startsWith("mcp_") && <McpAppButton tool={call.name} />}</div>}</Collapse>
    </div>
  );
});

interface GroupCall {
  id: string;
  call: ToolCall;
  result?: ToolResult;
}

/** Calls made at once: one line with a count, each call one step in. */
export const ToolGroupRow = memo(function ToolGroupRow({ cat, calls, active, waiting }: { cat: string; calls: GroupCall[]; active: boolean; waiting: Set<string> }) {
  const done = calls.filter((c) => c.result).length;
  const failed = calls.some((c) => c.result?.is_error);
  const running = active && done < calls.length;
  const [open, setOpen] = useState<boolean | null>(null);
  // A failed group stays closed too (see ToolRow); only a permission
  // wait opens it, since the person must act.
  const expanded = open ?? calls.some((c) => waiting.has(c.call.id));
  const ordered = failed ? [...calls].sort((a, b) => Number(!!b.result?.is_error) - Number(!!a.result?.is_error)) : calls;
  const label = groupLabel(cat, calls[0].call.name, calls.length, !running);
  const [fresh, setFresh] = useState(() => running);
  useEffect(() => {
    if (!fresh) return;
    const timer = window.setTimeout(() => setFresh(false), 350);
    return () => window.clearTimeout(timer);
  }, [fresh]);

  return (
    <div className="tool" data-state={failed ? "error" : running ? "running" : "success"} data-fresh={fresh || undefined} data-group-open={expanded || undefined}>
      <button type="button" className="tool-row" data-sticky-group={expanded || undefined} aria-expanded={expanded} onClick={() => setOpen(!expanded)}>
        {failed && <IconAlert className="tool-ind" />}
        <span className="tool-verb">{running ? <Shimmer text={label} /> : label}</span>
        <span className="tool-meta">{running && <span className="tool-time"><AnimatedNumber value={done} />/{calls.length}</span>}</span>
        <IconChevron className="chevron" />
      </button>
      <Collapse open={expanded}>
        <div className="tool-group">
          {ordered.map((c) => (
            <ToolRow key={c.id} call={c.call} result={c.result} active={active} waiting={waiting.has(c.call.id)} />
          ))}
        </div>
      </Collapse>
    </div>
  );
});

export function ThinkingRow({ text, ms, live }: { text: string; ms: number; live: boolean }) {
  // Auto-collapse once thinking finishes unless the user explicitly toggled it.
  const [userOpen, setUserOpen] = useState<boolean | null>(null);
  const open = userOpen ?? false;
  const wasLive = useRef(live);
  useEffect(() => {
    if (wasLive.current && !live && userOpen === null) {
      setUserOpen(false);
    }
    wasLive.current = live;
  }, [live, userOpen]);
  return (
    <div className="tool" data-state={live ? "running" : "success"} data-fresh={live || undefined}>
      <button type="button" className="tool-row" aria-expanded={open} onClick={() => setUserOpen(!open)}>
        <span className="tool-verb">{live ? <Shimmer text={t("thread.thinking")} /> : t("thread.thought")}</span>
        {!live && ms >= 1000 && <span className="tool-arg">{duration(ms)}</span>}
        <span className="tool-meta" />
        <IconChevron className="chevron" />
      </button>
      <Collapse open={open}>
        <div className="tool-body thinking-body">
          <Markdown text={text} streaming={false} />
        </div>
      </Collapse>
    </div>
  );
}
