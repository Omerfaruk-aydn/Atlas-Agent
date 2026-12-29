import { useCallback, useEffect, useMemo, useState } from "react";
import { http } from "../../../api/http";
import type { ProjectInfo } from "../../../api/types";
import { t, type Key } from "../../../lib/i18n";
import { IconBranch, IconFolder, IconRetry } from "../../../primitives/icons";
import { Picker } from "../../../primitives/Picker";
import { useApp } from "../../../stores/app";
import { ProviderLogo } from "../../models/ProviderLogo";
import { Card, Empty, Note, Row, Section, State, errorText, formatDateTime, useWorkspaceId, wsApi } from "../common";

const MODEL_ROLES: { type: "large" | "small"; label: Key; hint: Key }[] = [
  { type: "large", label: "settings.largeModel", hint: "settings.largeModelHint" },
  { type: "small", label: "settings.smallModel", hint: "settings.smallModelHint" },
];

export function ProjectsPage() {
  const wsId = useWorkspaceId();
  const toast = useApp((s) => s.toast);
  const workspace = useApp((s) => s.workspace);
  const projects = useApp((s) => s.projects);
  const git = useApp((s) => s.git);
  const catalog = useApp((s) => s.catalog);
  const settings = useApp((s) => s.settings);
  const selectModel = useApp((s) => s.selectModel);
  const loadSettings = useApp((s) => s.loadSettings);
  const refreshGit = useApp((s) => s.refreshGit);
  const setSessionMode = useApp((s) => s.setSessionMode);
  const [info, setInfo] = useState<ProjectInfo | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");

  const load = useCallback(async (isCancelled?: () => boolean) => {
    if (!wsId) return;
    setError("");
    try {
      const next = await http.get<ProjectInfo>(wsApi("/project", wsId));
      if (!isCancelled?.()) setInfo(next);
    } catch (err) {
      if (!isCancelled?.()) setError(errorText(err));
    }
  }, [wsId]);

  useEffect(() => {
    let cancelled = false;
    void load(() => cancelled);
    void loadSettings().catch(() => {});
    void refreshGit();
    return () => {
      cancelled = true;
    };
  }, [load, loadSettings, refreshGit]);

  const currentPath = workspace?.path ?? "";
  const recent = useMemo(() => (projects ?? []).filter((p) => p.path !== currentPath), [projects, currentPath]);

  const openFolder = async () => {
    try {
      const folder = await window.atlas?.pickFolder();
      if (folder && folder !== currentPath) await window.atlas?.openProject(folder);
    } catch (err) {
      toast(errorText(err), "danger");
    }
  };

  const openProject = async (path: string) => {
    if (path === currentPath) return;
    try {
      await window.atlas?.openProject(path);
    } catch (err) {
      toast(errorText(err), "danger");
    }
  };

  const initialize = async () => {
    if (!wsId) return;
    setBusy("init");
    try {
      const prompt = await http.get<{ prompt: string }>(wsApi("/project/init-prompt", wsId));
      if (!prompt.prompt) {
        toast(t("projects.configMissing"), "danger");
        return;
      }
      const app = useApp.getState();
      await app.selectSession(null);
      app.openDialog(null);
      app.insertInComposer(prompt.prompt);
      toast(t("projects.initInserted"));
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      setBusy("");
    }
  };

  const changeModel = async (type: "large" | "small", value: string) => {
    setBusy(`model:${type}`);
    try {
      const ok = !value
        ? await selectModel("", "", { type, scope: "workspace" })
        : (() => {
            const [provider, model] = value.split("\0");
            return selectModel(provider ?? "", model ?? "", { type, scope: "workspace" });
          })();
      if (ok) {
        toast(t("projects.saved"));
        await load();
      }
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      setBusy("");
    }
  };

  const changeMode = async (mode: string) => {
    setBusy("mode");
    try {
      await setSessionMode(mode, "workspace");
      toast(t("projects.saved"));
      await load();
    } catch {
      // The store already showed the error.
    } finally {
      setBusy("");
    }
  };

  const modelOptions = useMemo(() => {
    return (catalog?.providers ?? []).flatMap((provider) =>
      provider.models.map((model) => ({
        value: `${provider.id}\0${model.id}`,
        label: model.name,
        group: provider.name,
        icon: <ProviderLogo id={provider.id} size={16} />,
      })),
    );
  }, [catalog]);

  const sessionMode = info?.workspace_session_mode || "auto";
  const modes = settings?.modes ?? [];

  return (
    <>
      <Section
        title={t("projects.current")}
        hint={t("projects.currentHint")}
        action={
          <div className="settings-inline-actions">
            <button
              type="button"
              className="button"
              disabled={!currentPath}
              onClick={() => {
                if (currentPath) void window.atlas?.reveal(currentPath);
              }}
            >
              <IconFolder />
              {t("projects.reveal")}
            </button>
          </div>
        }
      >
        {error ? (
          <Note tone="danger">{error}</Note>
        ) : (
          <Card>
            <Row title={t("projects.path")}>
              <span className="project-path" title={currentPath}>
                {currentPath}
              </span>
            </Row>
            <Row title={t("projects.git")} hint={t("projects.gitHint")}>
              <div className="project-git">
                {git ? (
                  <>
                    <span className="chip">
                      <IconBranch />
                      {git.branch}
                    </span>
                    {git.dirty > 0 ? (
                      <span className="chip" data-tone="warning">
                        {t("projects.gitDirty").replace("{count}", String(git.dirty))}
                      </span>
                    ) : (
                      <State value="clean" tone="success" />
                    )}
                    {git.ahead > 0 && <span className="chip">↑{git.ahead}</span>}
                    {git.behind > 0 && <span className="chip">↓{git.behind}</span>}
                  </>
                ) : (
                  <span className="setting-hint">{t("projects.noGit")}</span>
                )}
                <button type="button" className="icon-button" aria-label={t("projects.gitRefresh")} title={t("projects.gitRefresh")} onClick={() => void refreshGit()}>
                  <IconRetry />
                </button>
              </div>
            </Row>
            {info && (
              <>
                <Row title={t("projects.dataDir")}>
                  <button
                    type="button"
                    className="link-button project-path"
                    title={info.data_directory || undefined}
                    disabled={!info.data_directory}
                    onClick={() => {
                      if (info.data_directory) void window.atlas?.reveal(info.data_directory);
                    }}
                  >
                    {info.data_directory || "—"}
                  </button>
                </Row>
                <Row title={t("projects.configFile")}>
                  <State value={info.config_exists ? t("projects.configFound") : t("projects.configMissing")} tone={info.config_exists ? "success" : "warning"} />
                </Row>
              </>
            )}
          </Card>
        )}
      </Section>

      <Section
        title={t("projects.recent")}
        hint={t("projects.recentHint")}
        action={
          <button type="button" className="button" onClick={() => void openFolder()}>
            <IconFolder />
            {t("projects.openFolder")}
          </button>
        }
      >
        {recent.length === 0 ? (
          <Empty>{t("projects.noRecent")}</Empty>
        ) : (
          <Card>
            {recent.slice(0, 12).map((project) => (
              <div key={project.path} className="status-row project-row">
                <IconFolder />
                <span className="project-row-text">
                  <span>{project.name}</span>
                  <span className="setting-hint project-path">{project.path}</span>
                </span>
                {project.last_used ? <span className="setting-hint project-last-used">{formatDateTime(project.last_used)}</span> : null}
                <button type="button" className="button" onClick={() => void openProject(project.path)}>
                  {t("projects.open")}
                </button>
              </div>
            ))}
          </Card>
        )}
      </Section>

      {info && (
        <Section title={t("projects.agent")} hint={t("projects.agentHint")}>
          <Card>
            {MODEL_ROLES.map((role) => {
              const selected = catalog?.selected?.[role.type];
              const override = info.workspace_models?.[role.type];
              const value = override ? `${override.provider}\0${override.model}` : selected ? `${selected.provider}\0${selected.model}` : "";
              const options = [{ value: "", label: t("projects.modelDefault") }, ...modelOptions];
              return (
                <div key={role.type} className="setting">
                  <div className="setting-text">
                    <div>{t(role.label)}</div>
                    <div className="setting-hint">
                      {override ? `${t("projects.modelWorkspace")}: ${override.provider} / ${override.model}` : t("projects.modelInherited")}
                    </div>
                  </div>
                  <div className="setting-control">
                    <Picker
                      label={t(role.label)}
                      value={value}
                      options={options}
                      disabled={busy === `model:${role.type}`}
                      placeholder={t("projects.modelDefault")}
                      searchLabel={t("models.search")}
                      emptyLabel={t("sidebar.noResults")}
                      onChange={(next) => void changeModel(role.type, next)}
                    />
                  </div>
                </div>
              );
            })}
            <Row title={t("projects.mode")} hint={t("projects.modeHint")}>
              <Picker
                label={t("projects.mode")}
                value={sessionMode}
                disabled={busy === "mode"}
                options={[
                  { value: "auto", label: t("projects.modeInherit") },
                  ...modes.map((m) => ({ value: m.name, label: m.name })),
                  ...(sessionMode !== "auto" && !modes.some((m) => m.name === sessionMode) ? [{ value: sessionMode, label: sessionMode }] : []),
                ]}
                onChange={(next) => void changeMode(next)}
              />
            </Row>
          </Card>
          <Note>{t("projects.modeNote")}</Note>
        </Section>
      )}

      {info && (
        <Section title={t("projects.instructions")} hint={t("projects.instructionsHint")}>
          <Card>
            <Row title={info.instructions_file} hint={info.instructions_path}>
              <State value={info.instructions_exists ? t("projects.instructionsExists") : t("projects.instructionsMissing")} tone={info.instructions_exists ? "success" : "warning"} />
            </Row>
            <Row title={t("projects.contextFiles")} hint={t("projects.contextFilesHint")}>
              <div className="settings-chips">
                {info.context_files.length === 0 ? (
                  <span className="setting-hint">{t("projects.noContext")}</span>
                ) : (
                  info.context_files.map((file) => (
                    <span key={file} className="chip">
                      {file}
                    </span>
                  ))
                )}
              </div>
            </Row>
            {info.needs_init && (
              <Row title={t("projects.needsInit")} hint={t("projects.needsInitHint")}>
                <button type="button" className="button" data-variant="primary" disabled={busy === "init"} onClick={() => void initialize()}>
                  {busy === "init" ? t("settings.loading") : t("projects.initialize")}
                </button>
              </Row>
            )}
          </Card>
          <Note>{t("projects.instructionsNote")}</Note>
        </Section>
      )}
    </>
  );
}
