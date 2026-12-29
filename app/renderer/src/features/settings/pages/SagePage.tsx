// Sage settings: the deep-expertise thinking layer. Toggle the mode, tune the
// reasoning/evidence behavior and manage the expert personas it selects from.

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { http } from "../../../api/http";
import type { SageOverview, SagePersona, SagePersonaInput, SageSettingsPatch } from "../../../api/types";
import { t } from "../../../lib/i18n";
import { IconPencil, IconPlus } from "../../../primitives/icons";
import { Segmented, Switch } from "../../../primitives/ui";
import { useApp } from "../../../stores/app";
import { Card, ConfirmButton, Empty, Note, Row, Section, State, errorText, reveal, useWorkspaceId, wsApi } from "../common";

interface Draft {
  name: string;
  title: string;
  summary: string;
  triggers: string;
  globs: string;
  evidence: string;
  playbook: string;
  scope: "project" | "user";
}

const BLANK: Draft = {
  name: "",
  title: "",
  summary: "",
  triggers: "",
  globs: "",
  evidence: "",
  playbook: "",
  scope: "project",
};

function splitList(value: string): string[] {
  return value
    .split(",")
    .map((item) => item.trim())
    .filter(Boolean);
}

function splitLines(value: string): string[] {
  return value
    .split("\n")
    .map((item) => item.trim())
    .filter(Boolean);
}

function scopeOf(persona: SagePersona, workspacePath: string): "builtin" | "project" | "user" {
  if (!persona.path) return "builtin";
  const path = persona.path.replaceAll("\\", "/").toLowerCase();
  const root = workspacePath.replaceAll("\\", "/").toLowerCase();
  if (root && path.startsWith(`${root}/`)) return "project";
  return "user";
}

