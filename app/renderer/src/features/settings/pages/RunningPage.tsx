import { useCallback, useEffect, useRef, useState } from "react";
import { http } from "../../../api/http";
import type { DaemonJob, DaemonStats, Job, JobOutput } from "../../../api/types";
import { t } from "../../../lib/i18n";
import { IconChevronDown, IconPlay, IconRetry, IconStop } from "../../../primitives/icons";
import { useApp } from "../../../stores/app";
import { Card, ConfirmButton, Empty, Note, Section, State, errorText, formatCost, formatDateTime, formatNumber, useWorkspaceId, wsApi } from "../common";

interface DaemonStatus {
  running: boolean;
  addr?: string;
  stats?: DaemonStats;
}

function baseName(path: string): string {
  const parts = path.replaceAll("\\", "/").split("/").filter(Boolean);
  return parts[parts.length - 1] ?? path;
}

function BackgroundJobRow({ job, wsId, busy, onStop }: { job: Job; wsId: string; busy: boolean; onStop(job: Job): void }) {
  const [open, setOpen] = useState(false);
  const [output, setOutput] = useState<JobOutput | null>(null);
  const [outputError, setOutputError] = useState("");
  const tail = useRef<HTMLPreElement>(null);

  useEffect(() => {
    if (!open || !wsId) return;
    let timer = 0;
    let stopped = false;
    const poll = async () => {
      try {
        const next = await http.get<JobOutput>(wsApi(`/jobs/${encodeURIComponent(job.id)}/output`, wsId));
        if (stopped) return;
        setOutput(next);
        setOutputError("");
        if (!next.done) timer = window.setTimeout(() => void poll(), 1500);
      } catch (err) {
        if (stopped) return;
        setOutputError(errorText(err));
        timer = window.setTimeout(() => void poll(), 3000);
      }
    };
    void poll();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, [open, job.id, wsId]);

  useEffect(() => {
    if (tail.current) tail.current.scrollTop = tail.current.scrollHeight;
  }, [output]);

  const text = output ? `${output.stdout ?? ""}${output.stderr ? `\n${output.stderr}` : ""}` : "";
  const statusTone = job.done ? (job.exit_err || job.status === "failed" ? "danger" : "success") : "info";

  return (
    <div className="run-job">
      <div className="run-job-head">
        <button type="button" className="run-job-toggle" aria-expanded={open} onClick={() => setOpen(!open)}>
          <IconChevronDown className="run-chevron" data-open={open || undefined} />
          <span className="run-job-title">{job.description || job.command}</span>
          <span className="setting-hint run-job-command">{job.command}</span>
          <State value={job.done ? job.status || "done" : "running"} tone={statusTone} error={job.exit_err} />
        </button>
        {!job.done && (
          <div className="run-job-actions">
            <button type="button" className="button" data-size="sm" disabled={busy} aria-label={`${t("running.stop")}: ${job.description || job.command}`} onClick={() => onStop(job)}>
              <IconStop />
              {t("running.stop")}
            </button>
          </div>
        )}
      </div>
      {job.started_at && <div className="setting-hint run-job-meta">{formatDateTime(Date.parse(job.started_at))}</div>}
      {open && (
        <>
          {outputError && <Note tone="warning">{outputError}</Note>}
          <pre className="run-output" ref={tail}>
            {output ? text || t("running.noOutput") : "…"}
          </pre>
        </>
      )}
    </div>
  );
}

function DaemonJobRow({ job, onAction, busy }: { job: DaemonJob; onAction(job: DaemonJob, action: "cancel" | "pause" | "resume" | "retry" | "delete"): void; busy: string }) {
  const [open, setOpen] = useState(false);
  const [logs, setLogs] = useState("");
  const [logsError, setLogsError] = useState("");
  const abortRef = useRef<AbortController | null>(null);

  const loadLogs = useCallback(async () => {
    abortRef.current?.abort();
    const ctrl = new AbortController();
    abortRef.current = ctrl;
    setLogsError("");
    try {
      const res = await fetch(`/api/daemon/jobs/${encodeURIComponent(job.id)}/logs?tail=16384`, { signal: ctrl.signal });
      if (!res.ok) throw new Error(res.statusText || "could not load logs");
      const text = await res.text();
      if (!ctrl.signal.aborted) setLogs(text);
    } catch (err) {
      if (!ctrl.signal.aborted) setLogsError(errorText(err));
    }
  }, [job.id]);

  useEffect(() => {
    if (open) void loadLogs();
    return () => {
      abortRef.current?.abort();
    };
  }, [open, job.status, job.finished_at, loadLogs]);

  const active = ["queued", "running", "paused"].includes(job.status);
  const terminal = ["succeeded", "failed", "cancelled", "interrupted"].includes(job.status);
  const tone = job.status === "succeeded" ? "success" : ["failed", "cancelled", "interrupted"].includes(job.status) ? "danger" : job.status === "running" ? "info" : undefined;

  return (
    <div className="run-job">
      <div className="run-job-head">
        <button type="button" className="run-job-toggle" aria-expanded={open} onClick={() => setOpen(!open)}>
          <IconChevronDown className="run-chevron" data-open={open || undefined} />
          <span className="run-job-title">{job.prompt}</span>
          <State value={job.status} tone={tone} error={job.error} />
        </button>
        <div className="run-job-actions">
          {job.status === "running" && (
            <button type="button" className="button" data-size="sm" aria-label={`${t("running.pause")}: ${job.prompt}`} disabled={busy === `pause:${job.id}`} onClick={() => onAction(job, "pause")}>
              {t("running.pause")}
            </button>
          )}
          {job.status === "paused" && (
            <button type="button" className="button" data-size="sm" aria-label={`${t("running.resume")}: ${job.prompt}`} disabled={busy === `resume:${job.id}`} onClick={() => onAction(job, "resume")}>
              <IconPlay />
              {t("running.resume")}
            </button>
          )}
          {(active || job.status === "interrupted") && (
            <button type="button" className="button" data-size="sm" aria-label={`${t("running.cancel")}: ${job.prompt}`} disabled={busy === `cancel:${job.id}`} onClick={() => onAction(job, "cancel")}>
              <IconStop />
              {t("running.cancel")}
            </button>
          )}
          {!active && job.status !== "succeeded" && (
            <button type="button" className="button" data-size="sm" aria-label={`${t("running.retry")}: ${job.prompt}`} disabled={busy === `retry:${job.id}`} onClick={() => onAction(job, "retry")}>
              <IconRetry />
              {t("running.retry")}
            </button>
          )}
          {terminal && (
            <ConfirmButton
              label={t("running.delete")}
              confirmLabel={t("running.deleteConfirm")}
              size="sm"
              ariaLabel={`${t("running.delete")}: ${job.prompt}`}
              disabled={busy === `delete:${job.id}`}
              onConfirm={() => onAction(job, "delete")}
            />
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
  const wsId = useWorkspaceId();
  const toast = useApp((s) => s.toast);
  const [jobs, setJobs] = useState<Job[] | null>(null);
  const [jobsError, setJobsError] = useState("");
  const [daemon, setDaemon] = useState<DaemonStatus | null>(null);
  const [daemonJobs, setDaemonJobs] = useState<DaemonJob[] | null>(null);
  const [daemonError, setDaemonError] = useState("");
  const [busy, setBusy] = useState("");
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const loadJobs = useCallback(async () => {
    if (!wsId) return;
    try {
      const list = await http.get<Job[]>(wsApi("/jobs", wsId));
      if (!mountedRef.current) return;
      setJobs(list ?? []);
      setJobsError("");
    } catch (err) {
      if (!mountedRef.current) return;
      setJobsError(errorText(err));
    }
  }, [wsId]);

  const loadDaemon = useCallback(async () => {
    try {
      const status = await http.get<DaemonStatus>("/api/daemon/status");
      if (!mountedRef.current) return;
      setDaemon(status);
      setDaemonError("");
      const list = await http.get<{ jobs: DaemonJob[] }>("/api/daemon/jobs?limit=50");
      if (!mountedRef.current) return;
      setDaemonJobs(list.jobs ?? []);
    } catch (err) {
      if (!mountedRef.current) return;
      setDaemon({ running: false });
      setDaemonJobs([]);
      setDaemonError(errorText(err));
    }
  }, []);

  useEffect(() => {
    let cancelled = false;
    let timer = 0;
    const tick = async () => {
      if (!document.hidden) {
        await Promise.allSettled([loadJobs(), loadDaemon()]);
      }
      if (!cancelled) timer = window.setTimeout(() => void tick(), 4000);
    };
    void tick();
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [loadJobs, loadDaemon]);

  const stopJob = async (job: Job) => {
    if (!wsId || busy === `stop:${job.id}`) return;
    setBusy(`stop:${job.id}`);
    try {
      await http.del(wsApi(`/jobs/${encodeURIComponent(job.id)}`, wsId));
      toast(t("running.stopped"));
      await loadJobs();
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      if (mountedRef.current) setBusy("");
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
      if (mountedRef.current) setBusy("");
    }
  };

  const stats = daemon?.stats;

  return (
    <>
      <Section title={t("running.sectionJobs")} hint={t("running.sectionJobsHint")}>
        {jobsError && <Note tone="danger">{jobsError}</Note>}
        {jobs === null ? (
          <Empty>{t("settings.loading")}</Empty>
        ) : jobs.length === 0 ? (
          <Empty>{t("running.noJobs")}</Empty>
        ) : (
          <Card>
            {jobs.map((job) => (
              <BackgroundJobRow key={job.id} job={job} wsId={wsId} busy={busy === `stop:${job.id}`} onStop={(item) => void stopJob(item)} />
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
