import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { http } from "../../../api/http";
import type { MCPServerConfig, SkillReadResponse, SkillSummary } from "../../../api/types";
import { t } from "../../../lib/i18n";
import { IconChevronDown, IconPlus, IconRetry } from "../../../primitives/icons";
import { Picker } from "../../../primitives/Picker";
import { Switch } from "../../../primitives/ui";
import { useApp } from "../../../stores/app";
import { Card, ConfirmButton, Empty, Note, Row, Section, State, errorText, reveal, useWorkspaceId, wsApi } from "../common";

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
  const wsId = useWorkspaceId();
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
  const formRef = useRef<HTMLDivElement>(null);
  const authPollRef = useRef<number | null>(null);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (authPollRef.current !== null) {
        window.clearInterval(authPollRef.current);
        authPollRef.current = null;
      }
    };
  }, []);

  useEffect(() => {
    if (!formOpen) return;
    reveal(formRef.current?.closest<HTMLElement>(".settings-section") ?? formRef.current);
  }, [formOpen, editing]);

  const reload = useCallback(async (isCancelled?: () => boolean) => {
    if (!wsId) return;
    setMcpError("");
    setSkillsError("");
    const [mcpResult, skillResult] = await Promise.allSettled([
      http.get<MCPServerConfig[]>(wsApi("/mcp/servers", wsId)),
      http.get<SkillSummary[]>(wsApi("/skills", wsId)),
      loadSettings(),
    ]);
    if (isCancelled?.() || !mountedRef.current) return;
    if (mcpResult.status === "fulfilled") setServers(mcpResult.value ?? []);
    else setMcpError(errorText(mcpResult.reason));
    if (skillResult.status === "fulfilled") {
      setSkills(skillResult.value ?? []);
      setSkillContent({});
    } else setSkillsError(errorText(skillResult.reason));
  }, [loadSettings, wsId]);

  useEffect(() => {
    let cancelled = false;
    void reload(() => cancelled);
    return () => {
      cancelled = true;
    };
  }, [reload]);

  const mcpStates = useMemo(() => {
    const map = new Map<string, { state: string; error?: string; tools?: number; prompts?: number; resources?: number; enabled?: boolean }>();
    for (const item of settings?.mcp ?? []) map.set(item.name, item);
    return map;
  }, [settings]);

  const toggleMCP = async (name: string, enabled: boolean) => {
    if (!wsId) return;
    setBusy(`toggle:${name}`);
    try {
      await http.post(wsApi(`/mcp/${encodeURIComponent(name)}`, wsId), { enabled });
      await loadSettings();
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      if (mountedRef.current) setBusy("");
    }
  };

  const refreshMCP = async (name: string) => {
    if (!wsId) return;
    setBusy(`refresh:${name}`);
    try {
      await http.post(wsApi(`/mcp/${encodeURIComponent(name)}/refresh`, wsId), {});
      toast(t("settings.mcpRefreshed").replace("{name}", name));
      await reload();
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      if (mountedRef.current) setBusy("");
    }
  };

  const authorizeMCP = async (name: string) => {
    if (!wsId) return;
    if (authPollRef.current !== null) {
      window.clearInterval(authPollRef.current);
      authPollRef.current = null;
    }
    setBusy(`auth:${name}`);
    let opened = "";
    authPollRef.current = window.setInterval(() => {
      void http
        .get<{ auth_url?: string }>(wsApi(`/mcp/${encodeURIComponent(name)}/auth`, wsId))
        .then((response) => {
          if (mountedRef.current && response?.auth_url && response.auth_url !== opened) {
            opened = response.auth_url;
            void window.atlas?.openExternal(response.auth_url);
          }
        })
        .catch(() => {});
    }, 1200);
    try {
      await http.post(wsApi(`/mcp/${encodeURIComponent(name)}/auth`, wsId), {});
      if (!mountedRef.current) return;
      toast(t("settings.mcpConnected").replace("{name}", name));
      await reload();
    } catch (err) {
      if (mountedRef.current) toast(errorText(err), "danger");
    } finally {
      if (authPollRef.current !== null) {
        window.clearInterval(authPollRef.current);
        authPollRef.current = null;
      }
      if (mountedRef.current) setBusy("");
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
      oauth: (server.type || "stdio") === "http" && !!server.oauth,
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
    if (!wsId) return;
    setFormError("");
    const name = draft.name.trim();
    if (!/^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/.test(name)) {
      setFormError(t("settings.mcpNameError"));
      return;
    }
    if (draft.type === "stdio" && !draft.command.trim()) {
      setFormError(t("settings.mcpCommand"));
      return;
    }
    if (draft.type !== "stdio" && !/^https?:\/\/\S+$/i.test(draft.url.trim())) {
      setFormError(t("settings.mcpUrl"));
      return;
    }
    const timeoutRaw = draft.timeout.trim();
    const timeout = timeoutRaw === "" ? 0 : Number(timeoutRaw);
    if (!Number.isInteger(timeout) || timeout < 0 || timeout > 600) {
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
      oauth: draft.type === "http" && draft.oauth,
      timeout,
    };
    setBusy(`save:${name}`);
    try {
      await http.put(wsApi(`/mcp/${encodeURIComponent(name)}`, wsId), body);
      toast(t("settings.mcpSaved").replace("{name}", name));
      setFormOpen(false);
      setEditing("");
      await reload();
    } catch (err) {
      setFormError(errorText(err));
    } finally {
      if (mountedRef.current) setBusy("");
    }
  };

  const deleteMCP = async (name: string) => {
    if (!wsId) return;
    setBusy(`delete:${name}`);
    try {
      await http.del(wsApi(`/mcp/${encodeURIComponent(name)}`, wsId));
      toast(t("settings.mcpDeleted").replace("{name}", name));
      if (editing === name) {
        setFormOpen(false);
        setEditing("");
        setFormError("");
      }
      await reload();
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      if (mountedRef.current) setBusy("");
    }
  };

  const loadSkillContent = async (skill: SkillSummary) => {
    if (!wsId) return;
    setSkillBusy(skill.id);
    try {
      const response = await http.post<SkillReadResponse>(wsApi("/skills/read", wsId), { skill_id: skill.id });
      if (mountedRef.current) setSkillContent((current) => ({ ...current, [skill.id]: response }));
    } catch (err) {
      if (mountedRef.current) {
        toast(errorText(err), "danger");
        setOpenSkill((current) => (current === skill.id ? "" : current));
      }
    } finally {
      if (mountedRef.current) setSkillBusy((current) => (current === skill.id ? "" : current));
    }
  };

  const toggleSkill = async (skill: SkillSummary) => {
    if (openSkill === skill.id) {
      setOpenSkill("");
      return;
    }
    setOpenSkill(skill.id);
    if (skillContent[skill.id]) return;
    await loadSkillContent(skill);
  };

  const startLSP = async () => {
    if (!wsId) return;
    setLspBusy(true);
    try {
      await http.post(wsApi("/lsps/start", wsId), { path: workspacePath });
      toast(t("settings.lspStarted"));
      await loadSettings();
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      if (mountedRef.current) setLspBusy(false);
    }
  };

  const stopLSP = async () => {
    if (!wsId) return;
    setLspBusy(true);
    try {
      await http.post(wsApi("/lsps/stop", wsId), {});
      toast(t("settings.lspStopped"));
      await loadSettings();
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      if (mountedRef.current) setLspBusy(false);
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
          <button type="button" className="button" data-variant="primary" onClick={startNew}>
            <IconPlus />
            {t("settings.mcpAdd")}
          </button>
        }
      >
        {formOpen && (
          <div ref={formRef} className="settings-form-anchor">
          <Card className="settings-form-card">
            <form
              onSubmit={(e) => {
                e.preventDefault();
                void saveMCP();
              }}
              onKeyDown={(e) => {
                if (e.key === "Escape") {
                  e.preventDefault();
                  e.stopPropagation();
                  setFormOpen(false);
                  setEditing("");
                  setFormError("");
                }
              }}
            >
              <div className="settings-form-grid">
                <label className="settings-field">
                  <span>{t("settings.mcpName")}</span>
                  <input
                    value={draft.name}
                    disabled={editing !== ""}
                    spellCheck={false}
                    autoComplete="off"
                    placeholder="filesystem"
                    onChange={(e) => setDraft((d) => ({ ...d, name: e.target.value }))}
                  />
                </label>
                <div className="settings-field">
                  <span>{t("settings.mcpType")}</span>
                  <Picker
                    label={t("settings.mcpType")}
                    value={draft.type}
                    options={[
                      { value: "stdio", label: "stdio" },
                      { value: "http", label: "http" },
                      { value: "sse", label: "sse" },
                    ]}
                    onChange={(nextType) => setDraft((d) => ({ ...d, type: nextType, oauth: nextType === "http" && d.oauth }))}
                  />
                </div>
                {draft.type === "stdio" ? (
                  <>
                    <label className="settings-field">
                      <span>{t("settings.mcpCommand")}</span>
                      <input value={draft.command} spellCheck={false} autoComplete="off" placeholder="npx" onChange={(e) => setDraft((d) => ({ ...d, command: e.target.value }))} />
                    </label>
                    <label className="settings-field">
                      <span>{t("settings.mcpArgs")}</span>
                      <textarea value={draft.args} rows={3} spellCheck={false} placeholder={"-y\n@modelcontextprotocol/server-filesystem"} onChange={(e) => setDraft((d) => ({ ...d, args: e.target.value }))} />
                    </label>
                  </>
                ) : (
                  <label className="settings-field settings-field-wide">
                    <span>{t("settings.mcpUrl")}</span>
                    <input value={draft.url} spellCheck={false} autoComplete="off" placeholder="https://example.com/mcp" onChange={(e) => setDraft((d) => ({ ...d, url: e.target.value }))} />
                  </label>
                )}
                <label className="settings-field">
                  <span>{t("settings.mcpTimeout")}</span>
                  <input value={draft.timeout} inputMode="numeric" placeholder="30" onChange={(e) => setDraft((d) => ({ ...d, timeout: e.target.value }))} />
                </label>
              </div>
              {draft.type === "http" && (
                <div className="settings-form-toggles">
                  <Row title={t("settings.mcpOAuth")} hint={t("settings.mcpOAuthHint")}>
                    <Switch label={t("settings.mcpOAuth")} checked={draft.oauth} onChange={(v) => setDraft((d) => ({ ...d, oauth: v }))} />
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
                <button type="submit" className="button" data-variant="primary" disabled={busy.startsWith("save:")}>
                  {busy.startsWith("save:") ? t("settings.saving") : t("common.save")}
                </button>
              </div>
            </form>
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
                    <button type="button" className="button" data-size="sm" aria-label={`${t("settings.mcpRefresh")}: ${server.name}`} disabled={busy === `refresh:${server.name}`} onClick={() => void refreshMCP(server.name)}>
                      <IconRetry />
                      {t("settings.mcpRefresh")}
                    </button>
                    <button type="button" className="button" data-size="sm" aria-label={`${t("settings.agentEdit")}: ${server.name}`} onClick={() => startEdit(server)}>
                      {t("settings.agentEdit")}
                    </button>
                    <ConfirmButton
                      label={t("settings.mcpDelete")}
                      confirmLabel={t("settings.mcpDeleteConfirm")}
                      size="sm"
                      ariaLabel={`${t("settings.mcpDelete")}: ${server.name}`}
                      disabled={busy === `delete:${server.name}`}
                      onConfirm={() => deleteMCP(server.name)}
                    />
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
                        <>
                          <div className="skill-detail-head">
                            <button type="button" className="button" data-size="xs" onClick={() => void loadSkillContent(skill)}>
                              <IconRetry />
                              {t("usage.refresh")}
                            </button>
                          </div>
                          <pre className="skill-content">{skillContent[skill.id]?.content ?? ""}</pre>
                        </>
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
