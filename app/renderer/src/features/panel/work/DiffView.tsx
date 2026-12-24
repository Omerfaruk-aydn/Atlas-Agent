// One file's diff: its header with the change letter and counts, then the
// lines in the picked layout (split only when the pane is wide enough), with
// word-level marks inside changed lines, rows for the untouched stretches,
// and an overview rail on the right edge.

import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import type { ThemedToken } from "shiki/core";
import { baseOf, buildDiff, dirOf, flattenRows, overviewMarkers, toSplitRows, type DiffRow, type DiffSeg, type ReviewDiff, type ReviewFile, type SplitLine } from "../../../lib/changes";
import { languageOfFile, useTokens } from "../../../lib/highlight";
import { t } from "../../../lib/i18n";
import { IconChevronUpSmall, IconReviewLines } from "./icons";
import { FileIcon } from "../FileIcon";
import { FileCounts } from "./WorkParts";

export type DiffMode = "split" | "unified";

const SPLIT_MIN_WIDTH = 620;
const LINE_EMPTY = "\u200b";

function statusKind(status: ReviewFile["status"]): "add" | "del" | "mix" {
  return status === "added" ? "add" : status === "deleted" ? "del" : "mix";
}

function statusLetter(status: ReviewFile["status"]): string {
  return status === "added" ? "A" : status === "deleted" ? "D" : status === "renamed" ? "R" : "M";
}

function tokenStyle(token: ThemedToken) {
  const style: React.CSSProperties = {};
  if (token.color) style.color = token.color;
  const font = token.fontStyle ?? 0;
  if (font & 1) style.fontStyle = "italic";
  if (font & 2) style.fontWeight = 700;
  return style;
}

function tokenSpans(tokens: ThemedToken[], keyBase: string): ReactNode[] {
  return tokens.map((token, i) => (
    <span key={`${keyBase}:${i}`} style={tokenStyle(token)}>
      {token.content}
    </span>
  ));
}

/** The parts of a line whose chars sit inside one of the marked ranges. */
function sliceTokens(tokens: ThemedToken[], ranges: [number, number][], side: "add" | "del"): ReactNode[] {
  const out: ReactNode[] = [];
  let pos = 0;
  let ri = 0;
  for (let ti = 0; ti < tokens.length; ti++) {
    const token = tokens[ti]!;
    const content = token.content;
    const end = pos + content.length;
    let cursor = pos;
    while (cursor < end) {
      while (ri < ranges.length && ranges[ri]![1] <= cursor) ri++;
      const range = ranges[ri];
      const inMark = !!range && range[0] <= cursor && cursor < range[1];
      const boundary = inMark ? Math.min(end, range![1]) : range && range[0] > cursor ? Math.min(end, range[0]) : end;
      const chunk = content.slice(cursor - pos, boundary - pos);
      if (chunk) {
        if (inMark) {
          out.push(
            <span key={`${ti}:${cursor}`} className="rw-mark" data-side={side}>
              {chunk}
            </span>,
          );
        } else {
          out.push(
            <span key={`${ti}:${cursor}`} style={tokenStyle(token)}>
              {chunk}
            </span>,
          );
        }
      }
      cursor = boundary;
    }
    pos = end;
  }
  return out;
}

function CodeLine({
  text,
  tokens,
  segs,
  side,
}: {
  text: string;
  tokens?: ThemedToken[];
  segs?: DiffSeg[];
  side: "add" | "del" | "ctx";
}) {
  const marked = !!segs && segs.some((seg) => seg.mark);
  if (!marked) {
    if (tokens && tokens.length > 0) return <>{tokenSpans(tokens, side)}</>;
    return <>{text || LINE_EMPTY}</>;
  }
  const ranges: [number, number][] = [];
  let at = 0;
  for (const seg of segs!) {
    if (seg.mark && seg.text.length > 0) ranges.push([at, at + seg.text.length]);
    at += seg.text.length;
  }
  const markSide = side === "del" ? "del" : "add";
  if (tokens && tokens.length > 0 && at === text.length) {
    return <>{sliceTokens(tokens, ranges, markSide)}</>;
  }
  return (
    <>
      {segs!.map((seg, i) =>
        seg.mark ? (
          <span key={i} className="rw-mark" data-side={markSide}>
            {seg.text}
          </span>
        ) : (
          <span key={i}>{seg.text}</span>
        ),
      )}
    </>
  );
}

