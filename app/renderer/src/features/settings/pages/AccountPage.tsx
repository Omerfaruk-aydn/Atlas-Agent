import { useCallback, useEffect, useState } from "react";
import { http } from "../../../api/http";
import type { ProviderAccount, ProviderChoice } from "../../../api/types";
import { t } from "../../../lib/i18n";
import { useApp } from "../../../stores/app";
import { ProviderLogo } from "../../models/ProviderLogo";
import { Card, ConfirmButton, Empty, Note, Row, Section, State, errorText, useWorkspaceId, wsApi } from "../common";

type AccountAction = "primary" | "remove" | "disable" | "enable";

export function AccountPage() {
  const wsId = useWorkspaceId();
  const toast = useApp((s) => s.toast);
  const openSettings = useApp((s) => s.openSettings);
  const reloadCatalog = useApp((s) => s.reloadCatalog);
  const workspace = useApp((s) => s.workspace);
  const [providers, setProviders] = useState<ProviderChoice[] | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");

  const load = useCallback(async (isCancelled?: () => boolean) => {
    if (!wsId) return;
    setError("");
    try {
      const list = await http.get<ProviderChoice[]>(wsApi("/providers", wsId));
      if (!isCancelled?.()) setProviders(list ?? []);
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

  const accountName = (account: ProviderAccount, index: number) =>
    account.label || t(account.kind === "key" ? "providers.keyN" : "providers.accountN").replace("{n}", String(index + 1));

  const change = async (provider: ProviderChoice, account: ProviderAccount, index: number, action: AccountAction) => {
    if (!wsId || busy) return;
    const key = `${provider.id}:${account.slot}:${action}`;
    setBusy(key);
    try {
      await http.post(wsApi(`/providers/${encodeURIComponent(provider.id)}/accounts/${encodeURIComponent(account.slot)}`, wsId), { action });
      const label = accountName(account, index);
      if (action === "primary") toast(t("providers.primaryDone").replace("{name}", label));
      else if (action === "remove") toast(t("account.removed").replace("{name}", label));
      else if (action === "disable") toast(t("account.disabledDone").replace("{name}", label));
      else if (action === "enable") toast(t("account.enabledDone").replace("{name}", label));
      const results = await Promise.allSettled([reloadCatalog(), load()]);
      if (results[0].status === "rejected") toast(errorText(results[0].reason), "danger");
    } catch (err) {
      toast(errorText(err), "danger");
    } finally {
      setBusy("");
    }
  };

  const configured = (providers ?? []).filter((provider) => provider.configured || (provider.account_list?.length ?? 0) > 0);
  const copyWorkspacePath = () => {
    if (!workspace?.path) return;
    void navigator.clipboard
      .writeText(workspace.path)
      .then(() => toast(t("settings.copied")))
      .catch(() => {});
  };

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
              const hasActive = accounts.length === 0 ? provider.configured : accounts.some((a) => !a.disabled);
              return (
                <div key={provider.id} className="account-provider">
                  <div className="account-provider-head">
                    <ProviderLogo id={provider.id} size={18} />
                    <span className="account-provider-name">{provider.name}</span>
                    <State value={hasActive ? "connected" : t("account.disabledOnly")} tone={hasActive ? "success" : "warning"} />
                    {accounts.length > 0 && (
                      <span className="chip">{t(accounts.length === 1 ? "providers.accountsCountOne" : "providers.accountsCount").replace("{n}", String(accounts.length))}</span>
                    )}
                  </div>
                  {accounts.length === 0 ? (
                    <div className="setting-hint account-provider-note">{t("account.providerConfigured")}</div>
                  ) : (
                    <ul className="provider-accounts account-list">
                      {accounts.map((account, index) => {
                        const label = accountName(account, index);
                        return (
                          <li key={account.slot} className="provider-account" data-disabled={account.disabled || undefined}>
                            <span className="provider-account-name">{label}</span>
                            {account.plan && <span className="chip">{account.plan}</span>}
                            {account.kind === "key" && <span className="chip">{t("account.keyKind")}</span>}
                            {account.primary && <span className="chip" data-tone="info">{t("account.primary")}</span>}
                            {account.disabled && <span className="chip">{t("account.disabled")}</span>}
                            <span className="provider-account-actions">
                              {!account.primary && !account.disabled && (
                                <button type="button" className="button" data-size="sm" disabled={busy !== ""} onClick={() => void change(provider, account, index, "primary")}>
                                  {t("account.setPrimary")}
                                </button>
                              )}
                              <button type="button" className="button" data-size="sm" disabled={busy !== ""} onClick={() => void change(provider, account, index, account.disabled ? "enable" : "disable")}>
                                {account.disabled ? t("providers.enable") : t("providers.disable")}
                              </button>
                              <ConfirmButton
                                label={t("providers.remove")}
                                confirmLabel={t("account.removeConfirm")}
                                size="sm"
                                ariaLabel={`${t("providers.remove")}: ${label}`}
                                disabled={busy !== ""}
                                onConfirm={() => change(provider, account, index, "remove")}
                              />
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
            <div className="account-workspace-actions">
              <span className="project-path" title={workspace?.path}>
                {workspace?.path ?? "—"}
              </span>
              {workspace?.path && (
                <>
                  <button type="button" className="button" data-size="sm" onClick={copyWorkspacePath}>
                    {t("common.copy")}
                  </button>
                  <button type="button" className="button" data-size="sm" onClick={() => void window.atlas?.reveal(workspace.path)}>
                    {t("panel.reveal")}
                  </button>
                </>
              )}
            </div>
          </Row>
          <Row title={t("account.storage")} hint={t("account.storageHint")}>
            <State value={t("account.localOnly")} tone="info" />
          </Row>
        </Card>
      </Section>
    </>
  );
}
