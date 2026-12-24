// Sage settings page: the deep-expertise thinking layer. Toggle the mode,
// tune its reasoning/evidence behavior and manage the expert personas.

import { Button } from "@atlas/ui/button"
import { createMemo, createResource, createSignal, For, Show } from "solid-js"
import { api } from "../../../api/client"
import type { SageOverview, SagePersona, SagePersonaInput, SageSettingsPatch } from "../../../api/types"
import { t as at } from "../../../i18n"
import { showToast } from "../../toast"
import "./sage.css"

interface Draft {
  name: string
  title: string
  summary: string
  triggers: string
  globs: string
  evidence: string
  playbook: string
  scope: "project" | "user"
}

const blank: Draft = { name: "", title: "", summary: "", triggers: "", globs: "", evidence: "", playbook: "", scope: "project" }

const splitList = (value: string) => value.split(",").map((item) => item.trim()).filter(Boolean)
const splitLines = (value: string) => value.split("\n").map((item) => item.trim()).filter(Boolean)

function scopeOf(persona: SagePersona): "builtin" | "project" | "user" {
  if (!persona.path) return "builtin"
  const normalized = persona.path.replaceAll("\\", "/")
  return normalized.includes("/.atlas/sage/") ? "project" : "user"
}

export function SagePage(props: { workspaceID: string }) {
  const [overview, { refetch }] = createResource(() => props.workspaceID, (id) => api.sage(id))
  const [busy, setBusy] = createSignal("")
  const [editing, setEditing] = createSignal<string | null>(null)
  const [draft, setDraft] = createSignal<Draft>({ ...blank })
  const [formError, setFormError] = createSignal("")
  const [saving, setSaving] = createSignal(false)
  const [deleteConfirm, setDeleteConfirm] = createSignal("")
  const [deleting, setDeleting] = createSignal("")

  const fail = (error: unknown) =>
    showToast({ title: at("settingsNav.sage"), description: error instanceof Error ? error.message : String(error) })
  const saved = () => showToast({ title: at("settingsNav.sage"), description: at("sage.saved") })

  const apply = async (patch: SageSettingsPatch): Promise<SageOverview | undefined> => {
    setBusy("patch")
    try {
      const next = await api.updateSage(props.workspaceID, patch)
      saved()
      void refetch()
      return next
    } catch (error) {
      fail(error)
      return undefined
    } finally {
      setBusy("")
    }
  }

  const settings = () => overview.latest?.settings
  const disabled = () => settings()?.disabled_personas ?? []
  const pinned = () => settings()?.pinned_personas ?? []
  const personas = createMemo(() => {
    const list = [...(overview.latest?.personas ?? [])]
    return list.sort((a, b) => (a.order ?? 1000) - (b.order ?? 1000) || a.name.localeCompare(b.name))
  })

  const toggleDisabled = (name: string, enable: boolean) => {
    const nextDisabled = enable ? disabled().filter((n) => n !== name) : [...new Set([...disabled(), name])]
    const patch: SageSettingsPatch = { disabled_personas: nextDisabled }
    if (!enable) patch.pinned_personas = pinned().filter((n) => n !== name)
    void apply(patch)
  }

  const togglePinned = (name: string, pin: boolean) => {
    const nextPinned = pin ? [...new Set([...pinned(), name])] : pinned().filter((n) => n !== name)
    const patch: SageSettingsPatch = { pinned_personas: nextPinned }
    if (pin) patch.disabled_personas = disabled().filter((n) => n !== name)
    void apply(patch)
  }

  const startNew = () => {
    setEditing("")
    setFormError("")
    setDeleteConfirm("")
    setDraft({ ...blank })
  }

  const startEdit = (persona: SagePersona, override = false) => {
    setEditing(persona.name)
    setFormError("")
    setDeleteConfirm("")
    setDraft({
      name: persona.name,
      title: persona.title,
      summary: persona.summary,
      triggers: (persona.triggers ?? []).join(", "),
      globs: (persona.globs ?? []).join(", "),
      evidence: (persona.evidence ?? []).join("\n"),
      playbook: persona.playbook ?? "",
      scope: override || scopeOf(persona) === "user" ? "user" : "project",
    })
  }

  const save = async () => {
    setFormError("")
    const current = draft()
    const name = current.name.trim().toLowerCase()
    if (!/^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(name)) return setFormError(at("sage.nameError"))
    if (!current.title.trim() || !current.summary.trim() || !current.playbook.trim()) return setFormError(at("sage.titleError"))
    const input: SagePersonaInput = {
      name,
      title: current.title.trim(),
      summary: current.summary.trim(),
      triggers: splitList(current.triggers),
      globs: splitList(current.globs),
      evidence: splitLines(current.evidence),
      playbook: current.playbook.trim(),
      scope: current.scope,
    }
    setSaving(true)
    try {
      await api.saveSagePersona(props.workspaceID, input)
      showToast({ title: at("settingsNav.sage"), description: at("sage.personaSaved", { name }) })
      setEditing(null)
      void refetch()
    } catch (error) {
      setFormError(error instanceof Error ? error.message : String(error))
    } finally {
      setSaving(false)
    }
  }

  const remove = async (persona: SagePersona) => {
    if (deleteConfirm() !== persona.name) return setDeleteConfirm(persona.name)
    setDeleting(persona.name)
    try {
      await api.deleteSagePersona(props.workspaceID, persona.name, scopeOf(persona) === "user" ? "user" : "project")
      showToast({ title: at("settingsNav.sage"), description: at("sage.personaDeleted", { name: persona.name }) })
      setDeleteConfirm("")
      if (editing() === persona.name) setEditing(null)
      void refetch()
    } catch (error) {
      fail(error)
    } finally {
      setDeleting("")
    }
  }

  return (
    <>
      <div class="settings-tab-header">
        <div class="settings-tab-header-row">
          <div class="flex flex-col gap-1">
            <h2 class="settings-tab-title">{at("settingsNav.sage")}</h2>
            <span class="text-11-regular text-v2-text-text-muted">{at("settings.sageDescription")}</span>
          </div>
        </div>
      </div>
      <div class="settings-tab-body sage-page">
        <Show when={overview.latest} fallback={<p class="sage-muted">{overview.error ? String(overview.error) : at("sage.loading")}</p>}>
          <section class="sage-section">
            <h3 class="sage-section-title">{at("sage.title")}</h3>
            <div class="sage-card">
              <div class="sage-row">
                <div class="sage-row-text">
                  <strong>{at("sage.enable")}</strong>
                  <span>{at("sage.enableHint")}</span>
                  <span class="sage-hint">{at("sage.shortcutHint")}</span>
                </div>
                <div class="sage-row-control">
                  <span class="sage-chip" data-tone={overview.latest?.status.enabled ? "on" : undefined}>
                    {overview.latest?.status.enabled ? at("sage.on") : at("sage.off")}
                  </span>
                  <button
                    type="button"
                    role="switch"
                    aria-checked={!!overview.latest?.settings.enabled}
                    aria-label={at("sage.enable")}
                    class="sage-switch"
                    disabled={busy() === "patch"}
                    onClick={() => void apply({ enabled: !overview.latest?.settings.enabled })}
                  >
                    <span />
                  </button>
                </div>
              </div>
            </div>
          </section>

          <section class="sage-section">
            <h3 class="sage-section-title">{at("sage.behavior")}</h3>
            <div class="sage-card">
              <div class="sage-row">
                <div class="sage-row-text">
                  <strong>{at("sage.evidenceGates")}</strong>
                  <span>{at("sage.evidenceGatesHint")}</span>
                </div>
                <button
                  type="button"
                  role="switch"
                  aria-checked={overview.latest?.settings.evidence_gates ?? true}
                  aria-label={at("sage.evidenceGates")}
                  class="sage-switch"
                  disabled={busy() === "patch"}
                  onClick={() => void apply({ evidence_gates: !(overview.latest?.settings.evidence_gates ?? true) })}
                >
                  <span />
                </button>
              </div>
              <div class="sage-row">
                <div class="sage-row-text">
                  <strong>{at("sage.decisionRecord")}</strong>
                  <span>{at("sage.decisionRecordHint")}</span>
                </div>
                <button
                  type="button"
                  role="switch"
                  aria-checked={overview.latest?.settings.decision_record ?? true}
                  aria-label={at("sage.decisionRecord")}
                  class="sage-switch"
                  disabled={busy() === "patch"}
                  onClick={() => void apply({ decision_record: !(overview.latest?.settings.decision_record ?? true) })}
                >
                  <span />
                </button>
              </div>
              <div class="sage-row">
                <div class="sage-row-text">
                  <strong>{at("sage.reasoningBoost")}</strong>
                  <span>{at("sage.reasoningBoostHint")}</span>
                </div>
                <button
                  type="button"
                  role="switch"
                  aria-checked={overview.latest?.settings.reasoning_boost ?? true}
                  aria-label={at("sage.reasoningBoost")}
                  class="sage-switch"
                  disabled={busy() === "patch"}
                  onClick={() => void apply({ reasoning_boost: !(overview.latest?.settings.reasoning_boost ?? true) })}
                >
                  <span />
                </button>
              </div>
            </div>
          </section>

          <section class="sage-section">
            <div class="sage-section-head">
              <div>
                <h3 class="sage-section-title">{at("sage.personas")}</h3>
                <p class="sage-muted">{at("sage.personasHint")}</p>
              </div>
              <Button variant="outline" size="normal" onClick={startNew}>
                {at("sage.newPersona")}
              </Button>
            </div>
            <div class="sage-card">
              <For each={personas()} fallback={<p class="sage-muted sage-pad">{at("sage.loading")}</p>}>
                {(persona) => {
                  const scope = scopeOf(persona)
                  const isDisabled = () => disabled().includes(persona.name)
                  const isPinned = () => pinned().includes(persona.name)
                  const isActive = () => (overview.latest?.status.active ?? []).includes(persona.name)
                  return (
                    <div class="sage-persona" data-disabled={isDisabled() || undefined}>
                      <div class="sage-persona-main">
                        <div class="sage-persona-line">
                          <strong>{persona.name}</strong>
                          <span class="sage-chip">{at(scope === "builtin" ? "sage.builtin" : scope === "project" ? "sage.project" : "sage.user")}</span>
                          <Show when={isActive() && !isDisabled()}>
                            <span class="sage-chip" data-tone="on">
                              {at("sage.active")}
                            </span>
                          </Show>
                          <Show when={isPinned() && !isDisabled()}>
                            <span class="sage-chip" data-tone="pin">
                              {at("sage.pinned")}
                            </span>
                          </Show>
                          <Show when={isDisabled()}>
                            <span class="sage-chip">{at("sage.disabled")}</span>
                          </Show>
                        </div>
                        <div class="sage-persona-title">{persona.title}</div>
                        <div class="sage-muted">{persona.summary}</div>
                        <Show when={(persona.evidence ?? []).length > 0}>
                          <div class="sage-hint">{(persona.evidence ?? []).join(" · ")}</div>
                        </Show>
                        <Show when={persona.path}>
                          <div class="sage-hint sage-path">{persona.path}</div>
                        </Show>
                      </div>
                      <div class="sage-persona-actions">
                        <button type="button" class="sage-btn" disabled={busy() === "patch"} onClick={() => togglePinned(persona.name, !isPinned())}>
                          {isPinned() ? at("sage.unpin") : at("sage.pin")}
                        </button>
                        <button type="button" class="sage-btn" disabled={busy() === "patch"} onClick={() => toggleDisabled(persona.name, isDisabled())}>
                          {isDisabled() ? at("sage.enablePersona") : at("sage.disable")}
                        </button>
                        <button type="button" class="sage-btn" onClick={() => startEdit(persona, scope === "builtin")}>
                          {scope === "builtin" ? at("sage.customize") : at("sage.edit")}
                        </button>
                        <Show when={scope !== "builtin"}>
                          <button
                            type="button"
                            class="sage-btn"
                            data-variant={deleteConfirm() === persona.name ? "danger" : undefined}
                            disabled={deleting() === persona.name}
                            onClick={() => void remove(persona)}
                          >
                            {deleteConfirm() === persona.name ? at("sage.deleteConfirm") : at("sage.delete")}
                          </button>
                        </Show>
                      </div>
                    </div>
                  )
                }}
              </For>
            </div>
          </section>

          <Show when={editing() !== null}>
            <section class="sage-section">
              <h3 class="sage-section-title">{editing() === "" ? at("sage.createTitle") : at("sage.editTitle", { name: editing() ?? "" })}</h3>
              <div class="sage-card sage-form">
                <div class="sage-grid">
                  <label class="sage-field">
                    <span>{at("sage.name")}</span>
                    <input
                      value={draft().name}
                      disabled={editing() !== ""}
                      spellcheck={false}
                      autocomplete="off"
                      placeholder="accessibility"
                      onInput={(event) => setDraft({ ...draft(), name: event.currentTarget.value })}
                    />
                    <em>{at("sage.nameHint")}</em>
                  </label>
                  <label class="sage-field">
                    <span>{at("sage.personaTitle")}</span>
                    <input
                      value={draft().title}
                      spellcheck={false}
                      placeholder={at("sage.personaTitlePlaceholder")}
                      onInput={(event) => setDraft({ ...draft(), title: event.currentTarget.value })}
                    />
                  </label>
                  <label class="sage-field sage-wide">
                    <span>{at("sage.summary")}</span>
                    <input
                      value={draft().summary}
                      spellcheck={false}
                      onInput={(event) => setDraft({ ...draft(), summary: event.currentTarget.value })}
                    />
                    <em>{at("sage.summaryHint")}</em>
                  </label>
                  <label class="sage-field">
                    <span>{at("sage.triggers")}</span>
                    <input
                      value={draft().triggers}
                      spellcheck={false}
                      placeholder="accessibility, wcag, aria, erişilebilirlik"
                      onInput={(event) => setDraft({ ...draft(), triggers: event.currentTarget.value })}
                    />
                    <em>{at("sage.triggersHint")}</em>
                  </label>
                  <label class="sage-field">
                    <span>{at("sage.globs")}</span>
                    <input
                      value={draft().globs}
                      spellcheck={false}
                      placeholder="*.tsx, **/a11y/**"
                      onInput={(event) => setDraft({ ...draft(), globs: event.currentTarget.value })}
                    />
                    <em>{at("sage.globsHint")}</em>
                  </label>
                  <label class="sage-field sage-wide">
                    <span>{at("sage.evidence")}</span>
                    <textarea
                      rows={3}
                      spellcheck={false}
                      value={draft().evidence}
                      onInput={(event) => setDraft({ ...draft(), evidence: event.currentTarget.value })}
                    />
                    <em>{at("sage.evidenceHint")}</em>
                  </label>
                  <label class="sage-field sage-wide">
                    <span>{at("sage.playbook")}</span>
                    <textarea
                      rows={10}
                      spellcheck={false}
                      value={draft().playbook}
                      onInput={(event) => setDraft({ ...draft(), playbook: event.currentTarget.value })}
                    />
                    <em>{at("sage.playbookHint")}</em>
                  </label>
                  <div class="sage-field sage-wide">
                    <span>{at("sage.scope")}</span>
                    <div class="sage-segmented" role="radiogroup" aria-label={at("sage.scope")}>
                      <button type="button" role="radio" aria-checked={draft().scope === "project"} onClick={() => setDraft({ ...draft(), scope: "project" })}>
                        {at("sage.scopeProject")}
                      </button>
                      <button type="button" role="radio" aria-checked={draft().scope === "user"} onClick={() => setDraft({ ...draft(), scope: "user" })}>
                        {at("sage.scopeUser")}
                      </button>
                    </div>
                    <em>{at("sage.overrideNote")}</em>
                  </div>
                </div>
                <Show when={formError()}>
                  <p class="sage-error">{formError()}</p>
                </Show>
                <div class="sage-form-actions">
                  <button type="button" class="sage-btn" onClick={() => setEditing(null)}>
                    {at("common.cancel")}
                  </button>
                  <button type="button" class="sage-btn sage-btn-primary" disabled={saving()} onClick={() => void save()}>
                    {saving() ? "…" : at("common.save")}
                  </button>
                </div>
              </div>
            </section>
          </Show>
        </Show>
      </div>
    </>
  )
}