function GapRow({ row, onReveal }: { row: DiffRow; onReveal(): void }) {
  return (
    <button type="button" className="rw-gap" onClick={onReveal} aria-expanded={false} aria-label={`${row.count} unmodified lines`}>
      <span className="rw-gap-chev">
        <IconChevronUpSmall />
      </span>
      <span className="rw-gap-text">{row.count} unmodified lines</span>
    </button>
  );
}

function UnifiedRow({
  row,
  oldTokens,
  newTokens,
  onReveal,
}: {
  row: DiffRow;
  oldTokens?: ThemedToken[][];
  newTokens?: ThemedToken[][];
  onReveal(key: string): void;
}) {
  if (row.kind === "gap") return <GapRow row={row} onReveal={() => onReveal(row.key ?? "")} />;
  const tokens = row.kind === "del" ? (row.oldNo ? oldTokens?.[row.oldNo - 1] : undefined) : row.newNo ? newTokens?.[row.newNo - 1] : undefined;
  return (
    <div className="rw-dl" data-kind={row.kind}>
      <span className="rw-ln">{row.oldNo ?? ""}</span>
      <span className="rw-ln">{row.newNo ?? ""}</span>
      <span className="rw-code">
        <CodeLine text={row.text ?? ""} tokens={tokens} segs={row.segs} side={row.kind === "add" ? "add" : row.kind === "del" ? "del" : "ctx"} />
      </span>
    </div>
  );
}

function SplitCell({ line, side, tokens }: { line: SplitLine | null | undefined; side: "del" | "add" | "ctx"; tokens?: ThemedToken[][] }) {
  if (!line) {
    return (
      <div className="rw-sc" data-side="blank">
        <span className="rw-ln" />
        <span className="rw-code" />
      </div>
    );
  }
  const lineTokens = line.no ? tokens?.[line.no - 1] : undefined;
  return (
    <div className="rw-sc" data-side={line.kind}>
      <span className="rw-ln">{line.no ?? ""}</span>
      <span className="rw-code">
        <CodeLine text={line.text} tokens={lineTokens} segs={line.segs} side={line.kind === "ctx" ? "ctx" : side} />
      </span>
    </div>
  );
}

function SplitView({
  rows,
  oldTokens,
  newTokens,
  onReveal,
}: {
  rows: DiffRow[];
  oldTokens?: ThemedToken[][];
  newTokens?: ThemedToken[][];
  onReveal(key: string): void;
}) {
  const split = useMemo(() => toSplitRows(rows), [rows]);
  return (
    <div className="rw-diff-body" data-layout="split">
      {split.map((row, i) => {
        if (row.type === "gap") return <GapRow key={`gap:${row.key}:${i}`} row={row.row!} onReveal={() => onReveal(row.key ?? "")} />;
        const leftKind = row.left?.kind === "del" ? "del" : row.left?.kind === "ctx" ? "ctx" : "del";
        const rightKind = row.right?.kind === "add" ? "add" : row.right?.kind === "ctx" ? "ctx" : "add";
        return (
          <div className="rw-split-row" key={i} data-type={row.type}>
            <SplitCell line={row.left} side={row.left?.kind === "ctx" ? "ctx" : leftKind} tokens={row.left?.kind === "ctx" ? newTokens : oldTokens} />
            <SplitCell line={row.right} side={rightKind} tokens={rightKind === "ctx" ? newTokens : newTokens} />
          </div>
        );
      })}
    </div>
  );
}

