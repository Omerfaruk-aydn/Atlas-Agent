// The Swarm side panel: shows the active coordinator task, member roster,
// background workers, team message board with @mention highlights, alerts,
// and controls to start or stop a swarm.

import { useEffect, useRef, useState } from "react";
import type { SwarmMemberState, SwarmMessage, SwarmWorkerState } from "../../api/types";
import { t, type Key } from "../../lib/i18n";
import { splitMentions, summarizeBudget, workerKindChip, workerTiming } from "../../lib/swarm";
import { IconAlert, IconClose, IconMultitask, IconPlay, IconRetry, IconStop } from "../../primitives/icons";
import { Tip } from "../../primitives/ui";
import { useApp } from "../../stores/app";
import { usePanelState } from "../../stores/panel";
import { useSwarm } from "../../stores/swarm";

import "./swarm-budget.css";

const POLL_MS = 2000;
const TICK_MS = 1000;

function fill(template: string, values: Record<string, string | number>): string {
  return template.replace(/\{(\w+)\}/g, (match, name: string) => (name in values ? String(values[name]) : match));
}

const MEMBER_STATE_LABEL: Record<SwarmMemberState, Key> = {
  working: "swarm.state.working",
  waiting: "swarm.state.waiting",
  done: "swarm.state.done",
};

const WORKER_STATE_LABEL: Record<SwarmWorkerState, Key> = {
  running: "swarm.worker.running",
  done: "swarm.worker.done",
  failed: "swarm.worker.failed",
  cancelled: "swarm.worker.cancelled",
};

const WORKER_KIND_LABEL: Record<"verifier" | "red" | "ghost_user", Key> = {
  verifier: "swarm.verifier",
  red: "swarm.red",
  ghost_user: "swarm.ghostUser",
};

const VERDICT_LABEL: Record<string, Key> = {
  pass: "swarm.verdict.pass",
  changes_required: "swarm.verdict.changes_required",
  blocked: "swarm.verdict.blocked",
  clean: "swarm.verdict.clean",
  findings: "swarm.verdict.findings",
  invalid: "swarm.verdict.invalid",
};

function verdictLabel(verdict: string): string {
  const key = VERDICT_LABEL[verdict];
  return key ? t(key) : verdict;
}

