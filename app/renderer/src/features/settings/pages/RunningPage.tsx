import { useCallback, useEffect, useRef, useState } from "react";
import { http } from "../../../api/http";
import type { DaemonJob, DaemonStats, Job, JobOutput } from "../../../api/types";
import { t } from "../../../lib/i18n";
import { IconChevronDown, IconPlay, IconRetry, IconStop, IconTrash } from "../../../primitives/icons";
import { useApp } from "../../../stores/app";
import { Card, Empty, Note, Section, State, errorText, formatCost, formatDateTime, formatNumber, wsApi } from "../common";

interface DaemonStatus {
  running: boolean;
  addr?: string;
  stats?: DaemonStats;
}

function baseName(path: string): string {
  const parts = path.replaceAll("\\", "/").split("/").filter(Boolean);
  return parts[parts.length - 1] ?? path;
}

async function fetchText(path: string): Promise<string> {
  const res = await fetch(path);
  if (!res.ok) throw new Error(res.statusText || "could not load logs");
  return res.text();
}

function BackgroundJobRow({ job, onStop }: { job: Job; onStop(job: Job): void }) {
  const [open, setOpen] = useState(false);
  const [output, setOutput] = useState<JobOutput | null>(null);
  const tail = useRef<HTMLPreElement>(null);

  useEffect(() => {
    if (!open) return;
    let timer = 0;
    let stopped = false;
    const poll = async () => {
      try {
        const next = await http.get<JobOutput>(wsApi(`/jobs/${encodeURIComponent(job.id)}/output`));
        if (stopped) return;
        setOutput(next);
        if (!next.done) timer = window.setTimeout(() => void poll(), 1500);
      } catch {
        // The job went away; the next list refresh drops it.
      }
    };
    void poll();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, [open, job.id]);

  useEffect(() => {
    if (tail.current) tail.current.scrollTop = tail.current.scrollHeight;
  }, [output]);

  return (
    <div className="run-job">
      <div className="run-job-head">
        <button type="button" className="run-job-toggle" aria-expanded={open} onClick={() => setOpen(!open)}>
          <IconChevronDown className="run-chevron" data-open={open || undefined} />
          <span className="run-job-title">{job.description || job.command}</span>
          <span className="setting-hint run-job-command">{job.command}</span>
          <State value={job.done ? job.status || "done" : "running"} error={job.exit_err} />
        </button>
        {!job.done && (
          <button type="button" className="button" onClick={() => onStop(job)}>
            <IconStop />
            {t("running.stop")}
          </button>
        )}
      </div>
      {job.started_at && <div className="setting-hint run-job-meta">{formatDateTime(Date.parse(job.started_at))}</div>}
      {open && (
        <pre className="run-output" ref={tail}>
          {output ? output.stdout + (output.stderr ? `\n${output.stderr}` : "") || t("running.noOutput") : "…"}
        </pre>
      )}
    </div>
  );
}

function DaemonJobRow({ job, onAction, busy }: { job: DaemonJob; onAction(job: DaemonJob, action: "cancel" | "pause" | "resume" | "retry" | "delete"): void; busy: string }) {
  const [open, setOpen] = useState(false);
  const [logs, setLogs] = useState("");
  const [logsError, setLogsError] = useState("");
  const [confirmDelete, setConfirmDelete] = useState(false);

  const loadLogs = async () => {
    setLogsError("");
    try {
      setLogs(await fetchText(`/api/daemon/jobs/${encodeURIComponent(job.id)}/logs?tail=16384`));
    } catch (err) {
      setLogsError(errorText(err));
    }
  };

  useEffect(() => {
    if (open) void loadLogs();
    // Reload logs when the job state changes while the row is open.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, job.status, job.finished_at]);

  const active = ["queued", "running", "paused"].includes(job.status);
  const terminal = ["succeeded", "failed", "cancelled", "interrupted"].includes(job.status);

  return (
    <div className="run-job">
      <div className="run-job-head">
        <button type="button" className="run-job-toggle" aria-expanded={open} onClick={() => setOpen(!open)}>
          <IconChevronDown className="run-chevron" data-open={open || undefined} />
          <span className="run-job-title">{job.prompt}</span>
          <State value={job.status} error={job.error} />
        </button>
        <div className="run-job-actions">
          {job.status === "running" && (
            <button type="button" className="button" disabled={busy === `pause:${job.id}`} onClick={() => onAction(job, "pause")}>
              {t("running.pause")}
            </button>
          )}
          {job.status === "paused" && (
            <button type="button" className="button" disabled={busy === `resume:${job.id}`} onClick={() => onAction(job, "resume")}>
              <IconPlay />
              {t("running.resume")}
            </button>
          )}
          {(active || job.status === "interrupted") && (
            <button type="button" className="button" disabled={busy === `cancel:${job.id}`} onClick={() => onAction(job, "cancel")}>
              <IconStop />
              {t("running.cancel")}
            </button>
          )}
          {!active && job.status !== "succeeded" && (
            <button type="button" className="button" disabled={busy === `retry:${job.id}`} onClick={() => onAction(job, "retry")}>
              <IconRetry />
              {t("running.retry")}
            </button>
          )}
          {terminal && (
            <button
              type="button"
              className="button"
              data-variant={confirmDelete ? "danger" : undefined}
              disabled={busy === `delete:${job.id}`}
              onClick={() => {
                if (!confirmDelete) {
                  setConfirmDelete(true);
                  return;
                }
                setConfirmDelete(false);
                onAction(job, "delete");
              }}
            >
              <IconTrash />
              {confirmDelete ? t("running.deleteConfirm") : t("running.delete")}
            </button>
          )}
        </div>
      </div>
      <div className="run-job-meta">
        <span className="setting-hint">{baseName(job.workspace)}</span>
        {job.agent && <span className="setting-hint">{job.agent}</span>}
        {job.model && <span className="setting-hint">{job.model}</span>}
        <span className="setting-hint">{t("running.attempts").replace("{used}", String(job.attempts)).replace("{max}", String(job.max_attempts))}</span>
        {(job.used_tokens > 0 || job.token_budget) && <span className="setting-hint">{formatNumber(job.used_tokens)}{job.token_budget ? ` / ${formatNumber(job.token_budget)}` : ""} {t("running.tokens")}</span>}
        {job.used_cost_usd > 0 && <span className="setting-hint">{formatCost(job.used_cost_usd)}{job.cost_budget_usd ? ` / ${formatCost(job.cost_budget_usd)}` : ""}</span>}
        {job.created_at ? <span className="setting-hint">{formatDateTime(job.created_at)}</span> : null}
      </div>
      {job.error && <div className="run-job-error">{job.error}</div>}
      {open && (
        <div className="run-job-detail">
          {job.result && <pre className="run-output">{job.result}</pre>}
          <div className="run-detail-head">
            <span className="settings-heading">{t("running.logs")}</span>
            <button type="button" className="button" onClick={() => void loadLogs()}>
              {t("env.refresh")}
            </button>
          </div>
          {logsError ? <Note tone="danger">{logsError}</Note> : <pre className="run-output">{logs || t("running.noLogs")}</pre>}
        </div>
      )}
    </div>
  );
}

export function RunningPage() {
  const toast = useApp((s) => s.toast);
  const [jobs, setJobs] = useState<Job[] | null>(null);
  const [daemon, setDaemon] = useState<DaemonStatus | null>(null);
  const [daemonJobs, setDaemonJobs] = useState<DaemonJob[] | null>(null);
  const [daemonError, setDaemonError] = useState("");
  const [busy, setBusy] = useState("");

  const loadJobs = useCallback(async () => {
    try {
      const list = await http.get<Job[]>(wsApi("/jobs"));
      setJobs(list ?? []);
    } catch {
      setJobs([]);
    }
  }, []);

  const loadDaemon = useCallback(async () => {
    try {
      const status = await http.get<DaemonStatus>("/api/daemon/status");
      setDaemon(status);
      setDaemonError("");
      const list = await http.get<{ jobs: DaemonJob[] }>("/api/daemon/jobs?limit=50");
      setDaemonJobs(list.jobs ?? []);
    } catch (err) {
      setDaemon({ running: false });
      setDaemonJobs([]);
      setDaemonError(errorText(err));
    }
  }, []);

  useEffect(() => {
    void loadJobs();
    void loadDaemon();
    const timer = window.setInterval(() => {
      void loadJobs();
      void loadDaemon();
    }, 4000);
    return () => window.clearInterval(timer);
  }, [loadJobs, loadDaemon]);

  const stopJob = async (job: Job) => {
    try {
      await http.del(wsApi(`/jobs/${encodeURIComponent(job.id)}`));
      toast(t("running.stopped"));
      await loadJobs();
    } catch (err) {
      toast(errorText(err), "danger");
    }
  };

  const daemonAction = async (job: DaemonJob, action: "cancel" | "pause" | "resume" | "retry" | "delete") => {
    setBusy(`${action}:${job.id}`);
    try {
      if (action === "delete") await http.del(`/api/daemon/jobs/${encodeURIComponent(job.id)}`);
      else await http.post(`/api/daemon/jobs/${encodeURIComponent(job.id)}/${action}`, {});
      await loadDaemon();
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      setBusy("");
    }
  };

  const stats = daemon?.stats;

  return (
    <>
      <Section title={t("running.sectionJobs")} hint={t("running.sectionJobsHint")}>
        {jobs === null ? (
          <Empty>{t("settings.loading")}</Empty>
        ) : jobs.length === 0 ? (
          <Empty>{t("running.noJobs")}</Empty>
        ) : (
          <Card>
            {jobs.map((job) => (
              <BackgroundJobRow key={job.id} job={job} onStop={(item) => void stopJob(item)} />
            ))}
          </Card>
        )}
      </Section>

      <Section
        title={t("running.sectionDaemon")}
        hint={t("running.sectionDaemonHint")}
        action={
          <button type="button" className="button" onClick={() => void loadDaemon()}>
            <IconRetry />
            {t("env.refresh")}
          </button>
        }
      >
        {daemon === null ? (
          <Empty>{t("settings.loading")}</Empty>
        ) : daemon.running ? (
          <>
            <Card>
              <div className="status-row settings-wrap-row">
                <State value="running" />
                {stats && (
                  <div className="settings-chips">
                    <span className="chip">{t("running.queued")}: {stats.queued}</span>
                    <span className="chip">{t("running.running")}: {stats.running}</span>
                    <span className="chip">{t("running.paused")}: {stats.paused}</span>
                    <span className="chip">{t("running.succeeded")}: {stats.succeeded}</span>
                    <span className="chip">{t("running.failed")}: {stats.failed}</span>
                    <span className="chip">{t("running.workers").replace("{used}", String(stats.active_workers)).replace("{max}", String(stats.max_concurrent))}</span>
                  </div>
                )}
              </div>
            </Card>
            {daemonJobs && daemonJobs.length > 0 ? (
              <Card>
                {daemonJobs.map((job) => (
                  <DaemonJobRow key={job.id} job={job} busy={busy} onAction={(item, action) => void daemonAction(item, action)} />
                ))}
              </Card>
            ) : (
              <Empty>{t("running.noDaemonJobs")}</Empty>
            )}
          </>
        ) : (
          <>
            <Empty>{t("running.daemonUnavailable")}</Empty>
            <Note>{t("running.daemonUnavailableHint")}</Note>
            {daemonError && <Note tone="warning">{daemonError}</Note>}
          </>
        )}
      </Section>
    </>
  );
}