export function DiffView({
  file,
  diff,
  loading,
  mode,
  expand,
  onOpenFile,
  onRetry,
}: {
  file: ReviewFile;
  diff: ReviewDiff | null;
  loading?: boolean;
  mode: DiffMode;
  expand: boolean;
  onOpenFile?(path: string): void;
  onRetry?(): void;
}) {
  const [revealed, setRevealed] = useState<Set<string>>(new Set());
  const [width, setWidth] = useState(0);
  const rootRef = useRef<HTMLDivElement>(null);
  const scrollRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    setRevealed(new Set());
    if (scrollRef.current) scrollRef.current.scrollTop = 0;
  }, [file.path, diff?.oldContent, diff?.newContent]);

  useEffect(() => {
    const el = rootRef.current;
    if (!el) return;
    const apply = () => setWidth(el.clientWidth);
    apply();
    const observer = new ResizeObserver(apply);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  const language = useMemo(() => languageOfFile(file.path), [file.path]);
  const oldTokens = useTokens(diff?.oldContent ?? "", language, 140);
  const newTokens = useTokens(diff?.newContent ?? "", language, 140);

  const rows = useMemo(() => {
    if (!diff || diff.binary || diff.tooLarge || diff.error) return [];
    return buildDiff(diff.oldContent, diff.newContent, !expand);
  }, [diff, expand]);

  const effective = useMemo(() => flattenRows(rows, revealed), [rows, revealed]);
  const markers = useMemo(() => overviewMarkers(effective), [effective]);

  const reveal = (key: string) => {
    if (!key) return;
    setRevealed((prev) => new Set(prev).add(key));
  };

  // Same split preference as the host: on a narrow pane the unified drawing
  // is used while the toolbar keeps remembering the picked layout.
  const wantSplit = mode === "split";
  const split = wantSplit && width >= SPLIT_MIN_WIDTH;

  const retry = () => {
    onRetry?.();
  };

  const openFile = () => onOpenFile?.(file.path);

  let body: ReactNode;
  if (loading || (!diff && !loading)) {
    body = (
      <div className="rw-empty rw-empty-soft" role="status">
        <span className="rw-empty-text">{t("rv.loadingFile")}</span>
      </div>
    );
  } else if (diff?.error) {
    body = (
      <div className="rw-empty" role="alert">
        <IconReviewLines className="rw-empty-icon" />
        <strong className="rw-empty-title">{t("rv.diffFailed")}</strong>
        <span className="rw-empty-text rw-empty-wide">{diff.error}</span>
        <button type="button" className="rw-button" onClick={retry}>
          {t("rv.retry")}
        </button>
      </div>
    );
  } else if (diff?.binary || diff?.tooLarge) {
    body = (
      <div className="rw-empty" role="status">
        <IconReviewLines className="rw-empty-icon" />
        <strong className="rw-empty-title">{diff.tooLarge ? t("rv.tooLarge") : t("rv.binary")}</strong>
        <button type="button" className="rw-button" onClick={openFile}>
          {t("rv.openFile")}
        </button>
      </div>
    );
  } else if (rows.length === 0) {
    body = (
      <div className="rw-empty" role="status">
        <IconReviewLines className="rw-empty-icon" />
        <strong className="rw-empty-title">{t("rv.noDiff")}</strong>
      </div>
    );
  } else if (split) {
    body = <SplitView rows={effective} oldTokens={oldTokens ?? undefined} newTokens={newTokens ?? undefined} onReveal={reveal} />;
  } else {
    body = (
      <div className="rw-diff-body" data-layout="unified">
        {effective.map((row, i) =>
          row.kind === "gap" ? (
            <GapRow key={`gap:${row.key}:${i}`} row={row} onReveal={() => reveal(row.key ?? "")} />
          ) : (
            <UnifiedRow key={`${row.kind}:${row.oldNo ?? ""}:${row.newNo ?? ""}:${i}`} row={row} oldTokens={oldTokens ?? undefined} newTokens={newTokens ?? undefined} onReveal={reveal} />
          ),
        )}
      </div>
    );
  }

  const kind = statusKind(file.status);
  const dir = dirOf(file.path);
  return (
    <div className="rw-diff" ref={rootRef}>
      <div className="rw-diff-head">
        <span className="rw-status" data-k={kind}>
          {statusLetter(file.status)}
        </span>
        <FileIcon name={baseOf(file.path)} />
        <span className="rw-diff-file">{baseOf(file.path)}</span>
        {dir && (
          <span className="rw-diff-dir" title={file.path}>
            {dir}
          </span>
        )}
        <FileCounts additions={file.additions} removals={file.removals} />
      </div>
      <div className="rw-diff-scroll" ref={scrollRef}>
        {body}
      </div>
      {markers.length > 0 && (
        <div className="rw-overview" aria-hidden="true">
          {markers.map((marker, i) => (
            <span key={i} data-kind={marker.kind} style={{ top: `${marker.top}%`, height: `${marker.height}%` }} />
          ))}
        </div>
      )}
    </div>
  );
}
