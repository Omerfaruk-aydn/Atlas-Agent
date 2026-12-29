import { useCallback, useEffect, useState } from "react";
import { http } from "../../../api/http";
import type { Bootstrap, DeveloperInfo } from "../../../api/types";
import { t } from "../../../lib/i18n";
import { Switch } from "../../../primitives/ui";
import { useApp } from "../../../stores/app";
import { Card, Empty, Note, Row, Section, State, errorText, useWorkspaceId, wsApi } from "../common";

interface AppInfo {
  version: string;
  core: string;
  platform: string;
  packaged: boolean;
  electron: string;
  userData?: string;
  logs?: string;
}

export function DeveloperPage() {
  const wsId = useWorkspaceId();
  const toast = useApp((s) => s.toast);
  const workspace = useApp((s) => s.workspace);
  const git = useApp((s) => s.git);
  const [appInfo, setAppInfo] = useState<AppInfo | null>(null);
  const [boot, setBoot] = useState<Bootstrap | null>(null);
  const [dev, setDev] = useState<DeveloperInfo | null>(null);
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const load = useCallback(async (isCancelled?: () => boolean) => {
    setError("");
    const tasks = [
      window.atlas?.appInfo() ?? Promise.resolve(null),
      http.get<Bootstrap>("/api/bootstrap"),
      wsId ? http.get<DeveloperInfo>(wsApi("/developer", wsId)) : Promise.resolve(null),
    ] as const;
    const [infoRes, bootRes, devRes] = await Promise.allSettled(tasks);
    if (isCancelled?.()) return;
    if (infoRes.status === "fulfilled") setAppInfo(infoRes.value as AppInfo | null);
    if (bootRes.status === "fulfilled") setBoot(bootRes.value as Bootstrap);
    else setError(errorText(bootRes.reason));
    if (devRes.status === "fulfilled") setDev(devRes.value as DeveloperInfo | null);
    else if (wsId) setError((cur) => cur || errorText(devRes.reason));
    setLoaded(true);
  }, [wsId]);

  useEffect(() => {
    let cancelled = false;
    void load(() => cancelled);
    return () => {
      cancelled = true;
    };
  }, [load]);

  const toggle = async (change: { debug?: boolean; debug_lsp?: boolean }) => {
    if (!dev || !wsId || busy) return;
    setBusy(true);
    try {
      await http.post(wsApi("/developer", wsId), { debug: change.debug ?? dev.debug, debug_lsp: change.debug_lsp ?? dev.debug_lsp });
      setDev({ ...dev, debug: change.debug ?? dev.debug, debug_lsp: change.debug_lsp ?? dev.debug_lsp });
      toast(t("dev.savedNote"));
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      setBusy(false);
    }
  };

  const diagnostics = () => {
    const sessions = useApp.getState().sessions;
    return JSON.stringify(
      {
        generated_at: new Date().toISOString(),
        app: appInfo,
        bootstrap: boot ? { instance: boot.instance, version: boot.version, server: boot.server, workspaces: boot.workspaces } : null,
        workspace,
        developer: dev,
        git,
        settings: useApp.getState().settings,
        sessions: { total: sessions.length, busy: sessions.filter((item) => item.is_busy).length },
      },
      null,
      2,
    );
  };

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(diagnostics());
      toast(t("dev.copied"));
    } catch {
      toast(t("dev.copyFailed"), "danger");
    }
  };

  const save = async () => {
    try {
      const path = await window.atlas?.saveText("atlas-diagnostics.json", diagnostics());
      if (path) toast(t("dev.saved"));
    } catch (err) {
      toast(errorText(err), "danger");
    }
  };

  if (!loaded) {
    return (
      <Section title={t("dev.sectionVersions")}>
        <Empty>{t("settings.loading")}</Empty>
      </Section>
    );
  }

  return (
    <>
      {error && <Note tone="danger">{error}</Note>}
      <Section title={t("dev.sectionVersions")} hint={t("dev.sectionVersionsHint")}>
        <Card>
          <Row title={t("dev.app")}>
            <span className="chip">{appInfo?.version || "—"}</span>
          </Row>
          <Row title={t("dev.core")}>
            <span className="chip">{appInfo?.core || "—"}</span>
          </Row>
          <Row title={t("dev.electron")}>
            <span className="chip">{appInfo?.electron || "—"}</span>
          </Row>
          <Row title={t("dev.server")}>
            <span className="chip">{boot?.server?.version || "—"}</span>
          </Row>
          <Row title={t("dev.platform")}>
            <span className="chip">{appInfo?.platform || "—"}{boot?.server?.platform ? ` · ${boot.server.platform}` : ""}</span>
          </Row>
        </Card>
      </Section>

      <Section title={t("dev.sectionConnection")} hint={t("dev.sectionConnectionHint")}>
        {boot && (
          <Card>
            <Row title={t("dev.address")}>
              <span className="project-path">{boot.server?.address || "—"}</span>
            </Row>
            <Row title={t("dev.reachable")}>
              <State value={boot.server?.reachable ? t("dev.reachableYes") : t("dev.reachableNo")} tone={boot.server?.reachable ? "success" : "danger"} />
            </Row>
            <Row title={t("dev.instance")}>
              <span className="chip">{boot.instance}</span>
            </Row>
          </Card>
        )}
      </Section>

      <Section title={t("dev.sectionPaths")} hint={t("dev.sectionPathsHint")}>
        <Card>
          <Row title={t("dev.workspace")}>
            <button
              type="button"
              className="link-button project-path"
              title={workspace?.path || undefined}
              disabled={!workspace?.path}
              onClick={() => {
                if (workspace?.path) void window.atlas?.reveal(workspace.path);
              }}
            >
              {workspace?.path ?? "—"}
            </button>
          </Row>
          {dev?.config_file && (
            <Row title={t("dev.configFile")}>
              <button type="button" className="link-button project-path" title={dev.config_file} onClick={() => void window.atlas?.reveal(dev.config_file)}>
                {dev.config_file}
              </button>
            </Row>
          )}
          {appInfo?.userData && (
            <Row title={t("dev.userData")}>
              <button type="button" className="link-button project-path" title={appInfo.userData} onClick={() => void window.atlas?.reveal(appInfo.userData!)}>
                {appInfo.userData}
              </button>
            </Row>
          )}
          {appInfo?.logs && (
            <Row title={t("dev.logs")}>
              <button type="button" className="link-button project-path" title={appInfo.logs} onClick={() => void window.atlas?.reveal(appInfo.logs!)}>
                {appInfo.logs}
              </button>
            </Row>
          )}
        </Card>
      </Section>

      <Section title={t("dev.sectionLogging")} hint={t("dev.sectionLoggingHint")}>
        {dev && (
          <>
            <Card>
              <Row title={t("dev.debug")} hint={t("dev.debugHint")}>
                <Switch label={t("dev.debug")} checked={dev.debug} disabled={busy} onChange={(next) => void toggle({ debug: next })} />
              </Row>
              <Row title={t("dev.debugLsp")} hint={t("dev.debugLspHint")}>
                <Switch label={t("dev.debugLsp")} checked={dev.debug_lsp} disabled={busy} onChange={(next) => void toggle({ debug_lsp: next })} />
              </Row>
            </Card>
            <Note>{t("dev.restartNote")}</Note>
          </>
        )}
      </Section>

      <Section title={t("dev.sectionDiagnostics")} hint={t("dev.diagnosticsHint")}>
        <Card>
          <Row title={t("dev.copyDiagnostics")} hint={t("dev.diagnosticsNote")}>
            <button type="button" className="button" onClick={() => void copy()}>
              {t("dev.copy")}
            </button>
          </Row>
          <Row title={t("dev.saveDiagnostics")} hint={t("dev.diagnosticsNote")}>
            <button type="button" className="button" onClick={() => void save()}>
              {t("dev.save")}
            </button>
          </Row>
        </Card>
      </Section>
    </>
  );
}
