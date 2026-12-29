// The files a turn changed, with a decision for each: keep the edit or undo
// it. Undo asks the gateway to put the old text back; it refuses when the file
// has changed since, so a later edit of the person's is never overwritten.
// "Kept" only records that the edit was looked at, on this computer.

import { useContext, useEffect, useState, type CSSProperties } from "react";
import { SideScope } from "../../lib/scope";
import { fileEdits, loadReviews, reviewKey, saveReview, type FileEdit, type Review } from "../../lib/chat";
import { baseName } from "../../lib/format";
import { t } from "../../lib/i18n";
import { userText, type Turn } from "../../lib/turns";
import { IconChevron, IconSearch } from "../../primitives/icons";
import { Collapse } from "../../primitives/motion";
import { useReview } from "../../stores/review";
import { ReviewPanel } from "./ReviewPanel";
import { Tip } from "../../primitives/ui";
import { useApp } from "../../stores/app";
import { usePanel } from "../../stores/panel";
import { IconUndo } from "./chatIcons";

export interface MiniDiffLine {
  kind: "add" | "del" | "ctx" | "gap";
  text: string;
}

/** Computes a compact contextual diff between `before` and `after` for inline preview. */
export function miniDiffLines(before: string, after: string, maxLines = 28): { lines: MiniDiffLine[]; truncated: number } {
  const a = before ? before.replace(/\r\n/g, "\n").split("\n") : [];
  const b = after ? after.replace(/\r\n/g, "\n").split("\n") : [];
  if (a.length === 0 && b.length === 0) return { lines: [], truncated: 0 };

  let prefix = 0;
  while (prefix < a.length && prefix < b.length && a[prefix] === b[prefix]) prefix++;
  let suffix = 0;
  while (suffix < a.length - prefix && suffix < b.length - prefix && a[a.length - 1 - suffix] === b[b.length - 1 - suffix]) {
    suffix++;
  }

  const out: MiniDiffLine[] = [];
  if (prefix > 0) {
    if (prefix > 1) out.push({ kind: "gap", text: "…" });
    out.push({ kind: "ctx", text: a[prefix - 1]! });
  }
  for (let i = prefix; i < a.length - suffix; i++) {
    out.push({ kind: "del", text: a[i]! });
  }
  for (let i = prefix; i < b.length - suffix; i++) {
    out.push({ kind: "add", text: b[i]! });
  }
  if (suffix > 0) {
    out.push({ kind: "ctx", text: a[a.length - suffix]! });
    if (suffix > 1) out.push({ kind: "gap", text: "…" });
  }
  if (out.length <= maxLines) return { lines: out, truncated: 0 };
  return { lines: out.slice(0, maxLines), truncated: out.length - maxLines };
}

function Row({
  file,
  state,
  busy,
  index,
  expanded,
  onTogglePreview,
  onOpenReview,
  onKeep,
  onUndo,
}: {
  file: FileEdit;
  state: Review | undefined;
  busy: boolean;
  index: number;
  expanded: boolean;
  onTogglePreview(): void;
  onOpenReview(): void;
  onKeep(): void;
  onUndo(): void;
}) {
  const canPreview = file.before !== undefined || file.after !== undefined;
  const diff = expanded && canPreview ? miniDiffLines(file.before ?? "", file.after ?? "") : null;
  return (
    <div className="edit-row-wrap" data-state={state} style={{ "--i": Math.min(index, 8) } as CSSProperties}>
      <div className="edit-row" title={file.path} data-state={state}>
        {canPreview ? (
          <button type="button" className="edit-row-toggle" aria-expanded={expanded} aria-label={`${t("edits.preview")} ${baseName(file.path)}`} onClick={onTogglePreview}>
            <IconChevron className="chevron edit-row-chev" />
            <span className="edit-name">{baseName(file.path)}</span>
          </button>
        ) : (
          <span className="edit-name">{baseName(file.path)}</span>
        )}
        {file.created && <span className="edit-new">{t("edits.created")}</span>}
        {!!file.additions && <span className="add">+{file.additions}</span>}
        {!!file.removals && <span className="del">−{file.removals}</span>}
        <span className="edit-decision">
          {state ? (
            <span className="edit-state" key={state} role="status">
              {state === "kept" ? t("edits.kept") : t("edits.undone")}
            </span>
          ) : (
            <>
              <Tip label={file.undoable ? t("edits.undo") : t("edits.noUndo")}>
                <button type="button" className="edit-button" data-action="undo" disabled={busy || !file.undoable} aria-label={`${t("edits.undo")} ${baseName(file.path)}`} onClick={onUndo}>
                  <IconUndo />
                  <span>{t("edits.undo")}</span>
                </button>
              </Tip>
              <button type="button" className="edit-button" data-action="keep" disabled={busy} aria-label={`${t("edits.keep")} ${baseName(file.path)}`} onClick={onKeep}>
                {t("edits.keep")}
              </button>
            </>
          )}
        </span>
      </div>
      {canPreview && (
        <Collapse open={expanded}>
          {diff && diff.lines.length > 0 && (
            <div className="edit-mini-diff">
              {diff.lines.map((line, li) => (
                <div key={li} className="edit-mini-line" data-kind={line.kind}>
                  <span className="edit-mini-sign" aria-hidden="true">
                    {line.kind === "add" ? "+" : line.kind === "del" ? "−" : line.kind === "gap" ? " " : " "}
                  </span>
                  <span className="edit-mini-text">{line.text || " "}</span>
                </div>
              ))}
              <div className="edit-mini-foot">
                {diff.truncated > 0 && (
                  <span className="edit-mini-more">{t("edits.moreLines").replace("{count}", String(diff.truncated))}</span>
                )}
                <button type="button" className="edit-mini-open" onClick={onOpenReview}>
                  {t("edits.openReview")}
                </button>
              </div>
            </div>
          )}
        </Collapse>
      )}
    </div>
  );
}

