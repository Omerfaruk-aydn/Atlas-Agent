// Sync status indicator (toolbar chip) and Pixel Contract Guard results panel.

import { useCallback, useEffect, useState } from "react";
import { t } from "../../lib/i18n";
import { useApp } from "../../stores/app";
import { useDesign } from "../../stores/design";
import {
  failingRegionsOf,
  fetchSyncStatus,
  pullCodeToCanvas,
  pushCanvasToCode,
  runContractCheck,
  syncArtifactURL,
  syncBadgeFor,
  type SyncStatusReport,
} from "./sync";

export function useDesignSyncStatus(file: string | null, wsId: string) {
  const [status, setStatus] = useState<SyncStatusReport | null>(null);
  const [busy, setBusy] = useState(false);

  const refresh = useCallback(async () => {
    if (!file || !wsId) {
      setStatus(null);
      return;
    }
    try {
      const next = await fetchSyncStatus(wsId, file);
      setStatus(next);
    } catch {
      setStatus(null);
    }
  }, [file, wsId]);

  useEffect(() => {
    void refresh();
    const timer = window.setInterval(() => {
      void refresh();
    }, 5000);
    return () => window.clearInterval(timer);
  }, [refresh]);

  return { status, setStatus, busy, setBusy, refresh };
}

export function SyncIndicator({
  status,
  open,
  onToggle,
}: {
  status: SyncStatusReport | null;
  open: boolean;
  onToggle: () => void;
}) {
  const badge = syncBadgeFor(status);
  return (
    <button
      type="button"
      className="design-chip design-sync-chip"
      data-tone={badge.tone}
      aria-expanded={open}
      aria-label={t("design.sync.title")}
      title={t("design.sync.title")}
      onClick={onToggle}
    >
      <span className="design-sync-dot" aria-hidden="true" />
      <span>{t(badge.labelKey)}</span>
    </button>
  );
}

export function SyncPanel({
  status,
  busy,
  onBusy,
  onRefresh,
  onClose,
}: {
  status: SyncStatusReport | null;
  busy: boolean;
  onBusy: (v: boolean) => void;
  onRefresh: () => Promise<void>;
  onClose: () => void;
}) {
  const file = useDesign((s) => s.file);
  const wsId = useDesign((s) => s.wsId) || useApp((s) => s.workspace?.id ?? "");
  const [error, setError] = useState("");

  const act = async (fn: () => Promise<unknown>, reloadDoc = false) => {
    setError("");
    onBusy(true);
    try {
      await fn();
      if (reloadDoc) {
        await useDesign.getState().poll();
      }
      await onRefresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
      await onRefresh();
    } finally {
      onBusy(false);
    }
  };

  const lastCheck = status?.last_check ?? null;
  const conflicts = status?.conflicts ?? [];

  return (
    <aside className="design-sync-panel" aria-label={t("design.sync.title")}>
      <header className="design-sync-head">
        <strong>{t("design.sync.title")}</strong>
        <div className="design-sync-head-actions">
          <button type="button" className="design-chip" disabled={busy} onClick={() => void onRefresh()}>
            {t("design.sync.refresh")}
          </button>
          <button type="button" className="icon-button" aria-label={t("design.sync.close")} onClick={onClose}>
            ×
          </button>
        </div>
      </header>

      <div className="design-sync-body">
        {error && (
          <p className="design-sync-error" role="alert">
            {error}
          </p>
        )}

        {!status?.linked ? (
          <p className="design-muted">{t("design.sync.unlinked")}</p>
        ) : (
          <>
            <div className="design-sync-meta">
              <span>{status.manifest?.framework.toUpperCase()}</span>
              <span>
                {t("design.sync.mappedNodes")}: {status.manifest?.entries?.length ?? 0}
              </span>
              <span>rev {status.manifest?.sync_revision ?? 0}</span>
            </div>

            {file && wsId && (
              <div className="design-sync-actions">
                <button type="button" className="design-button" disabled={busy} onClick={() => void act(() => pushCanvasToCode(wsId, file, false))}>
                  {t("design.sync.push")}
                </button>
                <button type="button" className="design-button" disabled={busy} onClick={() => void act(() => pullCodeToCanvas(wsId, file), true)}>
                  {t("design.sync.pull")}
                </button>
                <button type="button" className="design-button" disabled={busy} onClick={() => void act(() => runContractCheck(wsId, file))}>
                  {t("design.sync.checkContract")}
                </button>
              </div>
            )}

            {conflicts.length > 0 && (
              <section className="design-sync-section">
                <h4>{t("design.sync.conflicts")}</h4>
                <ul className="design-sync-list">
                  {conflicts.map((c, idx) => (
                    <li key={`${c.file}-${idx}`} className="design-sync-conflict">
                      <strong>{c.file}</strong>
                      <span>{c.message}</span>
                    </li>
                  ))}
                </ul>
              </section>
            )}
          </>
        )}

        <section className="design-sync-section">
          <h4>
            {lastCheck
              ? lastCheck.passed
                ? t("design.sync.contractPass")
                : t("design.sync.contractFail")
              : t("design.sync.noContract")}
          </h4>
          {lastCheck && (
            <>
              <p className="design-muted">{lastCheck.summary}</p>
              <ul className="design-sync-viewports">
                {lastCheck.viewports.map((vp) => {
                  const regions = failingRegionsOf(vp);
                  return (
                    <li key={vp.viewport.name} className="design-sync-vp" data-passed={vp.passed || undefined}>
                      <div className="design-sync-vp-head">
                        <span>
                          {vp.viewport.name} ({vp.viewport.width}×{vp.viewport.height})
                        </span>
                        <span>{vp.diff_percent.toFixed(2)}%</span>
                      </div>
                      {vp.error && <p className="design-sync-error">{vp.error}</p>}
                      {regions.length > 0 && (
                        <div className="design-sync-regions">
                          <span>{t("design.sync.regions")}:</span>
                          {regions.slice(0, 4).map((r) => (
                            <span key={r.name} className="design-sync-region-pill" data-passed={r.passed || undefined}>
                              {r.name} ({r.diff_percent.toFixed(1)}%)
                            </span>
                          ))}
                        </div>
                      )}
                      {vp.diff_image_path && wsId && !vp.passed && (
                        <img
                          className="design-sync-diff-img"
                          src={syncArtifactURL(wsId, vp.diff_image_path)}
                          alt={`${t("design.sync.diffPreview")} ${vp.viewport.name}`}
                        />
                      )}
                    </li>
                  );
                })}
              </ul>
            </>
          )}
        </section>
      </div>
    </aside>
  );
}
