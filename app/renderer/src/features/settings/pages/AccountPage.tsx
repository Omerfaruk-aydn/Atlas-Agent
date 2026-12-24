import { useCallback, useEffect, useState } from "react";
import { http } from "../../../api/http";
import type { ProviderAccount, ProviderChoice } from "../../../api/types";
import { t } from "../../../lib/i18n";
import { useApp } from "../../../stores/app";
import { ProviderLogo } from "../../models/ProviderLogo";
import { Card, Empty, Note, Row, Section, State, errorText, wsApi } from "../common";

type AccountAction = "primary" | "remove" | "disable" | "enable";

export function AccountPage() {
  const toast = useApp((s) => s.toast);
  const openSettings = useApp((s) => s.openSettings);
  const reloadCatalog = useApp((s) => s.reloadCatalog);
  const workspace = useApp((s) => s.workspace);
  const [providers, setProviders] = useState<ProviderChoice[] | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [confirmRemove, setConfirmRemove] = useState("");

  const load = useCallback(async () => {
    setError("");
    try {
      const list = await http.get<ProviderChoice[]>(wsApi("/providers"));
      setProviders(list ?? []);
    } catch (err) {
      setError(errorText(err));
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const accountName = (account: ProviderAccount, index: number) =>
    account.label || t(account.kind === "key" ? "providers.keyN" : "providers.accountN").replace("{n}", String(index + 1));

  const change = async (provider: ProviderChoice, account: ProviderAccount, index: number, action: AccountAction) => {
    const key = `${provider.id}:${account.slot}:${action}`;
    if (action === "remove" && confirmRemove !== key) {
      setConfirmRemove(key);
      return;
    }
    setConfirmRemove("");
    setBusy(key);
    try {
      await http.post(wsApi(`/providers/${encodeURIComponent(provider.id)}/accounts/${encodeURIComponent(account.slot)}`), { action });
      if (action === "primary") {
        toast(t("providers.primaryDone").replace("{name}", accountName(account, index)));
      }
      await Promise.all([reloadCatalog().catch(() => {}), load()]);
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      setBusy("");
    }
  };

  const configured = (providers ?? []).filter((provider) => provider.configured || (provider.account_list?.length ?? 0) > 0);

  return (
    <>
      <Section
        title={t("account.sectionProviders")}
        hint={t("account.sectionProvidersHint")}
        action={
          <button type="button" className="button" data-variant="primary" onClick={() => openSettings("models")}>
            {t("account.manage")}
          </button>
        }
      >
        {error && <Note tone="danger">{error}</Note>}
        {providers === null ? (
          <Empty>{t("settings.loading")}</Empty>
        ) : configured.length === 0 ? (
          <Empty>{t("account.none")}</Empty>
        ) : (
          <Card>
            {configured.map((provider) => {
              const accounts = provider.account_list ?? [];
              return (
                <div key={provider.id} className="account-provider">
                  <div className="account-provider-head">
                    <ProviderLogo id={provider.id} size={18} />
                    <span className="account-provider-name">{provider.name}</span>
                    <State value="connected" />
                    {accounts.length > 0 && (
                      <span className="chip">{t(accounts.length === 1 ? "providers.accountsCountOne" : "providers.accountsCount").replace("{n}", String(accounts.length))}</span>
                    )}
                  </div>
                  {accounts.length === 0 ? (
                    <div className="setting-hint account-provider-note">{t("account.providerConfigured")}</div>
                  ) : (
                    <ul className="provider-accounts account-list">
                      {accounts.map((account, index) => {
                        const removeKey = `${provider.id}:${account.slot}:remove`;
                        return (
                          <li key={account.slot} className="provider-account" data-disabled={account.disabled || undefined}>
                            <span className="provider-account-name">{accountName(account, index)}</span>
                            {account.plan && <span className="chip">{account.plan}</span>}
                            {account.kind === "key" && <span className="chip">{t("account.keyKind")}</span>}
                            {account.primary && <span className="chip" data-tone="info">{t("account.primary")}</span>}
                            {account.disabled && <span className="chip">{t("account.disabled")}</span>}
                            <span className="provider-account-actions">
                              {!account.primary && !account.disabled && (
                                <button type="button" className="button" disabled={busy.startsWith(`${provider.id}:${account.slot}:`)} onClick={() => void change(provider, account, index, "primary")}>
                                  {t("account.setPrimary")}
                                </button>
                              )}
                              <button type="button" className="button" disabled={busy.startsWith(`${provider.id}:${account.slot}:`)} onClick={() => void change(provider, account, index, account.disabled ? "enable" : "disable")}>
                                {account.disabled ? t("providers.enable") : t("providers.disable")}
                              </button>
                              <button
                                type="button"
                                className="button"
                                data-variant={confirmRemove === removeKey ? "danger" : undefined}
                                disabled={busy.startsWith(`${provider.id}:${account.slot}:`)}
                                onClick={() => void change(provider, account, index, "remove")}
                              >
                                {confirmRemove === removeKey ? t("account.removeConfirm") : t("providers.remove")}
                              </button>
                            </span>
                          </li>
                        );
                      })}
                    </ul>
                  )}
                </div>
              );
            })}
          </Card>
        )}
        <Note>{t("providers.accountsHint")}</Note>
      </Section>

      <Section title={t("account.local")} hint={t("account.localHint")}>
        <Card>
          <Row title={t("account.server")}>
            <span className="chip">{window.location.host}</span>
          </Row>
          <Row title={t("account.workspace")}>
            <span className="project-path" title={workspace?.path}>
              {workspace?.path ?? "—"}
            </span>
          </Row>
          <Row title={t("account.storage")} hint={t("account.storageHint")}>
            <State value={t("account.localOnly")} />
          </Row>
        </Card>
      </Section>
    </>
  );
}
