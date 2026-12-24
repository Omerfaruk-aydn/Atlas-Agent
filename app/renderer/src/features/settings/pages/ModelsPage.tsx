import { useCallback, useEffect, useMemo, useState } from "react";
import { http } from "../../../api/http";
import type { UsageInfo } from "../../../api/types";
import { t, type Key } from "../../../lib/i18n";
import { IconRetry } from "../../../primitives/icons";
import { Picker } from "../../../primitives/Picker";
import { useApp } from "../../../stores/app";
import { ProviderLogo } from "../../models/ProviderLogo";
import { Providers } from "../../models/Providers";
import { Card, Empty, Note, Row, Section, errorText, formatCost, formatDateTime, formatNumber, wsApi } from "../common";

function ModelRole({ type, label, hint }: { type: "large" | "small"; label: Key; hint: Key }) {
  const catalog = useApp((s) => s.catalog);
  const selectModel = useApp((s) => s.selectModel);
  const current = catalog?.selected?.[type];
  const value = current ? `${current.provider}\0${current.model}` : "";
  const options = useMemo(
    () => [
      ...(type === "small" ? [{ value: "", label: t("settings.smallModelNone") }] : []),
      ...(catalog?.providers ?? []).flatMap((p) => p.models.map((m) => ({ value: `${p.id}\0${m.id}`, label: m.name, group: p.name, icon: <ProviderLogo id={p.id} size={16} /> }))),
    ],
    [catalog, type],
  );
  return (
    <Row title={t(label)} hint={t(hint)}>
      <Picker
        label={t(label)}
        value={value}
        options={options}
        placeholder={type === "small" ? t("settings.smallModelNone") : t("composer.noModel")}
        searchLabel={t("models.search")}
        emptyLabel={t("sidebar.noResults")}
        onChange={(next) => {
          if (!next) {
            void selectModel("", "", { type });
            return;
          }
          const [provider, model] = next.split("\0");
          void selectModel(provider ?? "", model ?? "", { type });
        }}
      />
    </Row>
  );
}

export function ModelsPage() {
  const [usage, setUsage] = useState<UsageInfo | null>(null);
  const [usageError, setUsageError] = useState("");
  const [loading, setLoading] = useState(true);

  const loadUsage = useCallback(async () => {
    setLoading(true);
    setUsageError("");
    try {
      setUsage(await http.get<UsageInfo>(wsApi("/usage")));
    } catch (err) {
      setUsageError(errorText(err));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadUsage();
  }, [loadUsage]);

  const totalTokens = (usage?.prompt_tokens ?? 0) + (usage?.completion_tokens ?? 0);

  return (
    <>
      <Section title={t("settings.sectionRoles")}>
        <Card>
          <ModelRole type="large" label="settings.largeModel" hint="settings.largeModelHint" />
          <ModelRole type="small" label="settings.smallModel" hint="settings.smallModelHint" />
        </Card>
      </Section>

      <Section title={t("settings.providers")}>
        <Providers />
      </Section>

      <Section
        title={t("usage.section")}
        hint={t("usage.sectionHint")}
        action={
          <button type="button" className="button" disabled={loading} onClick={() => void loadUsage()}>
            <IconRetry />
            {t("usage.refresh")}
          </button>
        }
      >
        {usageError ? (
          <Note tone="danger">{usageError}</Note>
        ) : loading && !usage ? (
          <Empty>{t("settings.loading")}</Empty>
        ) : usage ? (
          <>
            <div className="usage-grid">
              <div className="usage-tile">
                <span className="usage-value">{formatNumber(usage.sessions)}</span>
                <span className="setting-hint">{t("usage.sessions")}</span>
              </div>
              <div className="usage-tile">
                <span className="usage-value">{formatNumber(usage.messages)}</span>
                <span className="setting-hint">{t("usage.messages")}</span>
              </div>
              <div className="usage-tile">
                <span className="usage-value">{formatNumber(totalTokens)}</span>
                <span className="setting-hint">{t("usage.tokens")}</span>
              </div>
              <div className="usage-tile">
                <span className="usage-value">{formatCost(usage.cost)}</span>
                <span className="setting-hint">{t("usage.cost")}</span>
              </div>
            </div>
            {usage.side_chats > 0 && <Note>{t("usage.sideChats").replace("{count}", String(usage.side_chats))}</Note>}
            <Card>
              <div className="status-row usage-head-row">
                <span className="settings-heading">{t("usage.top")}</span>
              </div>
              {usage.top.length === 0 ? (
                <Empty>{t("usage.noSessions")}</Empty>
              ) : (
                usage.top.map((session) => (
                  <div key={session.id} className="status-row usage-row">
                    <span className="usage-title">{session.title || t("usage.untitled")}</span>
                    <span className="setting-hint">
                      {formatNumber(session.prompt_tokens + session.completion_tokens)} {t("usage.tokensShort")} · {formatCost(session.cost)}
                      {session.updated_at ? ` · ${formatDateTime(session.updated_at)}` : ""}
                    </span>
                  </div>
                ))
              )}
            </Card>
          </>
        ) : null}
      </Section>
    </>
  );
}
