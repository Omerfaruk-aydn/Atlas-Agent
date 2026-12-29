import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { http } from "../../../api/http";
import type { AgentDefinition, SaveSubagentRequest } from "../../../api/types";
import { t } from "../../../lib/i18n";
import { IconPencil, IconPlus } from "../../../primitives/icons";
import { Switch } from "../../../primitives/ui";
import { useApp } from "../../../stores/app";
import { Card, ConfirmButton, Empty, Note, Row, Section, errorText, reveal, useWorkspaceId, wsApi } from "../common";

interface Draft {
  name: string;
  description: string;
  model: string;
  instructions: string;
  tools: string;
  readOnly: boolean;
  allowCommands: boolean;
  userScope: boolean;
}

const BLANK: Draft = {
  name: "",
  description: "",
  model: "",
  instructions: "",
  tools: "",
  readOnly: false,
  allowCommands: false,
  userScope: false,
};

function scopeOf(agent: AgentDefinition, workspacePath: string): "builtin" | "project" | "user" {
  if (!agent.path) return "builtin";
  const path = agent.path.replaceAll("\\", "/").toLowerCase();
  const root = workspacePath.replaceAll("\\", "/").toLowerCase();
  if (root && path.startsWith(`${root}/`)) return "project";
  return "user";
}

function splitList(value: string): string[] {
  return value
    .split(",")
    .map((item) => item.trim())
    .filter(Boolean);
}