export function SagePage() {
  const wsId = useWorkspaceId();
  const toast = useApp((s) => s.toast);
  const workspacePath = useApp((s) => s.workspace?.path ?? "");
  const [overview, setOverview] = useState<SageOverview | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [editing, setEditing] = useState<string | null>(null);
  const [editingExistingCustom, setEditingExistingCustom] = useState(false);
  const [draft, setDraft] = useState<Draft>(BLANK);
  const [formError, setFormError] = useState("");
  const [saving, setSaving] = useState(false);
  const [deleting, setDeleting] = useState("");
  const formRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (editing !== null) reveal(formRef.current);
  }, [editing]);

  const load = useCallback(async (isCancelled?: () => boolean) => {
    if (!wsId) return;
    setError("");
    try {
      const next = await http.get<SageOverview>(wsApi("/sage", wsId));
      if (!isCancelled?.()) setOverview(next);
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

  const patch = async (partial: SageSettingsPatch) => {
    if (!wsId) return;
    setBusy("patch");
    try {
      const next = await http.post<SageOverview>(wsApi("/sage", wsId), partial);
      setOverview(next);
      toast(t("sage.saved"));
    } catch (err) {
      toast(errorText(err), "danger");
      await load();
    } finally {
      setBusy("");
    }
  };

  const disabled = overview?.settings.disabled_personas ?? [];
  const pinned = overview?.settings.pinned_personas ?? [];

  const setPersonaDisabled = (name: string, off: boolean) => {
    const nextDisabled = off ? [...new Set([...disabled, name])] : disabled.filter((n) => n !== name);
    const nextPinned = off ? pinned.filter((n) => n !== name) : pinned;
    const partial: SageSettingsPatch = { disabled_personas: nextDisabled };
    if (off) partial.pinned_personas = nextPinned;
    void patch(partial);
  };

  const setPersonaPinned = (name: string, on: boolean) => {
    const nextPinned = on ? [...new Set([...pinned, name])] : pinned.filter((n) => n !== name);
    const nextDisabled = on ? disabled.filter((n) => n !== name) : disabled;
    const partial: SageSettingsPatch = { pinned_personas: nextPinned };
    if (on) partial.disabled_personas = nextDisabled;
    void patch(partial);
  };

  const startNew = () => {
    setEditing("");
    setEditingExistingCustom(false);
    setFormError("");
    setDraft({ ...BLANK });
  };

  const startEdit = (persona: SagePersona, override = false) => {
    const scope = scopeOf(persona, workspacePath);
    setEditing(persona.name);
    setEditingExistingCustom(!override && scope !== "builtin");
    setFormError("");
    setDraft({
      name: persona.name,
      title: persona.title,
      summary: persona.summary,
      triggers: (persona.triggers ?? []).join(", "),
      globs: (persona.globs ?? []).join(", "),
      evidence: (persona.evidence ?? []).join("\n"),
      playbook: persona.playbook ?? "",
      scope: override || scope === "user" ? "user" : "project",
    });
  };

  const cancelEdit = () => {
    setEditing(null);
    setEditingExistingCustom(false);
    setFormError("");
  };

  const save = async () => {
    if (!wsId) return;
    setFormError("");
    const name = draft.name.trim().toLowerCase();
    if (!/^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(name)) {
      setFormError(t("sage.nameError"));
      return;
    }
    if (!draft.title.trim() || !draft.summary.trim() || !draft.playbook.trim()) {
      setFormError(t("sage.titleError"));
      return;
    }
    const input: SagePersonaInput = {
      name,
      title: draft.title.trim(),
      summary: draft.summary.trim(),
      triggers: splitList(draft.triggers),
      globs: splitList(draft.globs),
      evidence: splitLines(draft.evidence),
      playbook: draft.playbook.trim(),
      scope: draft.scope,
    };
    setSaving(true);
    try {
      await http.post<SagePersona>(wsApi("/sage/personas", wsId), input);
      toast(t("sage.personaSaved").replace("{name}", name));
      setEditing(null);
      setEditingExistingCustom(false);
      await load();
    } catch (err) {
      setFormError(errorText(err));
    } finally {
      setSaving(false);
    }
  };

  const remove = async (persona: SagePersona) => {
    if (!wsId) return;
    const scope = scopeOf(persona, workspacePath);
    setDeleting(persona.name);
    try {
      await http.del(wsApi(`/sage/personas/${encodeURIComponent(persona.name)}?scope=${scope === "user" ? "user" : "project"}`, wsId));
      toast(t("sage.personaDeleted").replace("{name}", persona.name));
      if (editing === persona.name) {
        setEditing(null);
        setEditingExistingCustom(false);
      }
      await load();
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      setDeleting("");
    }
  };

  const personas = useMemo(() => {
    const list = overview?.personas ?? [];
    return [...list].sort((a, b) => (a.order ?? 1000) - (b.order ?? 1000) || a.name.localeCompare(b.name));
  }, [overview]);

  const s = overview?.settings;

  return (
    <>
      <Section title={t("sage.title")} hint={t("sage.enableHint")}>
        {error ? (
          <Note tone="danger">{error}</Note>
        ) : overview === null ? (
          <Empty>{t("sage.loading")}</Empty>
        ) : (
          <Card>
            <Row title={t("sage.enable")} hint={t("sage.shortcutHint")}>
              <div className="sage-toggle-line">
                <State value={overview.status.enabled ? t("sage.on") : t("sage.off")} tone={overview.status.enabled ? "success" : undefined} />
                <Switch label={t("sage.enable")} checked={!!s?.enabled} disabled={busy === "patch"} onChange={(v) => void patch({ enabled: v })} />
              </div>
            </Row>
          </Card>
        )}
      </Section>

      {overview && (
        <Section title={t("sage.behavior")}>
          <Card>
            <Row title={t("sage.evidenceGates")} hint={t("sage.evidenceGatesHint")}>
              <Switch
                label={t("sage.evidenceGates")}
                checked={s?.evidence_gates ?? true}
                disabled={busy === "patch"}
                onChange={(v) => void patch({ evidence_gates: v })}
              />
            </Row>
            <Row title={t("sage.decisionRecord")} hint={t("sage.decisionRecordHint")}>
              <Switch
                label={t("sage.decisionRecord")}
                checked={s?.decision_record ?? true}
                disabled={busy === "patch"}
                onChange={(v) => void patch({ decision_record: v })}
              />
            </Row>
            <Row title={t("sage.reasoningBoost")} hint={t("sage.reasoningBoostHint")}>
              <Switch
                label={t("sage.reasoningBoost")}
                checked={s?.reasoning_boost ?? true}
                disabled={busy === "patch"}
                onChange={(v) => void patch({ reasoning_boost: v })}
              />
            </Row>
          </Card>
        </Section>
      )}

      <Section
        title={t("sage.personas")}
        hint={t("sage.personasHint")}
        action={
          <button type="button" className="button" data-variant="primary" onClick={startNew}>
            <IconPlus />
            {t("sage.newPersona")}
          </button>
        }
      >
        {error ? (
          <Note tone="danger">{error}</Note>
        ) : overview === null ? (
          <Empty>{t("sage.loading")}</Empty>
        ) : personas.length === 0 ? (
          <Empty>{t("sage.empty")}</Empty>
        ) : (
          <Card>
            {personas.map((persona) => {
              const scope = scopeOf(persona, workspacePath);
              const isDisabled = disabled.includes(persona.name);
              const isPinned = pinned.includes(persona.name);
              const isActive = (overview.status.active ?? []).includes(persona.name);
              const custom = scope !== "builtin";
              return (
                <div key={persona.name} className="agent-row sage-persona-row" data-disabled={isDisabled || undefined}>
                  <div className="agent-main">
                    <div className="agent-title-line">
                      <span className="agent-name">{persona.name}</span>
                      <span className="chip" data-tone={custom ? "info" : undefined}>
                        {t(scope === "builtin" ? "sage.builtin" : scope === "project" ? "sage.project" : "sage.user")}
                      </span>
                      {isActive && !isDisabled && (
                        <span className="chip" data-tone="success">
                          {t("sage.active")}
                        </span>
                      )}
                      {isPinned && !isDisabled && <span className="chip">{t("sage.pinned")}</span>}
                      {isDisabled && <span className="chip">{t("sage.disabled")}</span>}
                    </div>
                    <div className="sage-persona-title">{persona.title}</div>
                    <div className="setting-hint">{persona.summary}</div>
                    {(persona.evidence?.length ?? 0) > 0 && <div className="setting-hint sage-persona-evidence">{persona.evidence?.join(" · ")}</div>}
                    {persona.path && <div className="setting-hint agent-path">{persona.path}</div>}
                  </div>
                  <div className="agent-actions sage-persona-actions">
                    <button
                      type="button"
                      className="button"
                      disabled={busy === "patch"}
                      onClick={() => setPersonaPinned(persona.name, !isPinned)}
                    >
                      {isPinned ? t("sage.unpin") : t("sage.pin")}
                    </button>
                    <button
                      type="button"
                      className="button"
                      disabled={busy === "patch"}
                      onClick={() => setPersonaDisabled(persona.name, !isDisabled)}
                    >
                      {isDisabled ? t("sage.enablePersona") : t("sage.disable")}
                    </button>
                    <button type="button" className="button" data-size="sm" aria-label={`${custom ? t("sage.edit") : t("sage.customize")}: ${persona.name}`} onClick={() => startEdit(persona, !custom)}>
                      <IconPencil />
                      {custom ? t("sage.edit") : t("sage.customize")}
                    </button>
                    {custom && (
                      <ConfirmButton
                        label={t("sage.delete")}
                        confirmLabel={t("sage.deleteConfirm")}
                        size="sm"
                        ariaLabel={`${t("sage.delete")}: ${persona.name}`}
                        disabled={deleting === persona.name}
                        onConfirm={() => remove(persona)}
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
          <Section title={editing === "" ? t("sage.createTitle") : t("sage.editTitle").replace("{name}", editing)}>
            <Card className="settings-form-card">
              <div className="settings-form-grid">
                <label className="settings-field">
                  <span>{t("sage.name")}</span>
                  <input
                    value={draft.name}
                    disabled={editing !== ""}
                    spellCheck={false}
                    autoComplete="off"
                    placeholder="accessibility"
                    onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                  />
                  <span className="setting-hint">{t("sage.nameHint")}</span>
                </label>
                <label className="settings-field">
                  <span>{t("sage.personaTitle")}</span>
                  <input
                    value={draft.title}
                    spellCheck={false}
                    placeholder={t("sage.personaTitlePlaceholder")}
                    onChange={(e) => setDraft({ ...draft, title: e.target.value })}
                  />
                </label>
                <label className="settings-field settings-field-wide">
                  <span>{t("sage.summary")}</span>
                  <input
                    value={draft.summary}
                    spellCheck={false}
                    onChange={(e) => setDraft({ ...draft, summary: e.target.value })}
                  />
                  <span className="setting-hint">{t("sage.summaryHint")}</span>
                </label>
                <label className="settings-field">
                  <span>{t("sage.triggers")}</span>
                  <input
                    value={draft.triggers}
                    spellCheck={false}
                    placeholder="accessibility, wcag, aria, erişilebilirlik"
                    onChange={(e) => setDraft({ ...draft, triggers: e.target.value })}
                  />
                  <span className="setting-hint">{t("sage.triggersHint")}</span>
                </label>
                <label className="settings-field">
                  <span>{t("sage.globs")}</span>
                  <input
                    value={draft.globs}
                    spellCheck={false}
                    placeholder="*.tsx, **/a11y/**"
                    onChange={(e) => setDraft({ ...draft, globs: e.target.value })}
                  />
                  <span className="setting-hint">{t("sage.globsHint")}</span>
                </label>
                <label className="settings-field settings-field-wide">
                  <span>{t("sage.evidence")}</span>
                  <textarea value={draft.evidence} rows={3} spellCheck={false} onChange={(e) => setDraft({ ...draft, evidence: e.target.value })} />
                  <span className="setting-hint">{t("sage.evidenceHint")}</span>
                </label>
                <label className="settings-field settings-field-wide">
                  <span>{t("sage.playbook")}</span>
                  <textarea value={draft.playbook} rows={10} spellCheck={false} onChange={(e) => setDraft({ ...draft, playbook: e.target.value })} />
                  <span className="setting-hint">{t("sage.playbookHint")}</span>
                </label>
                <div className="settings-field settings-field-wide">
                  <span>{t("sage.scope")}</span>
                  <Segmented
                    label={t("sage.scope")}
                    value={draft.scope}
                    options={[
                      { value: "project", label: t("sage.scopeProject") },
                      { value: "user", label: t("sage.scopeUser") },
                    ]}
                    onChange={(value) => {
                      if (!editingExistingCustom) setDraft((d) => ({ ...d, scope: value }));
                    }}
                  />
                  <span className="setting-hint">{t("sage.overrideNote")}</span>
                </div>
              </div>
              {formError && <Note tone="danger">{formError}</Note>}
              <div className="settings-actions">
                <button type="button" className="button" onClick={cancelEdit}>
                  {t("common.cancel")}
                </button>
                <button type="button" className="button" data-variant="primary" disabled={saving} onClick={() => void save()}>
                  {saving ? t("settings.saving") : t("common.save")}
                </button>
              </div>
            </Card>
          </Section>
        </div>
      )}
    </>
  );
}
