import { useEffect, useState } from "react";
import { t } from "../../../lib/i18n";
import { Switch } from "../../../primitives/ui";
import { useApp } from "../../../stores/app";
import { Card, Note, Row, Section } from "../common";

export function NotificationsPage() {
  const ui = useApp((s) => s.ui);
  const setUI = useApp((s) => s.setUI);
  const toast = useApp((s) => s.toast);
  const [minSeconds, setMinSeconds] = useState(String(ui.notifyDoneMinSeconds));
  useEffect(() => setMinSeconds(String(ui.notifyDoneMinSeconds)), [ui.notifyDoneMinSeconds]);

  const test = () => {
    const session = useApp.getState().currentId ?? "";
    void window.atlas?.notify({
      title: "Atlas",
      body: t("settings.notifyTestBody"),
      session,
      silent: !ui.notifySound,
    });
    toast(t("settings.testSent"));
  };

  const commitSeconds = () => {
    if (minSeconds.trim() === "") {
      setMinSeconds(String(ui.notifyDoneMinSeconds));
      return;
    }
    const value = Number(minSeconds);
    if (!Number.isFinite(value) || value < 0 || value > 3600) {
      setMinSeconds(String(ui.notifyDoneMinSeconds));
      return;
    }
    const rounded = Math.round(value);
    setMinSeconds(String(rounded));
    if (rounded !== ui.notifyDoneMinSeconds) setUI("notifyDoneMinSeconds", rounded);
  };

  return (
    <>
      <Section title={t("settings.sectionNotifications")} hint={t("settings.notificationsHint")}>
        <Card>
          <Row title={t("settings.notifyDone")} hint={t("settings.notifyDoneHint")}>
            <Switch label={t("settings.notifyDone")} checked={ui.notifyDone} onChange={(v) => setUI("notifyDone", v)} />
          </Row>
          <Row title={t("settings.notifyDoneMin")} hint={t("settings.notifyDoneMinHint")}>
            <input
              className="number-input"
              type="number"
              min={0}
              max={3600}
              step={5}
              value={minSeconds}
              disabled={!ui.notifyDone}
              aria-label={t("settings.notifyDoneMin")}
              onChange={(e) => setMinSeconds(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") (e.currentTarget as HTMLInputElement).blur();
              }}
              onBlur={commitSeconds}
            />
          </Row>
          <Row title={t("settings.notifyPermission")} hint={t("settings.notifyPermissionHint")}>
            <Switch label={t("settings.notifyPermission")} checked={ui.notifyPermission} onChange={(v) => setUI("notifyPermission", v)} />
          </Row>
          <Row title={t("settings.notifyQuestion")} hint={t("settings.notifyQuestionHint")}>
            <Switch label={t("settings.notifyQuestion")} checked={ui.notifyQuestion} onChange={(v) => setUI("notifyQuestion", v)} />
          </Row>
        </Card>
      </Section>
      <Section title={t("settings.sectionSound")}>
        <Card>
          <Row title={t("settings.notifySound")} hint={t("settings.notifySoundHint")}>
            <Switch label={t("settings.notifySound")} checked={ui.notifySound} onChange={(v) => setUI("notifySound", v)} />
          </Row>
          <Row title={t("settings.notifyTest")} hint={t("settings.notifyTestHint")}>
            <button type="button" className="button" onClick={test}>
              {t("settings.notifySendTest")}
            </button>
          </Row>
        </Card>
        <Note>{t("settings.notifyBackgroundNote")}</Note>
      </Section>
    </>
  );
}