export function EditCard({ turn }: { turn: Turn }) {
  const openTool = usePanel((s) => s.openTool);
  const revert = useApp((s) => s.revertFile);
  const startReview = useReview((s) => s.start);
  const hydrate = useReview((s) => s.hydrate);
  const phase = useReview((s) => s.byTurn[turn.id]?.phase ?? "idle");
  const sessionId = useApp((s) => s.currentId);
  const side = useContext(SideScope);
  const busy = useApp((s) => !!s.currentId && !!s.busy[s.currentId]);
  const canReview = !side && !busy && !!sessionId && phase !== "starting" && phase !== "running";
  const edits = fileEdits(turn.steps);
  const [reviews, setReviews] = useState(loadReviews);
  const [working, setWorking] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [openPath, setOpenPath] = useState<string | null>(null);
  const hasEdits = edits.length > 0;
  useEffect(() => {
    if (hasEdits && sessionId) hydrate(turn.id, sessionId);
  }, [hasEdits, hydrate, sessionId, turn.id]);
  if (!hasEdits) return null;

  const review = () => {
    if (!sessionId) return;
    void startReview(turn.id, sessionId, edits.map((f) => f.path), turn.user ? userText(turn.user) : "");
  };

  const stateOf = (f: FileEdit) => reviews[reviewKey(turn.id, f.path)];
  const open = edits.filter((f) => !stateOf(f));
  const mark = (f: FileEdit, value: Review) => setReviews(saveReview(reviewKey(turn.id, f.path), value));

  const undo = async (f: FileEdit): Promise<boolean> => {
    const ok = await revert({ path: f.path, before: f.before, after: f.after });
    if (ok) mark(f, "undone");
    return ok;
  };

  const undoAll = async () => {
    setConfirming(false);
    setWorking(true);
    for (const f of open) if (f.undoable) await undo(f);
    setWorking(false);
  };

  const n = edits.length;
  return (
    <div className="files-card edit-card">
      <div className="files-head edit-head">
        <button type="button" className="edit-title" onClick={() => openTool("changes")} title={t("edits.open")}>
          <span>
            {n} {n === 1 ? t("thread.fileChanged") : t("thread.filesChanged")}
          </span>
          <IconChevron className="chevron" />
        </button>
        {canReview && (
          <Tip label={t("review.hint")}>
            <button type="button" className="edit-button" data-action="review" onClick={review}>
              <IconSearch />
              <span>{t(phase === "idle" ? "review.action" : "review.again")}</span>
            </button>
          </Tip>
        )}
        {open.length > 0 && (
          <span className="edit-bulk">
            {confirming ? (
              <>
                <span className="edit-confirm">{t("edits.confirmAll")}</span>
                <button type="button" className="edit-button" data-action="undo-all-confirm" onClick={() => void undoAll()}>
                  {t("edits.undoAll")}
                </button>
                <button type="button" className="edit-button" onClick={() => setConfirming(false)}>
                  {t("common.cancel")}
                </button>
              </>
            ) : (
              <>
                <button type="button" className="edit-button" data-action="undo-all" disabled={working || !open.some((f) => f.undoable)} onClick={() => setConfirming(true)}>
                  <IconUndo />
                  <span>{t("edits.undoAll")}</span>
                </button>
                <button type="button" className="edit-button" data-action="keep-all" disabled={working} onClick={() => open.forEach((f) => mark(f, "kept"))}>
                  {t("edits.keepAll")}
                </button>
              </>
            )}
          </span>
        )}
      </div>
      {edits.map((f, i) => (
        <Row
          key={f.path}
          file={f}
          state={stateOf(f)}
          busy={working}
          index={i}
          expanded={openPath === f.path}
          onTogglePreview={() => setOpenPath((cur) => (cur === f.path ? null : f.path))}
          onOpenReview={() => openTool("changes")}
          onKeep={() => mark(f, "kept")}
          onUndo={() => void undo(f)}
        />
      ))}
      <ReviewPanel turnId={turn.id} onRetry={review} />
    </div>
  );
}
