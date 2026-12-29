import { useCallback, useEffect, useState } from "react";
import type { BrowserSettings } from "../../../api/types";
import { t, type Key } from "../../../lib/i18n";
import { IconDownload, IconTrash } from "../../../primitives/icons";
import { Segmented, Switch } from "../../../primitives/ui";
import { useApp } from "../../../stores/app";
import { useBrowserUI } from "../../../stores/browserui";
import { AddressesView } from "../../panel/AddressViews";
import { ExtensionsView, HistoryView, PasswordsView } from "../../panel/BrowserViews";
import { Card, Note, Row, Section } from "../common";

function engineLabel(engine: BrowserSettings["searchEngine"]): string {
  if (!engine) return "";
  return t(`bset.engine${engine[0]!.toUpperCase()}${engine.slice(1)}` as Key);
}

export function BrowserPage() {
  const settings = useBrowserUI((s) => s.settings);
  const setBrowserUI = useBrowserUI((s) => s.set);
  const toast = useApp((s) => s.toast);
  const [never, setNever] = useState<string[]>([]);

  useEffect(() => {
    let cancelled = false;
    void window.atlas?.data.settings
      .get()
      .then((next) => {
        if (!cancelled && next) setBrowserUI({ settings: next });
      })
      .catch(() => {});
    void window.atlas?.data.vault
      .neverList()
      .then((list) => {
        if (!cancelled) setNever(list ?? []);
      })
      .catch(() => {});
    const off = window.atlas?.data.settings.onChange((next) => {
      if (!cancelled && next) setBrowserUI({ settings: next });
    });
    return () => {
      cancelled = true;
      off?.();
    };
  }, [setBrowserUI]);

  const change = async <K extends keyof BrowserSettings>(key: K, value: BrowserSettings[K]) => {
    try {
      const next = await window.atlas?.data.settings.set(key, value);
      if (next) setBrowserUI({ settings: next });
    } catch (err) {
      toast(err instanceof Error ? err.message : String(err), "danger");
    }
  };

  const removeNever = useCallback(async (origin: string) => {
    if (!window.atlas) return;
    try {
      const next = await window.atlas.data.vault.neverRemove(origin);
      setNever(next ?? []);
      toast(t("browser.neverRemoved"));
    } catch (err) {
      toast(err instanceof Error ? err.message : String(err), "danger");
    }
  }, [toast]);

  const openExternal = (url: string) => {
    void window.atlas?.openExternal(url)?.catch?.(() => {});
  };

  return (
    <>
      <Section title={t("browser.sectionSearch")} hint={t("browser.sectionSearchHint")}>
        <Card>
          <Row title={t("bset.engine")} hint={t("browser.engineHint")}>
            <Segmented
              label={t("bset.engine")}
              value={settings.searchEngine}
              options={(["duckduckgo", "google", "bing"] as const).map((id) => ({ value: id, label: engineLabel(id) }))}
              onChange={(value) => void change("searchEngine", value)}
            />
          </Row>
          <Row title={t("bset.offerSave")} hint={t("browser.offerSaveHint")}>
            <Switch label={t("bset.offerSave")} checked={settings.offerSave} onChange={(v) => void change("offerSave", v)} />
          </Row>
          <Row title={t("bset.addressAutofill")} hint={t("browser.addressAutofillHint")}>
            <Switch label={t("bset.addressAutofill")} checked={settings.addressAutofill} onChange={(v) => void change("addressAutofill", v)} />
          </Row>
        </Card>
      </Section>

      <Section title={t("browser.sectionData")} hint={t("browser.sectionDataHint")}>
        <Card>
          <Row title={t("browser.clearData")} hint={t("browser.clearDataHint")}>
            <button type="button" className="button" onClick={() => setBrowserUI({ clearOpen: true })}>
              <IconTrash />
              {t("web.clear")}
            </button>
          </Row>
          <Row title={t("browser.importData")} hint={t("browser.importDataHint")}>
            <button type="button" className="button" onClick={() => setBrowserUI({ importOpen: true })}>
              <IconDownload />
              {t("web.import")}
            </button>
          </Row>
          <Row title={t("browser.neverSave")} hint={t("browser.neverSaveHint")}>
            <span className="chip">{never.length}</span>
          </Row>
          {never.length > 0 && (
            <div className="browser-never-list">
              {never.map((origin) => {
                let host = origin;
                try {
                  host = new URL(origin).host;
                } catch {
                  // Keep the raw origin.
                }
                return (
                  <div key={origin} className="status-row">
                    <span>{host}</span>
                    <button type="button" className="button" data-size="sm" aria-label={`${t("bset.neverRemove")}: ${host}`} onClick={() => void removeNever(origin)}>
                      {t("bset.neverRemove")}
                    </button>
                  </div>
                );
              })}
            </div>
          )}
        </Card>
        <Note>{t("browser.dataNote")}</Note>
      </Section>

      <Section title={t("browser.sectionPasswords")} hint={t("browser.sectionPasswordsHint")}>
        <div className="settings-embed">
          <PasswordsView />
        </div>
      </Section>

      <Section title={t("browser.sectionAddresses")} hint={t("browser.sectionAddressesHint")}>
        <div className="settings-embed">
          <AddressesView />
        </div>
      </Section>

      <Section title={t("browser.sectionHistory")} hint={t("browser.sectionHistoryHint")}>
        <div className="settings-embed">
          <HistoryView onOpen={openExternal} />
        </div>
      </Section>

      <Section title={t("browser.sectionExtensions")} hint={t("browser.sectionExtensionsHint")}>
        <div className="settings-embed">
          <ExtensionsView onVisitStore={() => openExternal("https://chromewebstore.google.com/")} />
        </div>
      </Section>
    </>
  );
}
