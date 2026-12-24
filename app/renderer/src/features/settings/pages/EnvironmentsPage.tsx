import { useCallback, useEffect, useState } from "react";
import { http } from "../../../api/http";
import type { DaemonStats, EnvironmentInfo } from "../../../api/types";
import { t } from "../../../lib/i18n";
import { IconRetry } from "../../../primitives/icons";
import { Switch } from "../../../primitives/ui";
import { useApp } from "../../../stores/app";
import { Card, Empty, Note, Row, Section, State, errorText, wsApi } from "../common";

interface DaemonStatus {
  running: boolean;
  addr?: string;
  stats?: DaemonStats;
}

export function EnvironmentsPage() {
  const toast = useApp((s) => s.toast);
  const openSettings = useApp((s) => s.openSettings);
  const [info, setInfo] = useState<EnvironmentInfo | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [daemon, setDaemon] = useState<DaemonStatus | null>(null);

  const load = useCallback(async () => {
    setError("");
    try {
      const [env, daemonStatus] = await Promise.allSettled([http.get<EnvironmentInfo>(wsApi("/environment")), http.get<DaemonStatus>("/api/daemon/status")]);
      if (env.status === "fulfilled") setInfo(env.value);
      else setError(errorText(env.reason));
      if (daemonStatus.status === "fulfilled") setDaemon(daemonStatus.value);
      else setDaemon({ running: false });
    } catch (err) {
      setError(errorText(err));
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (!info?.scanning) return;
    const timer = window.setTimeout(() => void load(), 1200);
    return () => window.clearTimeout(timer);
  }, [info?.scanning, load]);

  const toggleDetect = async (value: boolean) => {
    setBusy(true);
    try {
      const next = await http.post<EnvironmentInfo>(wsApi("/environment"), { detect_toolchains: value });
      setInfo(next);
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      setBusy(false);
    }
  };

  if (error) {
    return (
      <Section title={t("env.sectionSystem")}>
        <Note tone="danger">{error}</Note>
      </Section>
    );
  }
  if (!info) {
    return (
      <Section title={t("env.sectionSystem")}>
        <Empty>{t("settings.loading")}</Empty>
      </Section>
    );
  }

  return (
    <>
      <Section
        title={t("env.sectionSystem")}
        hint={t("env.sectionSystemHint")}
        action={
          <button type="button" className="button" onClick={() => void load()}>
            <IconRetry />
            {t("env.refresh")}
          </button>
        }
      >
        <Card>
          <Row title={t("env.os")}>
            <span className="chip">{info.os} · {info.arch}</span>
          </Row>
          <Row title={t("env.runtime")}>
            <span className="chip">{info.go_version}</span>
          </Row>
          <Row title={t("env.server")}>
            <span className="chip">{info.server_version || "—"}{info.server_platform ? ` · ${info.server_platform}` : ""}</span>
          </Row>
          <Row title={t("env.workspace")}>
            <span className="project-path" title={info.workspace_path}>
              {info.workspace_path}
            </span>
          </Row>
          <Row title={t("env.dataDir")}>
            <button type="button" className="link-button project-path" title={info.data_directory} onClick={() => window.atlas?.reveal(info.data_directory)}>
              {info.data_directory}
            </button>
          </Row>
          <Row title={t("env.agent")}>
            <div className="settings-chips">
              <State value={info.agent_ready ? "ready" : "not configured"} />
              {info.agent_busy && <State value="running" />}
              {info.active_mode && <span className="chip">{t("env.activeMode").replace("{mode}", info.active_mode)}</span>}
            </div>
          </Row>
          <Row title={t("env.daemon")} hint={t("env.daemonHint")}>
            <div className="settings-chips">
              <State value={daemon?.running ? "running" : "unavailable"} />
              <button type="button" className="link-button" onClick={() => openSettings("running")}>
                {t("env.openRunning")}
              </button>
            </div>
          </Row>
        </Card>
      </Section>

      <Section title={t("env.sectionTools")} hint={t("env.sectionToolsHint")}>
        <Card>
          <Row title={t("env.detect")} hint={t("env.detectHint")}>
            <Switch label={t("env.detect")} checked={info.detect_toolchains} onChange={(next) => void toggleDetect(next)} disabled={busy} />
          </Row>
          <div className="status-row settings-wrap-row">
            <span>{t("env.tools")}</span>
            <div className="settings-chips">
              {info.scanning ? (
                <span className="setting-hint">{t("env.scanning")}</span>
              ) : info.toolchains.length === 0 ? (
                <span className="setting-hint">{t("env.none")}</span>
              ) : (
                info.toolchains.map((tool) => (
                  <span key={tool.name} className="chip">
                    {tool.name} {tool.version}
                  </span>
                ))
              )}
            </div>
          </div>
          {!info.scanning && info.missing.length > 0 && (
            <div className="status-row settings-wrap-row">
              <span>{t("env.missing")}</span>
              <div className="settings-chips">
                {info.missing.map((name) => (
                  <span key={name} className="chip">
                    {name}
                  </span>
                ))}
              </div>
            </div>
          )}
        </Card>
        <Note>{t("env.detectNote")}</Note>
      </Section>
    </>
  );
}