export function AgentsPage() {
  const wsId = useWorkspaceId();
  const toast = useApp((s) => s.toast);
  const loadSettings = useApp((s) => s.loadSettings);
  const workspacePath = useApp((s) => s.workspace?.path ?? "");
  const [agents, setAgents] = useState<AgentDefinition[] | null>(null);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<string | null>(null);
  const [draft, setDraft] = useState<Draft>(BLANK);
  const [saving, setSaving] = useState(false);
  const [formError, setFormError] = useState("");
  const [deleting, setDeleting] = useState("");
  const formRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (editing !== null) reveal(formRef.current);
  }, [editing]);

  const load = useCallback(async (isCancelled?: () => boolean) => {
    if (!wsId) return;
    setError("");
    try {
      const list = await http.get<AgentDefinition[]>(wsApi("/agents", wsId));
      if (!isCancelled?.()) setAgents(list ?? []);
    } catch (err) {
      if (!isCancelled?.()) setError(errorText(err));
    }
  }, [wsId]);

  useEffect(() => {
    let cancelled = false;
    void load(() => cancelled);
    return () => {
      cancelled = true;
    };
  }, [load]);

  const startEdit = (agent: AgentDefinition) => {
    setEditing(agent.name);
    setFormError("");
    setDraft({
      name: agent.name,
      description: agent.description ?? "",
      model: agent.model ?? "",
      instructions: agent.instructions ?? "",
      tools: (agent.tools ?? []).join(", "),
      readOnly: !!agent.read_only,
      allowCommands: !!agent.allow_commands,
      userScope: scopeOf(agent, workspacePath) === "user",
    });
  };

  const startNew = () => {
    setEditing("");
    setFormError("");
    setDraft({ ...BLANK });
  };

  const cancelEdit = () => {
    setEditing(null);
    setFormError("");
  };

  const save = async () => {
    if (!wsId) return;
    setFormError("");
    const name = draft.name.trim().toLowerCase();
    if (!/^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(name)) {
      setFormError(t("settings.agentNameError"));
      return;
    }
    if (!draft.description.trim()) {
      setFormError(t("settings.agentDescriptionError"));
      return;
    }
    const subagent: AgentDefinition = {
      name,
      description: draft.description.trim(),
      model: draft.model.trim() || undefined,
      instructions: draft.instructions,
      tools: splitList(draft.tools),
      read_only: draft.readOnly,
      allow_commands: draft.allowCommands,
    };
    const body: SaveSubagentRequest = { subagent, user_scope: draft.userScope };
    setSaving(true);
    try {
      await http.post<AgentDefinition>(wsApi("/agents", wsId), body);
      toast(t("settings.agentSaved").replace("{name}", name));
      setEditing(null);
      await load();
      void loadSettings().catch(() => {});
    } catch (err) {
      setFormError(errorText(err));
    } finally {
      setSaving(false);
    }
  };

  const remove = async (agent: AgentDefinition) => {
    if (!wsId) return;
    setDeleting(agent.name);
    try {
      await http.del(wsApi(`/agents/${encodeURIComponent(agent.name)}`, wsId));
      toast(t("settings.agentDeleted").replace("{name}", agent.name));
      if (editing === agent.name) setEditing(null);
      await load();
      void loadSettings().catch(() => {});
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      setDeleting("");
    }
  };

  const sorted = useMemo(() => [...(agents ?? [])].sort((a, b) => a.name.localeCompare(b.name)), [agents]);
  const isBuiltin = (agent: AgentDefinition) => !agent.path;

  return (
    <>
      <Section
        title={t("settings.agentList")}
        hint={t("settings.agentListHint")}
        action={
          <button type="button" className="button" data-variant="primary" onClick={startNew}>
            <IconPlus />
            {t("settings.agentNew")}
          </button>
        }
      >
        {error ? (
          <Note tone="danger">{error}</Note>
        ) : agents === null ? (
          <Empty>{t("settings.loading")}</Empty>
        ) : sorted.length === 0 ? (
          <Empty>{t("settings.agentEmpty")}</Empty>
        ) : (
          <Card>
            {sorted.map((agent) => {
              const scope = scopeOf(agent, workspacePath);
              return (
                <div key={agent.name} className="agent-row">
                  <div className="agent-main">
                    <div className="agent-title-line">
                      <span className="agent-name">{agent.name}</span>
                      <span className="chip" data-tone={scope === "builtin" ? undefined : "info"}>
                        {t(scope === "builtin" ? "settings.agentBuiltin" : scope === "project" ? "settings.agentProject" : "settings.agentUser")}
                      </span>
                      {agent.read_only && <span className="chip">{t("settings.agentReadOnly")}</span>}
                      {agent.allow_commands && <span className="chip">{t("settings.agentAllowCommands")}</span>}
                    </div>
                    <div className="setting-hint">{agent.description}</div>
                    {agent.model && <div className="setting-hint">{t("settings.agentModel")}: {agent.model}</div>}
                    {agent.path && <div className="setting-hint agent-path">{agent.path}</div>}
                  </div>
                  <div className="agent-actions">
                    <button type="button" className="button" data-size="sm" aria-label={`${isBuiltin(agent) ? t("settings.agentCustomize") : t("settings.agentEdit")}: ${agent.name}`} onClick={() => startEdit(agent)}>
                      <IconPencil />
                      {isBuiltin(agent) ? t("settings.agentCustomize") : t("settings.agentEdit")}
                    </button>
                    {!isBuiltin(agent) && (
                      <ConfirmButton
                        label={t("settings.agentDelete")}
                        confirmLabel={t("settings.agentDeleteConfirm")}
                        size="sm"
                        ariaLabel={`${t("settings.agentDelete")}: ${agent.name}`}
                        disabled={deleting === agent.name}
                        onConfirm={() => remove(agent)}
                      />
                    )}
                  </div>
                </div>
              );
            })}
          </Card>
        )}
      </Section>

      {editing !== null && (
        <div ref={formRef}>
        <Section title={editing === "" ? t("settings.agentCreateTitle") : t("settings.agentEditTitle").replace("{name}", editing)}>
          <Card className="settings-form-card">
            <form
              onSubmit={(e) => {
                e.preventDefault();
                void save();
              }}
              onKeyDown={(e) => {
                if (e.key === "Escape") {
                  e.preventDefault();
                  e.stopPropagation();
                  cancelEdit();
                }
              }}
            >
              <div className="settings-form-grid">
                <label className="settings-field">
                  <span>{t("settings.agentName")}</span>
                  <input
                    value={draft.name}
                    disabled={editing !== ""}
                    spellCheck={false}
                    autoComplete="off"
                    placeholder="code-reviewer"
                    onChange={(e) => setDraft((d) => ({ ...d, name: e.target.value.toLowerCase() }))}
                  />
                  <span className="setting-hint">{t("settings.agentNameHint")}</span>
                </label>
                <label className="settings-field">
                  <span>{t("settings.agentDescription")}</span>
                  <input
                    value={draft.description}
                    spellCheck={false}
                    placeholder={t("settings.agentDescriptionPlaceholder")}
                    onChange={(e) => setDraft((d) => ({ ...d, description: e.target.value }))}
                  />
                </label>
                <label className="settings-field">
                  <span>{t("settings.agentModel")}</span>
                  <input
                    value={draft.model}
                    spellCheck={false}
                    placeholder={t("settings.agentModelPlaceholder")}
                    onChange={(e) => setDraft((d) => ({ ...d, model: e.target.value }))}
                  />
                  <span className="setting-hint">{t("settings.agentModelHint")}</span>
                </label>
                <label className="settings-field">
                  <span>{t("settings.agentTools")}</span>
                  <input
                    value={draft.tools}
                    spellCheck={false}
                    placeholder={t("settings.agentToolsPlaceholder")}
                    onChange={(e) => setDraft((d) => ({ ...d, tools: e.target.value }))}
                  />
                  <span className="setting-hint">{t("settings.agentToolsHint")}</span>
                </label>
                <label className="settings-field settings-field-wide">
                  <span>{t("settings.agentInstructions")}</span>
                  <textarea
                    value={draft.instructions}
                    rows={7}
                    spellCheck={false}
                    placeholder={t("settings.agentInstructionsPlaceholder")}
                    onChange={(e) => setDraft((d) => ({ ...d, instructions: e.target.value }))}
                  />
                </label>
              </div>
              <div className="settings-form-toggles">
                <Row title={t("settings.agentReadOnly")} hint={t("settings.agentReadOnlyHint")}>
                  <Switch label={t("settings.agentReadOnly")} checked={draft.readOnly} onChange={(v) => setDraft((d) => ({ ...d, readOnly: v }))} />
                </Row>
                <Row title={t("settings.agentAllowCommands")} hint={t("settings.agentAllowCommandsHint")}>
                  <Switch label={t("settings.agentAllowCommands")} checked={draft.allowCommands} onChange={(v) => setDraft((d) => ({ ...d, allowCommands: v }))} />
                </Row>
                {editing === "" && (
                  <Row title={t("settings.agentUserScope")} hint={t("settings.agentUserScopeHint")}>
                    <Switch label={t("settings.agentUserScope")} checked={draft.userScope} onChange={(v) => setDraft((d) => ({ ...d, userScope: v }))} />
                  </Row>
                )}
              </div>
              {formError && <Note tone="danger">{formError}</Note>}
              <div className="settings-actions">
                <button type="button" className="button" onClick={cancelEdit}>
                  {t("common.cancel")}
                </button>
                <button type="submit" className="button" data-variant="primary" disabled={saving}>
                  {saving ? t("settings.saving") : t("common.save")}
                </button>
              </div>
            </form>
          </Card>
        </Section>
        </div>
      )}

      <Section title={t("settings.agentAccess")} hint={t("settings.agentAccessHint")}>
        <Card>
          <div className="settings-bullet-row">
            <strong>{t("settings.agentAccessPlan")}</strong>
            <span className="setting-hint">{t("settings.agentAccessPlanHint")}</span>
          </div>
          <div className="settings-bullet-row">
            <strong>{t("settings.agentAccessSpec")}</strong>
            <span className="setting-hint">{t("settings.agentAccessSpecHint")}</span>
          </div>
          <div className="settings-bullet-row">
            <strong>{t("settings.agentAccessReadOnly")}</strong>
            <span className="setting-hint">{t("settings.agentAccessReadOnlyHint")}</span>
          </div>
          <div className="settings-bullet-row">
            <strong>{t("settings.agentAccessCommands")}</strong>
            <span className="setting-hint">{t("settings.agentAccessCommandsHint")}</span>
          </div>
        </Card>
        {workspacePath && <Note>{t("settings.agentStorageNote")}</Note>}
      </Section>
    </>
  );
}
