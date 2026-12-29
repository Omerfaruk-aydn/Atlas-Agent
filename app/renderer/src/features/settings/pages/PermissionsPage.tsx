import { useEffect, useState, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { http } from "../../../api/http";
import type { PermissionMode } from "../../../api/types";
import { t, type Key } from "../../../lib/i18n";
import { Switch } from "../../../primitives/ui";
import { useApp } from "../../../stores/app";
import { Card, Note, Row, Section, State, errorText, useWorkspaceId, wsApi } from "../common";

const MODES: { id: PermissionMode; label: Key; hint: Key }[] = [
  { id: "manual", label: "mode.manual", hint: "mode.manual.hint" },
  { id: "auto_accept_edits", label: "mode.autoEdits", hint: "mode.autoEdits.hint" },
  { id: "plan", label: "mode.plan", hint: "mode.plan.hint" },
  { id: "bypass", label: "mode.bypass", hint: "mode.bypass.hint" },
];

const AUDIT_MODES: { id: "off" | "normal" | "strict"; label: Key; hint: Key }[] = [
  { id: "off", label: "settings.auditOff", hint: "settings.auditOffHint" },
  { id: "normal", label: "settings.auditNormal", hint: "settings.auditNormalHint" },
  { id: "strict", label: "settings.auditStrict", hint: "settings.auditStrictHint" },
];

interface ComputerUseState {
  enabled: boolean;
  runtime: boolean;
}

function handleRadioArrows(e: ReactKeyboardEvent<HTMLElement>) {
  if (e.key !== "ArrowDown" && e.key !== "ArrowUp" && e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
  const group = e.currentTarget;
  const radios = Array.from(group.querySelectorAll<HTMLButtonElement>('button[role="radio"]:not(:disabled)'));
  const idx = radios.indexOf(document.activeElement as HTMLButtonElement);
  if (idx < 0 || radios.length === 0) return;
  e.preventDefault();
  const dir = e.key === "ArrowDown" || e.key === "ArrowRight" ? 1 : -1;
  const next = radios[(idx + dir + radios.length) % radios.length];
  next?.focus();
  next?.click();
}

export function PermissionsPage() {
  const wsId = useWorkspaceId();
  const settings = useApp((s) => s.settings);
  const loadSettings = useApp((s) => s.loadSettings);
  const mode = settings?.permission_mode ?? "manual";
  const setMode = useApp((s) => s.setPermissionMode);
  const setSessionMode = useApp((s) => s.setSessionMode);
  const setAuditMode = useApp((s) => s.setAuditMode);
  const toast = useApp((s) => s.toast);
  const [computer, setComputer] = useState<ComputerUseState | null>(null);
  const [computerError, setComputerError] = useState("");
  const [computerBusy, setComputerBusy] = useState(false);
  const [modeBusy, setModeBusy] = useState(false);

  useEffect(() => {
    void loadSettings().catch(() => {});
  }, [loadSettings]);

  useEffect(() => {
    if (!wsId) return;
    let cancelled = false;
    setComputerError("");
    void http
      .get<ComputerUseState>(wsApi("/computer-use", wsId))
      .then((state) => {
        if (!cancelled) setComputer(state);
      })
      .catch((err) => {
        if (!cancelled) {
          setComputerError(errorText(err));
          setComputer(null);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [wsId]);

  const toggleComputer = async (enabled: boolean) => {
    if (!wsId || computerBusy) return;
    setComputerBusy(true);
    setComputerError("");
    try {
      const next = await http.post<ComputerUseState>(wsApi("/computer-use", wsId), { enabled });
      setComputer(next);
    } catch (err) {
      toast(errorText(err), "danger");
      void http
        .get<ComputerUseState>(wsApi("/computer-use", wsId))
        .then(setComputer, () => {});
    } finally {
      setComputerBusy(false);
    }
  };

  const choosePermission = async (next: PermissionMode) => {
    if (modeBusy || next === mode) return;
    setModeBusy(true);
    try {
      await setMode(next);
    } finally {
      setModeBusy(false);
    }
  };

  const chooseAudit = async (next: "off" | "normal" | "strict") => {
    if (modeBusy || next === (settings?.audit_mode ?? "normal")) return;
    setModeBusy(true);
    try {
      await setAuditMode(next);
    } finally {
      setModeBusy(false);
    }
  };

  const chooseAgentMode = async (modeName: string) => {
    if (modeBusy) return;
    setModeBusy(true);
    try {
      await setSessionMode(modeName);
    } catch {
      // The store already reported the failure.
    } finally {
      setModeBusy(false);
    }
  };

  const sessionMode = settings?.session_mode || "auto";
  const modes = settings?.modes ?? [];
  const auditMode = settings?.audit_mode ?? "normal";

  return (
    <>
      <Section title={t("settings.sectionPermissionMode")} hint={t("settings.permissionsNote")}>
        <div role="radiogroup" aria-label={t("settings.permissions")} onKeyDown={handleRadioArrows}>
          <Card>
            {MODES.map((m) => (
              <button
                key={m.id}
                type="button"
                role="radio"
                aria-checked={m.id === mode}
                tabIndex={m.id === mode ? 0 : -1}
                disabled={modeBusy}
                className="radio-row"
                data-danger={m.id === "bypass" || undefined}
                onClick={() => void choosePermission(m.id)}
              >
                <span className="radio-mark" />
                <span>
                  <span className="radio-title">{t(m.label)}</span>
                  <span className="setting-hint">{t(m.hint)}</span>
                </span>
              </button>
            ))}
          </Card>
        </div>
      </Section>

      <Section title={t("settings.sectionComputerUse")} hint={t("settings.computerUseHint")}>
        <Card>
          <Row title={t("settings.computerUse")} hint={t("settings.computerUseRowHint")}>
            <Switch label={t("settings.computerUse")} checked={computer?.enabled ?? false} disabled={computerBusy || computer === null} onChange={(next) => void toggleComputer(next)} />
          </Row>
          <div className="status-row">
            <span>{t("settings.computerUseRuntime")}</span>
            {computerBusy ? (
              <State value={t("settings.loading")} tone="info" />
            ) : computerError ? (
              <State value="unavailable" error={computerError} tone="danger" />
            ) : computer?.runtime ? (
              <State value="ready" tone="success" />
            ) : (
              <State value="unavailable" tone="warning" />
            )}
          </div>
        </Card>
        {computerError && <Note tone="danger">{computerError}</Note>}
        {!computerError && !computer?.runtime && computer !== null && <Note tone="warning">{t("settings.computerUseRuntimeNote")}</Note>}
        <Note>{t("settings.computerUseNote")}</Note>
      </Section>

      <Section title={t("settings.sectionAuditMode")} hint={t("settings.auditModeHint")}>
        <div role="radiogroup" aria-label={t("settings.sectionAuditMode")} onKeyDown={handleRadioArrows}>
          <Card>
            {AUDIT_MODES.map((m) => (
              <button
                key={m.id}
                type="button"
                role="radio"
                aria-checked={m.id === auditMode}
                tabIndex={m.id === auditMode ? 0 : -1}
                disabled={modeBusy}
                className="radio-row"
                onClick={() => void chooseAudit(m.id)}
              >
                <span className="radio-mark" />
                <span>
                  <span className="radio-title">{t(m.label)}</span>
                  <span className="setting-hint">{t(m.hint)}</span>
                </span>
              </button>
            ))}
          </Card>
        </div>
        <Note>{t("settings.auditModeNote")}</Note>
      </Section>

      <Section title={t("settings.sectionAgentMode")} hint={t("settings.agentModeHint")}>
        <div role="radiogroup" aria-label={t("settings.agentMode")} onKeyDown={handleRadioArrows}>
          <Card>
            <button type="button" role="radio" aria-checked={sessionMode === "auto"} tabIndex={sessionMode === "auto" ? 0 : -1} className="radio-row" disabled={modeBusy} onClick={() => void chooseAgentMode("auto")}>
              <span className="radio-mark" />
              <span>
                <span className="radio-title">{t("settings.agentModeAuto")}</span>
                <span className="setting-hint">{t("settings.agentModeAutoHint")}</span>
              </span>
            </button>
            {modes.map((m) => (
              <button key={m.name} type="button" role="radio" aria-checked={sessionMode === m.name} tabIndex={sessionMode === m.name ? 0 : -1} className="radio-row" disabled={modeBusy} onClick={() => void chooseAgentMode(m.name)}>
                <span className="radio-mark" />
                <span>
                  <span className="radio-title">{m.name}</span>
                  {m.description && <span className="setting-hint">{m.description}</span>}
                </span>
              </button>
            ))}
          </Card>
        </div>
        {settings?.active_mode && <Note>{t("settings.agentModeActive").replace("{mode}", settings.active_mode)}</Note>}
        <Note>{t("settings.agentModeBusyNote")}</Note>
      </Section>
    </>
  );
}