function formatTime(raw?: string): string {
  if (!raw) return "";
  const parsed = Date.parse(raw);
  if (!Number.isFinite(parsed)) return raw;
  return new Date(parsed).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

function BoardMessage({ message }: { message: SwarmMessage }) {
  const segments = splitMentions(message.text);
  return (
    <article className="swarm-msg">
      <header className="swarm-msg-head">
        <span className="swarm-msg-seq">#{message.seq}</span>
        <span className="swarm-msg-name">{message.name}</span>
        {message.to && message.to.length > 0 && (
          <span className="swarm-msg-to">
            → {message.to.map((name) => `@${name}`).join(", ")}
          </span>
        )}
        <span className="swarm-msg-time">{formatTime(message.time)}</span>
      </header>
      <p className="swarm-msg-body">
        {segments.map((seg, i) =>
          seg.mention ? (
            <span key={i} className="swarm-mention">
              {seg.text}
            </span>
          ) : (
            <span key={i}>{seg.text}</span>
          ),
        )}
      </p>
    </article>
  );
}

export function SwarmPanel() {
  const workspaceId = useApp((s) => s.workspace?.id ?? "");
  const sessionId = useApp((s) => s.currentId ?? "");
  const panelOpen = usePanelState().open;
  const status = useSwarm((s) => (sessionId ? s.status[sessionId] : undefined));
  const loading = useSwarm((s) => (sessionId ? !!s.loading[sessionId] : false));
  const busy = useSwarm((s) => !!(s.busy[sessionId] || s.busy[""]));
  const error = useSwarm((s) => s.error[sessionId] || s.error[""] || "");
  const refresh = useSwarm((s) => s.refresh);
  const start = useSwarm((s) => s.start);
  const stop = useSwarm((s) => s.stop);
  const clearError = useSwarm((s) => s.clearError);

  const [draft, setDraft] = useState("");
  const [hidden, setHidden] = useState(() => typeof document !== "undefined" && document.visibilityState === "hidden");
  const boardEnd = useRef<HTMLDivElement>(null);

  const active = !!status?.active;
  const members = status?.members ?? [];
  const workers = status?.workers ?? [];
  const messages = status?.messages ?? [];
  const alerts = status?.alerts ?? [];
  const budget = summarizeBudget(status?.budget);
  const maxWorkers = status?.max_workers && status.max_workers > 0 ? status.max_workers : undefined;
  const hasRunningWorker = workers.some((w) => w.state === "running");
  const [now, setNow] = useState(() => Date.now());

  // Keep elapsed times for running workers moving between polls.
  useEffect(() => {
    if (!hasRunningWorker) return;
    setNow(Date.now());
    const timer = window.setInterval(() => setNow(Date.now()), TICK_MS);
    return () => clearInterval(timer);
  }, [hasRunningWorker]);

  useEffect(() => {
    const onVis = () => setHidden(document.visibilityState === "hidden");
    document.addEventListener("visibilitychange", onVis);
    return () => document.removeEventListener("visibilitychange", onVis);
  }, []);

  // Load once when opened or when switching sessions.
  useEffect(() => {
    if (!panelOpen || hidden || !workspaceId || !sessionId) return;
    void refresh(sessionId);
  }, [panelOpen, hidden, workspaceId, sessionId, refresh]);

  // Poll every 2 s while visible and the swarm is active; stop when hidden or unmounted.
  useEffect(() => {
    if (!panelOpen || hidden || !workspaceId || !sessionId || !active) return;
    let cancelled = false;
    let timer = 0;
    const schedule = () => {
      timer = window.setTimeout(async () => {
        if (cancelled) return;
        const next = await refresh(sessionId);
        if (!cancelled && next?.active) schedule();
      }, POLL_MS);
    };
    schedule();
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [panelOpen, hidden, workspaceId, sessionId, active, refresh]);

  // Keep the latest board message in view.
  const lastSeq = messages[messages.length - 1]?.seq ?? 0;
  useEffect(() => {
    if (lastSeq > 0) boardEnd.current?.scrollIntoView({ block: "end" });
  }, [lastSeq]);

  const handleStart = async () => {
    const clean = draft.trim();
    if (!clean || busy) return;
    try {
      await start(clean, sessionId || undefined);
      setDraft("");
    } catch {
      // Inline error is already stored on useSwarm.
    }
  };

  return (
    <div className="swarm-panel">
      <header className="swarm-head">
        <div className="swarm-head-title">
          <IconMultitask />
          <h2>{t("swarm.title")}</h2>
          <span className="swarm-chip" data-state={active ? "active" : "inactive"}>
            {t(active ? "swarm.active" : "swarm.inactive")}
          </span>
        </div>
        <div className="swarm-head-actions">
          {sessionId && (
            <Tip label={t("swarm.refresh")}>
              <button
                type="button"
                className="icon-button"
                data-size="sm"
                aria-label={t("swarm.refresh")}
                disabled={loading}
                onClick={() => void refresh(sessionId)}
              >
                <IconRetry />
              </button>
            </Tip>
          )}
          {active && (
            <button
              type="button"
              className="button swarm-stop-btn"
              disabled={busy}
              onClick={() => void stop(sessionId || undefined)}
            >
              <IconStop />
              <span>{busy ? t("swarm.stopping") : t("swarm.stop")}</span>
            </button>
          )}
        </div>
      </header>

      <div className="swarm-scroll">
        {error && (
          <div className="swarm-banner" data-tone="danger" role="alert">
            <IconAlert />
            <span className="swarm-banner-text">{error}</span>
            <button
              type="button"
              className="icon-button"
              data-size="xs"
              aria-label={t("common.close")}
              onClick={() => clearError(sessionId || undefined)}
            >
              <IconClose />
            </button>
          </div>
        )}

        {alerts.length > 0 && (
          <section className="swarm-section" aria-label={t("swarm.alerts")}>
            {alerts.map((alert, i) => (
              <div key={i} className="swarm-banner" data-tone="warning" role="status">
                <IconAlert />
                <span className="swarm-banner-text">{alert}</span>
              </div>
            ))}
          </section>
        )}

        {budget && (
          <section className="swarm-budget" data-level={budget.level} aria-label={t("swarm.budget")}>
            <div className="swarm-budget-figures">
              <span className="swarm-budget-label">{t("swarm.budget")}</span>
              {budget.usd && <span>{budget.usd}</span>}
              {budget.tokens && <span>{fill(t("swarm.budgetTokens"), { tokens: budget.tokens })}</span>}
              {budget.level !== "ok" && (
                <span className="swarm-budget-note" role="status">
                  {t(budget.level === "exhausted" ? "swarm.budgetExhausted" : "swarm.budgetNearCap")}
                </span>
              )}
            </div>
            {budget.ratio !== undefined && (
              <div
                className="swarm-budget-bar"
                role="progressbar"
                aria-label={t("swarm.budget")}
                aria-valuemin={0}
                aria-valuemax={100}
                aria-valuenow={Math.round(budget.ratio * 100)}
              >
                <div className="swarm-budget-fill" style={{ inlineSize: `${Math.round(budget.ratio * 100)}%` }} />
              </div>
            )}
          </section>
        )}

        {active ? (
          <section className="swarm-section swarm-task-card">
            <div className="swarm-section-head">
              <h3>{t("swarm.taskLabel")}</h3>
              {status?.started_at && <span className="swarm-meta">{formatTime(status.started_at)}</span>}
            </div>
            <p className="swarm-task-text">{status?.task || "—"}</p>
          </section>
        ) : (
          <section className="swarm-section swarm-start-box">
            <p className="swarm-hint">{t("swarm.emptyHint")}</p>
            <textarea
              className="swarm-input"
              rows={3}
              value={draft}
              placeholder={t("swarm.taskPlaceholder")}
              aria-label={t("swarm.taskPlaceholder")}
              onChange={(e) => setDraft(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
                  e.preventDefault();
                  void handleStart();
                }
              }}
            />
            <div className="swarm-start-actions">
              <button
                type="button"
                className="button"
                data-variant="primary"
                disabled={busy || !draft.trim() || !workspaceId}
                onClick={() => void handleStart()}
              >
                <IconPlay />
                <span>{busy ? t("swarm.starting") : t("swarm.start")}</span>
              </button>
            </div>
          </section>
        )}

        {(active || members.length > 0) && (
          <section className="swarm-section">
            <div className="swarm-section-head">
              <h3>{t("swarm.members")}</h3>
              <span className="swarm-count">{members.length}</span>
            </div>
            {members.length === 0 ? (
              <p className="swarm-empty">{t("swarm.noMembers")}</p>
            ) : (
              <ul className="swarm-list">
                {members.map((m) => (
                  <li key={m.name} className="swarm-row">
                    <div className="swarm-row-main">
                      <span className="swarm-name">{m.name}</span>
                      <span className="swarm-chip" data-state={m.state}>
                        {t(MEMBER_STATE_LABEL[m.state] ?? "swarm.state.waiting")}
                      </span>
                    </div>
                    <div className="swarm-row-meta">
                      {m.since && (
                        <span>
                          {t("swarm.since")} {formatTime(m.since)}
                        </span>
                      )}
                      {m.last_post && (
                        <span>
                          {t("swarm.lastPost")}: {formatTime(m.last_post)}
                        </span>
                      )}
                    </div>
                  </li>
                ))}
              </ul>
            )}
          </section>
        )}

        {(active || workers.length > 0) && (
          <section className="swarm-section">
            <div className="swarm-section-head">
              <h3>{t("swarm.workers")}</h3>
              <span className="swarm-count">
                {maxWorkers ? `${workers.length} · ${fill(t("swarm.workerLimit"), { limit: maxWorkers })}` : workers.length}
              </span>
            </div>
            {workers.length === 0 ? (
              <p className="swarm-empty">{t("swarm.noWorkers")}</p>
            ) : (
              <ul className="swarm-list">
                {workers.map((w) => {
                  const timing = workerTiming(w, now);
                  const chip = workerKindChip(w);
                  return (
                    <li key={w.id} className="swarm-row">
                      <div className="swarm-row-main">
                        <span className="swarm-name-group">
                          <span className="swarm-name" title={w.id}>
                            {w.label || w.id}
                          </span>
                          {chip && (
                            <span className="swarm-chip" data-state={chip.kind} data-verdict={chip.verdict}>
                              {t(WORKER_KIND_LABEL[chip.kind])}
                              {chip.verdict && `: ${verdictLabel(chip.verdict)}`}
                              {chip.persona && `: ${chip.persona}`}
                            </span>
                          )}
                        </span>
                        <span className="swarm-chip" data-state={w.state}>
                          {t(WORKER_STATE_LABEL[w.state] ?? "swarm.worker.running")}
                        </span>
                      </div>
                      {(w.started_at || timing.elapsed) && (
                        <div className="swarm-row-meta">
                          {w.started_at && <span>{formatTime(w.started_at)}</span>}
                          {timing.elapsed && <span>{timing.elapsed}</span>}
                          {timing.idle && <span>{fill(t("swarm.idle"), { time: timing.idle })}</span>}
                        </div>
                      )}
                    </li>
                  );
                })}
              </ul>
            )}
          </section>
        )}

        {(active || messages.length > 0) && (
          <section className="swarm-section swarm-board-section">
            <div className="swarm-section-head">
              <h3>{t("swarm.board")}</h3>
              <span className="swarm-count">{messages.length}</span>
            </div>
            {messages.length === 0 ? (
              <p className="swarm-empty">{t("swarm.noMessages")}</p>
            ) : (
              <div className="swarm-board">
                {messages.map((msg) => (
                  <BoardMessage key={msg.seq} message={msg} />
                ))}
                <div ref={boardEnd} />
              </div>
            )}
          </section>
        )}
      </div>
    </div>
  );
}
