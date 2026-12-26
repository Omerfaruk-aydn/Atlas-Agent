// Compact status strip above the composer: live changed-files chip, pinned
// plan/todo progress bar, and pending diff review comments pill.

import { useEffect, useMemo, useState } from "react";
import type { Message, Todo } from "../../api/types";
import { reviewFromMessages } from "../../lib/changes";
import { t } from "../../lib/i18n";
import { IconCheck, IconChevronDown, IconDiff, IconList, IconSparkle, IconTrash } from "../../primitives/icons";
import { Collapse } from "../../primitives/motion";
import { useApp } from "../../stores/app";
import { formatDiffCommentsPrompt, useDiffComments } from "../../stores/diffComments";
import { usePanel } from "../../stores/panel";

const NO_MESSAGES: Message[] = [];
const NO_TODOS: Todo[] = [];

export function ComposerDockBar({ sessionId }: { sessionId: string | null }) {
  const root = useApp((s) => s.workspace?.path ?? "");
  const messages = useApp((s) => (sessionId ? (s.messages[sessionId] ?? NO_MESSAGES) : NO_MESSAGES));
  const todos = useApp((s) => (sessionId ? (s.sessions.find((x) => x.id === sessionId)?.todos ?? NO_TODOS) : NO_TODOS));
  const comments = useDiffComments((s) => s.comments);
  const hydrateComments = useDiffComments((s) => s.hydrate);
  const clearComments = useDiffComments((s) => s.clear);
  const [todosOpen, setTodosOpen] = useState(false);

  useEffect(() => {
    if (root) hydrateComments(root);
  }, [root, hydrateComments]);

  const changeTotals = useMemo(() => {
    if (!sessionId) return { files: 0, additions: 0, removals: 0 };
    const sessionReview = reviewFromMessages(messages, root, false);
    let additions = 0;
    let removals = 0;
    for (const f of sessionReview.files) {
      additions += f.additions;
      removals += f.removals;
    }
    return { files: sessionReview.files.length, additions, removals };
  }, [sessionId, messages, root]);

  const todoSummary = useMemo(() => {
    if (todos.length === 0) return null;
    const done = todos.filter((item) => item.status === "completed").length;
    const active = todos.find((item) => item.status === "in_progress") ?? todos.find((item) => item.status !== "completed");
    return {
      done,
      total: todos.length,
      percent: Math.round((done / todos.length) * 100),
      activeLabel: active?.active_form?.trim() || active?.content?.trim() || t("dock.planDone"),
    };
  }, [todos]);

  if (!sessionId) return null;

  const hasChanges = changeTotals.files > 0;
  const hasComments = comments.length > 0;
  if (!hasChanges && !todoSummary && !hasComments) return null;

  const sendComments = () => {
    if (comments.length === 0) return;
    const prompt = formatDiffCommentsPrompt(comments);
    const app = useApp.getState();
    if (app.busy[sessionId]) app.enqueue(sessionId, prompt);
    else void app.send(prompt, undefined, sessionId);
    clearComments();
    app.toast(t("rv.comment.sent"));
  };

  return (
    <div className="composer-dock-bar">
      {todoSummary && (
        <div className="dock-plan" data-open={todosOpen || undefined}>
          <button
            type="button"
            className="dock-plan-head"
            aria-expanded={todosOpen}
            onClick={() => setTodosOpen((open) => !open)}
          >
            <IconList className="dock-plan-icon" />
            <span className="dock-plan-count">
              {todoSummary.done}/{todoSummary.total}
            </span>
            <span className="dock-plan-track" aria-hidden="true">
              <span className="dock-plan-fill" style={{ inlineSize: `${todoSummary.percent}%` }} />
            </span>
            <span className="dock-plan-label">{todoSummary.activeLabel}</span>
            <IconChevronDown className="dock-plan-chev" />
          </button>
          <Collapse open={todosOpen}>
            {todosOpen && (
              <ul className="dock-plan-list">
                {todos.map((item, i) => {
                  const status = item.status === "completed" ? "done" : item.status === "in_progress" ? "active" : "pending";
                  return (
                    <li key={item.id ?? i} className="dock-plan-item" data-status={status}>
                      <span className="dock-plan-mark" aria-hidden="true">
                        {status === "done" ? <IconCheck /> : status === "active" ? <span className="dock-plan-spin" /> : <span className="dock-plan-dot" />}
                      </span>
                      <span className="dock-plan-text">{item.content}</span>
                    </li>
                  );
                })}
              </ul>
            )}
          </Collapse>
        </div>
      )}
      {(hasChanges || hasComments) && (
        <div className="dock-chips">
          {hasChanges && (
            <button
              type="button"
              className="dock-chip"
              data-kind="changes"
              onClick={() => usePanel.getState().openTool("changes")}
            >
              <IconDiff />
              <span>
                {t(changeTotals.files === 1 ? "dock.fileOne" : "dock.files").replace("{0}", String(changeTotals.files))}
              </span>
              {changeTotals.additions > 0 && <span className="dock-chip-add">+{changeTotals.additions}</span>}
              {changeTotals.removals > 0 && <span className="dock-chip-del">−{changeTotals.removals}</span>}
            </button>
          )}
          {hasComments && (
            <div className="dock-chip" data-kind="comments">
              <IconSparkle />
              <button
                type="button"
                className="dock-chip-action"
                onClick={() => usePanel.getState().openTool("changes")}
              >
                {t(comments.length === 1 ? "rv.comment.countOne" : "rv.comment.count").replace("{0}", String(comments.length))}
              </button>
              <button type="button" className="dock-chip-send" onClick={sendComments}>
                {t("composer.send")}
              </button>
              <button
                type="button"
                className="dock-chip-clear"
                aria-label={t("rv.comment.clear")}
                title={t("rv.comment.clear")}
                onClick={() => clearComments()}
              >
                <IconTrash />
              </button>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
