import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { http } from "../../../api/http";
import type { MCPServerConfig, SkillReadResponse, SkillSummary } from "../../../api/types";
import { t } from "../../../lib/i18n";
import { IconChevronDown, IconPlus, IconRetry, IconTrash } from "../../../primitives/icons";
import { Switch } from "../../../primitives/ui";
import { useApp } from "../../../stores/app";
import { Card, Empty, Note, Row, Section, State, errorText, reveal, wsApi } from "../common";

interface MCPDraft {
  name: string;
  type: string;
  command: string;
  args: string;
  url: string;
  oauth: boolean;
  timeout: string;
}

const BLANK_MCP: MCPDraft = { name: "", type: "stdio", command: "", args: "", url: "", oauth: false, timeout: "" };

function mcpStateLabel(state: string, enabled: boolean): string {
  if (!enabled) return "disabled";
  if (!state) return "unconfigured";
  return state;
}

export function CustomizationsPage() {
  const toast = useApp((s) => s.toast);
  const settings = useApp((s) => s.settings);
  const loadSettings = useApp((s) => s.loadSettings);
  const workspacePath = useApp((s) => s.workspace?.path ?? "");
  const [servers, setServers] = useState<MCPServerConfig[] | null>(null);
  const [mcpError, setMcpError] = useState("");
  const [skills, setSkills] = useState<SkillSummary[] | null>(null);
  const [skillsError, setSkillsError] = useState("");
  const [openSkill, setOpenSkill] = useState("");
  const [skillContent, setSkillContent] = useState<Record<string, SkillReadResponse>>({});
  const [skillBusy, setSkillBusy] = useState("");
  const [busy, setBusy] = useState("");
  const [lspBusy, setLspBusy] = useState(false);
  const [formOpen, setFormOpen] = useState(false);
  const [formError, setFormError] = useState("");
  const [draft, setDraft] = useState<MCPDraft>(BLANK_MCP);
  const [editing, setEditing] = useState("");
  const [deleteConfirm, setDeleteConfirm] = useState("");
  const formRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!formOpen) return;
    reveal(formRef.current?.closest<HTMLElement>(".settings-section") ?? formRef.current);
  }, [formOpen, editing]);

  const reload = useCallback(async () => {
    setMcpError("");
    setSkillsError("");
    const [mcpResult, skillResult] = await Promise.allSettled([http.get<MCPServerConfig[]>(wsApi("/mcp/servers")), http.get<SkillSummary[]>(wsApi("/skills")), loadSettings()]);
    if (mcpResult.status === "fulfilled") setServers(mcpResult.value ?? []);
    else setMcpError(errorText(mcpResult.reason));
    if (skillResult.status === "fulfilled") setSkills(skillResult.value ?? []);
    else setSkillsError(errorText(skillResult.reason));
  }, [loadSettings]);

  useEffect(() => {
    void reload();
  }, [reload]);

  const mcpStates = useMemo(() => {
    const map = new Map<string, { state: string; error?: string; tools?: number; prompts?: number; resources?: number; enabled?: boolean }>();
    for (const item of settings?.mcp ?? []) map.set(item.name, item);
    return map;
  }, [settings]);

  const toggleMCP = async (name: string, enabled: boolean) => {
    setBusy(`toggle:${name}`);
    try {
      await http.post(wsApi(`/mcp/${encodeURIComponent(name)}`), { enabled });
      await loadSettings();
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      setBusy("");
    }
  };

  const refreshMCP = async (name: string) => {
    setBusy(`refresh:${name}`);
    try {
      await http.post(wsApi(`/mcp/${encodeURIComponent(name)}/refresh`), {});
      toast(t("settings.mcpRefreshed").replace("{name}", name));
      await reload();
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      setBusy("");
    }
  };

  const authorizeMCP = async (name: string) => {
    setBusy(`auth:${name}`);
    let opened = "";
    const poll = window.setInterval(() => {
      void http
        .get<{ auth_url?: string }>(wsApi(`/mcp/${encodeURIComponent(name)}/auth`))
        .then((response) => {
          if (response?.auth_url && response.auth_url !== opened) {
            opened = response.auth_url;
            void window.atlas?.openExternal(response.auth_url);
          }
        })
        .catch(() => {});
    }, 1200);
    try {
      await http.post(wsApi(`/mcp/${encodeURIComponent(name)}/auth`), {});
      toast(t("settings.mcpConnected").replace("{name}", name));
      await reload();
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      window.clearInterval(poll);
      setBusy("");
    }
  };

  const startEdit = (server: MCPServerConfig) => {
    setEditing(server.name);
    setFormOpen(true);
    setFormError("");
    setDraft({
      name: server.name,
      type: server.type || "stdio",
      command: server.command ?? "",
      args: (server.args ?? []).join("\n"),
      url: server.url ?? "",
      oauth: !!server.oauth,
      timeout: server.timeout ? String(server.timeout) : "",
    });
  };

  const startNew = () => {
    setEditing("");
    setFormOpen(true);
    setFormError("");
    setDraft({ ...BLANK_MCP });
  };

  const saveMCP = async () => {
    setFormError("");
    const name = draft.name.trim();
    if (!/^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/.test(name)) {
      setFormError(t("settings.mcpNameError"));
      return;
    }
    const timeout = draft.timeout.trim() === "" ? 0 : Number(draft.timeout);
    if (!Number.isFinite(timeout) || timeout < 0 || timeout > 600) {
      setFormError(t("settings.mcpTimeoutError"));
      return;
    }
    const body = {
      type: draft.type,
      command: draft.command.trim(),
      args: draft.args
        .split("\n")
        .map((line) => line.trim())
        .filter(Boolean),
      url: draft.url.trim(),
      oauth: draft.oauth,
      timeout: Math.round(timeout),
    };
    setBusy(`save:${name}`);
    try {
      await http.put(wsApi(`/mcp/${encodeURIComponent(name)}`), body);
      toast(t("settings.mcpSaved").replace("{name}", name));
      setFormOpen(false);
      setEditing("");
      await reload();
    } catch (err) {
      setFormError(errorText(err));
    } finally {
      setBusy("");
    }
  };

  const deleteMCP = async (name: string) => {
    if (deleteConfirm !== name) {
      setDeleteConfirm(name);
      return;
    }
    setBusy(`delete:${name}`);
    try {
      await http.del(wsApi(`/mcp/${encodeURIComponent(name)}`));
      toast(t("settings.mcpDeleted").replace("{name}", name));
      setDeleteConfirm("");
      await reload();
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      setBusy("");
    }
  };

  const toggleSkill = async (skill: SkillSummary) => {
    if (openSkill === skill.id) {
      setOpenSkill("");
      return;
    }
    setOpenSkill(skill.id);
    if (skillContent[skill.id]) return;
    setSkillBusy(skill.id);
    try {
      const response = await http.post<SkillReadResponse>(wsApi("/skills/read"), { skill_id: skill.id });
      setSkillContent((current) => ({ ...current, [skill.id]: response }));
    } catch (err) {
      toast(errorText(err), "danger");
      setOpenSkill((current) => (current === skill.id ? "" : current));
    } finally {
      setSkillBusy((current) => (current === skill.id ? "" : current));
    }
  };

  const startLSP = async () => {
    setLspBusy(true);
    try {
      await http.post(wsApi("/lsps/start"), { path: workspacePath });
      toast(t("settings.lspStarted"));
      await loadSettings();
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      setLspBusy(false);
    }
  };

  const stopLSP = async () => {
    setLspBusy(true);
    try {
      await http.post(wsApi("/lsps/stop"), {});
      toast(t("settings.lspStopped"));
      await loadSettings();
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      setLspBusy(false);
    }
  };

  const lspList = settings?.lsp ?? [];
  const skillList = skills ?? [];

  return (
    <>
      <Section
        title={t("settings.mcp")}
        hint={t("settings.mcpManageHint")}
        action={
          <button type="button" className="button" onClick={startNew}>
            <IconPlus />
            {t("settings.mcpAdd")}
          </button>
        }
      >
        {formOpen && (
          <div ref={formRef} className="settings-form-anchor">
          <Card className="settings-form-card">
            <div className="settings-form-grid">
              <label className="settings-field">
                <span>{t("settings.mcpName")}</span>
                <input
                  value={draft.name}
                  disabled={editing !== ""}
                  spellCheck={false}
                  autoComplete="off"
                  placeholder="filesystem"
                  onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                />
              </label>
              <label className="settings-field">
                <span>{t("settings.mcpType")}</span>
                <select value={draft.type} onChange={(e) => setDraft({ ...draft, type: e.target.value })}>
                  <option value="stdio">stdio</option>
                  <option value="http">http</option>
                  <option value="sse">sse</option>
                </select>
              </label>
              {draft.type === "stdio" ? (
                <>
                  <label className="settings-field">
                    <span>{t("settings.mcpCommand")}</span>
                    <input value={draft.command} spellCheck={false} autoComplete="off" placeholder="npx" onChange={(e) => setDraft({ ...draft, command: e.target.value })} />
                  </label>
                  <label className="settings-field">
                    <span>{t("settings.mcpArgs")}</span>
                    <textarea value={draft.args} rows={3} spellCheck={false} placeholder={"-y\n@modelcontextprotocol/server-filesystem"} onChange={(e) => setDraft({ ...draft, args: e.target.value })} />
                  </label>
                </>
              ) : (
                <label className="settings-field settings-field-wide">
                  <span>{t("settings.mcpUrl")}</span>
                  <input value={draft.url} spellCheck={false} autoComplete="off" placeholder="https://example.com/mcp" onChange={(e) => setDraft({ ...draft, url: e.target.value })} />
                </label>
              )}
              <label className="settings-field">
                <span>{t("settings.mcpTimeout")}</span>
                <input value={draft.timeout} inputMode="numeric" placeholder="30" onChange={(e) => setDraft({ ...draft, timeout: e.target.value })} />
              </label>
            </div>
            {draft.type === "http" && (
              <div className="settings-form-toggles">
                <Row title={t("settings.mcpOAuth")} hint={t("settings.mcpOAuthHint")}>
                  <Switch label={t("settings.mcpOAuth")} checked={draft.oauth} onChange={(v) => setDraft({ ...draft, oauth: v })} />
                </Row>
              </div>
            )}
            {formError && <Note tone="danger">{formError}</Note>}
            <div className="settings-actions">
              <button
                type="button"
                className="button"
                onClick={() => {
                  setFormOpen(false);
                  setEditing("");
                  setFormError("");
                }}
              >
                {t("common.cancel")}
              </button>
              <button type="button" className="button" data-variant="primary" disabled={!!busy} onClick={() => void saveMCP()}>
                {busy.startsWith("save:") ? t("settings.saving") : t("common.save")}
              </button>
            </div>
          </Card>
          </div>
        )}
        {mcpError && <Note tone="danger">{mcpError}</Note>}
        {servers === null ? (
          <Empty>{t("settings.loading")}</Empty>
        ) : servers.length === 0 ? (
          <Empty>{t("settings.mcpEmpty")}</Empty>
        ) : (
          <Card>
            {servers.map((server) => {
              const state = mcpStates.get(server.name);
              const enabled = state?.enabled ?? !server.disabled;
              const rawState = state?.state ?? (server.disabled ? "disabled" : "");
              const label = mcpStateLabel(rawState, enabled);
              const needsAuth = /needs.?auth/i.test(rawState);
              return (
                <div key={server.name} className="mcp-row">
                  <div className="mcp-main">
                    <div className="mcp-title-line">
                      <span className="mcp-name">{server.name}</span>
                      <span className="chip">{server.type}</span>
                      <State value={label} error={state?.error} />
                      {state?.tools ? <span className="chip">{state.tools} {t("settings.mcpTools")}</span> : null}
                    </div>
                    <div className="setting-hint mcp-command">
                      {server.type === "stdio" ? [server.command, ...(server.args ?? [])].filter(Boolean).join(" ") : server.url}
                    </div>
                    {state?.error && <div className="setting-hint mcp-error">{state.error}</div>}
                  </div>
                  <div className="agent-actions">
                    {needsAuth && (
                      <button type="button" className="button" data-variant="primary" disabled={busy === `auth:${server.name}`} onClick={() => void authorizeMCP(server.name)}>
                        {busy === `auth:${server.name}` ? t("settings.mcpConnecting") : t("settings.mcpConnect")}
                      </button>
                    )}
                    <button type="button" className="button" disabled={busy === `refresh:${server.name}`} onClick={() => void refreshMCP(server.name)}>
                      <IconRetry />
                      {t("settings.mcpRefresh")}
                    </button>
                    <button type="button" className="button" onClick={() => startEdit(server)}>
                      {t("settings.agentEdit")}
                    </button>
                    <button
                      type="button"
                      className="button"
                      data-variant={deleteConfirm === server.name ? "danger" : undefined}
                      disabled={busy === `delete:${server.name}`}
                      onClick={() => void deleteMCP(server.name)}
                    >
                      <IconTrash />
                      {deleteConfirm === server.name ? t("settings.mcpDeleteConfirm") : t("settings.mcpDelete")}
                    </button>
                    <Switch label={`${t("settings.mcpEnabled")}: ${server.name}`} checked={enabled} onChange={(next) => void toggleMCP(server.name, next)} />
                  </div>
                </div>
              );
            })}
          </Card>
        )}
        <Note>{t("settings.mcpNote")}</Note>
      </Section>

      <Section title={t("settings.skills")} hint={t("settings.skillsManageHint")}>
        {skillsError && <Note tone="danger">{skillsError}</Note>}
        {skills === null ? (
          <Empty>{t("settings.loading")}</Empty>
        ) : skillList.length === 0 ? (
          <Empty>{t("settings.none")}</Empty>
        ) : (
          <Card>
            {skillList.map((skill) => {
              const expanded = openSkill === skill.id;
              return (
                <div key={skill.id} className="skill-item">
                  <button type="button" className="skill-row" aria-expanded={expanded} onClick={() => void toggleSkill(skill)}>
                    <IconChevronDown className="skill-chevron" data-open={expanded || undefined} />
                    <span className="skill-text">
                      <span className="skill-name">{skill.label || skill.name}</span>
                      <span className="setting-hint">{skill.description}</span>
                    </span>
                    <span className="chip">{skill.source || "skill"}</span>
                  </button>
                  {expanded && (
                    <div className="skill-detail">
                      {skillBusy === skill.id ? (
                        <span className="setting-hint">{t("settings.loading")}</span>
                      ) : (
                        <pre className="skill-content">{skillContent[skill.id]?.content ?? ""}</pre>
                      )}
                    </div>
                  )}
                </div>
              );
            })}
          </Card>
        )}
      </Section>

      <Section
        title={t("settings.lsp")}
        hint={t("settings.lspManageHint")}
        action={
          <div className="settings-inline-actions">
            <button type="button" className="button" disabled={lspBusy || !workspacePath} onClick={() => void startLSP()}>
              {t("settings.lspStart")}
            </button>
            <button type="button" className="button" disabled={lspBusy || lspList.length === 0} onClick={() => void stopLSP()}>
              {t("settings.lspStop")}
            </button>
          </div>
        }
      >
        {lspList.length === 0 ? (
          <Empty>{t("settings.lspEmpty")}</Empty>
        ) : (
          <Card>
            {lspList.map((server) => (
              <div key={server.name} className="status-row">
                <span>{server.name}</span>
                {server.diagnostics ? <span className="setting-hint">{server.diagnostics} {t("settings.diagnostics")}</span> : null}
                <State value={server.state} />
              </div>
            ))}
          </Card>
        )}
      </Section>
    </>
  );
}
