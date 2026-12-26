import { useEffect, useState } from "react";
import { http } from "../../../api/http";
import type { PermissionMode } from "../../../api/types";
import { t, type Key } from "../../../lib/i18n";
import { Switch } from "../../../primitives/ui";
import { useApp } from "../../../stores/app";
import { Card, Note, Row, Section, State, errorText, wsApi } from "../common";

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

export function PermissionsPage() {
  const settings = useApp((s) => s.settings);
  const loadSettings = useApp((s) => s.loadSettings);
  const mode = settings?.permission_mode ?? "manual";
  const setMode = useApp((s) => s.setPermissionMode);
  const setSessionMode = useApp((s) => s.setSessionMode);
  const toast = useApp((s) => s.toast);
  const [computer, setComputer] = useState<ComputerUseState | null>(null);
  const [computerBusy, setComputerBusy] = useState(false);
  const [modeBusy, setModeBusy] = useState(false);

  useEffect(() => {
    void loadSettings().catch(() => {});
  }, [loadSettings]);

  useEffect(() => {
    let cancelled = false;
    void http
      .get<ComputerUseState>(wsApi("/computer-use"))
      .then((state) => {
        if (!cancelled) setComputer(state);
      })
      .catch(() => {
        if (!cancelled) setComputer({ enabled: false, runtime: false });
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const toggleComputer = async (enabled: boolean) => {
    setComputerBusy(true);
    try {
      const next = await http.post<ComputerUseState>(wsApi("/computer-use"), { enabled });
      setComputer(next);
    } catch (err) {
      toast(errorText(err), "danger");
      void http.get<ComputerUseState>(wsApi("/computer-use")).then(setComputer, () => {});
    } finally {
      setComputerBusy(false);
    }
  };

  const chooseAgentMode = async (modeName: string) => {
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
  const setAuditMode = useApp((s) => s.setAuditMode);

  return (
    <>
      <Section title={t("settings.sectionPermissionMode")} hint={t("settings.permissionsNote")}>
        <Card role="radiogroup" ariaLabel={t("settings.permissions")}>
          {MODES.map((m) => (
            <button key={m.id} type="button" role="radio" aria-checked={m.id === mode} className="radio-row" data-danger={m.id === "bypass" || undefined} onClick={() => void setMode(m.id)}>
              <span className="radio-mark" />
              <span>
                <span className="radio-title">{t(m.label)}</span>
                <span className="setting-hint">{t(m.hint)}</span>
              </span>
            </button>
          ))}
        </Card>
      </Section>

      <Section title={t("settings.sectionComputerUse")} hint={t("settings.computerUseHint")}>
        <Card>
          <Row title={t("settings.computerUse")} hint={t("settings.computerUseRowHint")}>
            <Switch label={t("settings.computerUse")} checked={computer?.enabled ?? false} onChange={(next) => void toggleComputer(next)} />
          </Row>
          <div className="status-row">
            <span>{t("settings.computerUseRuntime")}</span>
            {computerBusy ? <State value="loading" /> : computer?.runtime ? <State value="ready" /> : <State value="unavailable" />}
          </div>
        </Card>
        {!computer?.runtime && computer !== null && <Note tone="warning">{t("settings.computerUseRuntimeNote")}</Note>}
        <Note>{t("settings.computerUseNote")}</Note>
      </Section>

      <Section title={t("settings.sectionAuditMode")} hint={t("settings.auditModeHint")}>
        <Card role="radiogroup" ariaLabel={t("settings.sectionAuditMode")}>
          {AUDIT_MODES.map((m) => (
            <button key={m.id} type="button" role="radio" aria-checked={m.id === auditMode} className="radio-row" onClick={() => void setAuditMode(m.id)}>
              <span className="radio-mark" />
              <span>
                <span className="radio-title">{t(m.label)}</span>
                <span className="setting-hint">{t(m.hint)}</span>
              </span>
            </button>
          ))}
        </Card>
        <Note>{t("settings.auditModeNote")}</Note>
      </Section>

      <Section title={t("settings.sectionAgentMode")} hint={t("settings.agentModeHint")}>
        <Card role="radiogroup" ariaLabel={t("settings.agentMode")}>
          <button type="button" role="radio" aria-checked={sessionMode === "auto"} className="radio-row" disabled={modeBusy} onClick={() => void chooseAgentMode("auto")}>
            <span className="radio-mark" />
            <span>
              <span className="radio-title">{t("settings.agentModeAuto")}</span>
              <span className="setting-hint">{t("settings.agentModeAutoHint")}</span>
            </span>
          </button>
          {modes.map((m) => (
            <button key={m.name} type="button" role="radio" aria-checked={sessionMode === m.name} className="radio-row" disabled={modeBusy} onClick={() => void chooseAgentMode(m.name)}>
              <span className="radio-mark" />
              <span>
                <span className="radio-title">{m.name}</span>
                {m.description && <span className="setting-hint">{m.description}</span>}
              </span>
            </button>
          ))}
        </Card>
        {settings?.active_mode && <Note>{t("settings.agentModeActive").replace("{mode}", settings.active_mode)}</Note>}
        <Note>{t("settings.agentModeBusyNote")}</Note>
      </Section>
    </>
  );
}
