import { useCallback, useEffect, useRef, useState } from "react";
import {
  decideRemotePending,
  getRemoteStatus,
  pairRemote,
  revokeAllRemoteDevices,
  revokeRemoteDevice,
  setRemoteDevicePreviews,
  startRemote,
  stopRemote,
  type RemoteNetworkMode,
  type RemotePairing,
  type RemoteStatus,
  type RemoteWANProvider,
} from "../../api/remote";
import { t } from "../../lib/i18n";
import { Picker } from "../../primitives/Picker";
import { Segmented, Switch } from "../../primitives/ui";
import { useApp } from "../../stores/app";
import { Card, ConfirmButton, Empty, Note, Row, Section } from "./common";

function formatTimestamp(unixSeconds: number): string {
  if (!unixSeconds) return "—";
  return new Date(unixSeconds * 1000).toLocaleString();
}

function formatCountdown(secondsLeft: number): string {
  const s = Math.max(0, secondsLeft);
  const mins = Math.floor(s / 60);
  const secs = s % 60;
  return `${mins}:${String(secs).padStart(2, "0")}`;
}

function codeDigits(code: string): string[] {
  return code.replace(/\s+/g, "").split("");
}

function modeLabel(mode: RemoteStatus["mode"]): string {
  switch (mode) {
    case "lan":
      return t("remote.modeLan");
    case "local":
      return t("remote.modeLocal");
    case "relay":
      return t("remote.modeRelay");
    case "funnel":
      return t("remote.modeFunnel");
    case "tunnel":
      return t("remote.modeTunnel");
    default:
      return t("remote.modeOff");
  }
}

export function RemoteControl() {
  const workspaceId = useApp((s) => s.workspace?.id ?? null);
  const toast = useApp((s) => s.toast);

  const [status, setStatus] = useState<RemoteStatus | null>(null);
  const [pairing, setPairing] = useState<RemotePairing | null>(null);
  const [networkMode, setNetworkMode] = useState<RemoteNetworkMode>("lan");
  const [wanProvider, setWanProvider] = useState<RemoteWANProvider>("auto");
  const [relayUrl, setRelayUrl] = useState<string>("");
  const [selectedLan, setSelectedLan] = useState<string>("");
  const [busy, setBusy] = useState(false);
  const [previewBusy, setPreviewBusy] = useState<Record<string, boolean>>({});
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [nowSec, setNowSec] = useState(() => Math.floor(Date.now() / 1000));
  const [qrDuration, setQrDuration] = useState(120);
  const reqIdRef = useRef(0);
  const copyTimerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    };
  }, []);

  const refresh = useCallback(async () => {
    if (!workspaceId) return;
    const reqId = ++reqIdRef.current;
    try {
      const next = await getRemoteStatus(workspaceId);
      if (reqId !== reqIdRef.current) return;
      setStatus(next);
      setError(null);
      const lans = next.lan_addresses ?? [];
      setSelectedLan((cur) => next.selected_lan || cur || lans[0]?.Address || "");
      if (next.wan_providers?.relay_url) {
        setRelayUrl((cur) => cur || next.wan_providers?.relay_url || "");
      }
      if (!next.running) {
        setPairing(null);
      }
    } catch (err) {
      if (reqId !== reqIdRef.current) return;
      setError(err instanceof Error ? err.message : String(err));
    }
  }, [workspaceId]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  // Poll while running so incoming phone pairing requests appear automatically.
  useEffect(() => {
    if (!workspaceId || !status?.running) return;
    const timer = window.setInterval(() => {
      if (document.hidden) return;
      void refresh();
    }, 2500);
    return () => window.clearInterval(timer);
  }, [workspaceId, status?.running, refresh]);

  // Live 1s countdown for the active QR code expiry bar.
  useEffect(() => {
    if (!pairing) return;
    const tick = () => setNowSec(Math.floor(Date.now() / 1000));
    tick();
    const timer = window.setInterval(() => {
      const now = Math.floor(Date.now() / 1000);
      setNowSec(now);
      if (now >= pairing.expires_at) window.clearInterval(timer);
    }, 1000);
    return () => window.clearInterval(timer);
  }, [pairing]);

  if (!workspaceId) {
    return <Empty>{t("remote.noWorkspace")}</Empty>;
  }

  const handleStart = async () => {
    if (networkMode === "wan" && wanProvider === "relay") {
      const trimmed = relayUrl.trim();
      if (!/^https?:\/\/\S+$/i.test(trimmed)) {
        const msg = t("remote.relayUrlHint");
        setError(msg);
        toast(msg, "danger");
        return;
      }
    }
    setBusy(true);
    setError(null);
    const reqId = ++reqIdRef.current;
    try {
      const next = await startRemote(workspaceId, {
        mode: networkMode,
        lanAddress: networkMode === "lan" ? selectedLan : undefined,
        wanProvider: networkMode === "wan" ? wanProvider : undefined,
        relayUrl: networkMode === "wan" && wanProvider === "relay" ? relayUrl.trim() : undefined,
      });
      if (reqId !== reqIdRef.current) return;
      setStatus(next);
      if (next.pairing) {
        setPairing(next.pairing);
        setQrDuration(Math.max(30, next.pairing.expires_at - Math.floor(Date.now() / 1000)));
      }
    } catch (err) {
      if (reqId !== reqIdRef.current) return;
      const msg = err instanceof Error ? err.message : String(err);
      setError(msg);
      toast(msg, "danger");
    } finally {
      setBusy(false);
    }
  };

  const handleStop = async () => {
    setBusy(true);
    setError(null);
    const reqId = ++reqIdRef.current;
    try {
      const next = await stopRemote(workspaceId);
      if (reqId !== reqIdRef.current) return;
      setStatus(next);
      setPairing(null);
    } catch (err) {
      if (reqId !== reqIdRef.current) return;
      const msg = err instanceof Error ? err.message : String(err);
      setError(msg);
      toast(msg, "danger");
    } finally {
      setBusy(false);
    }
  };

  const handleNewQR = async () => {
    if (!status?.running) return;
    setBusy(true);
    setError(null);
    const reqId = ++reqIdRef.current;
    try {
      const next = await pairRemote(workspaceId);
      if (reqId !== reqIdRef.current) return;
      setPairing(next);
      setQrDuration(Math.max(30, next.expires_at - Math.floor(Date.now() / 1000)));
    } catch (err) {
      if (reqId !== reqIdRef.current) return;
      const msg = err instanceof Error ? err.message : String(err);
      setError(msg);
      toast(msg, "danger");
    } finally {
      setBusy(false);
    }
  };

  const handleCopy = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
      copyTimerRef.current = window.setTimeout(() => {
        setCopied(false);
        copyTimerRef.current = null;
      }, 1600);
      toast(t("panel.copied"));
    } catch {
      toast(t("remote.copyFailed"), "danger");
    }
  };

  const handleDecidePending = async (pendingId: string, accept: boolean) => {
    setBusy(true);
    const reqId = ++reqIdRef.current;
    try {
      const next = await decideRemotePending(workspaceId, pendingId, accept);
      if (reqId === reqIdRef.current) setStatus(next);
    } catch (err) {
      toast(err instanceof Error ? err.message : String(err), "danger");
    } finally {
      setBusy(false);
    }
  };

  const handleTogglePreviews = async (deviceId: string, enabled: boolean) => {
    if (previewBusy[deviceId]) return;
    setPreviewBusy((m) => ({ ...m, [deviceId]: true }));
    const reqId = ++reqIdRef.current;
    try {
      const next = await setRemoteDevicePreviews(workspaceId, deviceId, enabled);
      if (reqId === reqIdRef.current) setStatus(next);
    } catch (err) {
      toast(err instanceof Error ? err.message : String(err), "danger");
    } finally {
      setPreviewBusy((m) => ({ ...m, [deviceId]: false }));
    }
  };

  const handleRevoke = async (deviceId: string) => {
    setBusy(true);
    const reqId = ++reqIdRef.current;
    try {
      const next = await revokeRemoteDevice(workspaceId, deviceId);
      if (reqId === reqIdRef.current) setStatus(next);
    } catch (err) {
      toast(err instanceof Error ? err.message : String(err), "danger");
    } finally {
      setBusy(false);
    }
  };

  const handleRevokeAll = async () => {
    setBusy(true);
    const reqId = ++reqIdRef.current;
    try {
      const next = await revokeAllRemoteDevices(workspaceId);
      if (reqId === reqIdRef.current) setStatus(next);
    } catch (err) {
      toast(err instanceof Error ? err.message : String(err), "danger");
    } finally {
      setBusy(false);
    }
  };

  const lanOptions = (status?.lan_addresses ?? []).map((a) => ({
    value: a.Address,
    label: `${a.Address} (${a.Interface})`,
  }));

  const wanOptions: { value: RemoteWANProvider; label: string }[] = [
    { value: "auto", label: t("remote.wanAuto") },
    {
      value: "cloudflared",
      label: status?.wan_providers?.cloudflared
        ? t("remote.wanCloudflaredReady")
        : t("remote.wanCloudflaredMissing"),
    },
    {
      value: "tailscale",
      label: status?.wan_providers?.tailscale
        ? t("remote.wanTailscaleReady")
        : t("remote.wanTailscaleMissing"),
    },
    { value: "relay", label: t("remote.wanRelay") },
  ];

  const wanMissingHint =
    networkMode === "wan" && wanProvider === "cloudflared" && !status?.wan_providers?.cloudflared
      ? t("remote.wanCloudflaredInstall")
      : networkMode === "wan" && wanProvider === "tailscale" && !status?.wan_providers?.tailscale
        ? t("remote.wanTailscaleInstall")
        : null;

  const pending = status?.pending ?? [];
  const devices = status?.devices ?? [];
  const qrLeft = pairing ? Math.max(0, pairing.expires_at - nowSec) : 0;
  const qrExpired = Boolean(pairing && qrLeft === 0);

  return (
    <div className="remote-settings">
      <Section title={t("remote.status")}>
        <Card>
          <Row
            title={status?.running ? t("remote.active") : t("remote.off")}
            hint={`${status ? modeLabel(status.mode) : "…"}${status?.fingerprint ? ` · ${t("remote.fingerprint")}: ${status.fingerprint.slice(0, 16)}…` : ""}`}
          >
            <div className="remote-actions">
              <span className="chip" data-tone={status?.running ? "success" : undefined}>
                {status?.running && <span className="remote-live-dot" aria-hidden="true" />}
                {status?.running ? t("remote.active") : t("remote.off")}
              </span>
              {status?.running ? (
                <button type="button" className="button" disabled={busy} onClick={() => void handleStop()}>
                  {t("remote.stop")}
                </button>
              ) : (
                <button type="button" className="button" data-variant="primary" disabled={busy} onClick={() => void handleStart()}>
                  {t("remote.start")}
                </button>
              )}
            </div>
          </Row>

          {!status?.running && (
            <>
              <Row title={t("remote.networkMode")} hint={t("remote.networkModeHint")}>
                <Segmented
                  label={t("remote.networkMode")}
                  value={networkMode}
                  options={[
                    { value: "lan", label: t("remote.modeLan") },
                    { value: "wan", label: t("remote.modeWan") },
                    { value: "local", label: t("remote.modeLocal") },
                  ]}
                  onChange={(v) => setNetworkMode(v === "local" ? "local" : v === "wan" ? "wan" : "lan")}
                />
              </Row>

              {networkMode === "lan" && lanOptions.length > 0 && (
                <Row title={t("remote.lanAddress")} hint={t("remote.lanAddressHint")}>
                  <Picker
                    label={t("remote.lanAddress")}
                    value={selectedLan}
                    options={lanOptions}
                    onChange={setSelectedLan}
                  />
                </Row>
              )}

              {networkMode === "wan" && (
                <>
                  <Row title={t("remote.wanProvider")} hint={wanMissingHint ?? t("remote.wanProviderHint")}>
                    <Picker
                      label={t("remote.wanProvider")}
                      value={wanProvider}
                      options={wanOptions}
                      onChange={(v) => setWanProvider(v as RemoteWANProvider)}
                    />
                  </Row>
                  {wanProvider === "relay" && (
                    <Row title={t("remote.relayUrl")} hint={t("remote.relayUrlHint")}>
                      <input
                        type="url"
                        className="input"
                        aria-label={t("remote.relayUrl")}
                        placeholder="https://relay.example.com"
                        value={relayUrl}
                        onChange={(e) => setRelayUrl(e.target.value)}
                      />
                    </Row>
                  )}
                </>
              )}
            </>
          )}
        </Card>
        {error && <Note tone="danger">{error}</Note>}
      </Section>

      {status?.running && (
        <Section
          title={t("remote.qrTitle")}
          hint={t("remote.qrHint")}
          action={
            <button type="button" className="button" disabled={busy} onClick={() => void handleNewQR()}>
              {t("remote.newQR")}
            </button>
          }
        >
          {pairing ? (
            <Card>
              <div className="remote-qr-card" data-expired={qrExpired || undefined}>
                <div className="remote-qr-frame">
                  <span className="remote-qr-corner tl" aria-hidden="true" />
                  <span className="remote-qr-corner tr" aria-hidden="true" />
                  <span className="remote-qr-corner bl" aria-hidden="true" />
                  <span className="remote-qr-corner br" aria-hidden="true" />
                  <img src={pairing.qr_data_url} alt={t("remote.qrAlt")} className="remote-qr-img" />
                  {qrExpired && (
                    <div className="remote-qr-expired">
                      <span>{t("remote.expired")}</span>
                      <button type="button" className="button" data-variant="primary" data-size="sm" disabled={busy} onClick={() => void handleNewQR()}>
                        {t("remote.regenerate")}
                      </button>
                    </div>
                  )}
                </div>
                <div className="remote-qr-meta">
                  <code className="remote-url">{pairing.url}</code>
                  <div className="remote-qr-buttons">
                    <button type="button" className="button" onClick={() => void handleCopy(pairing.url)}>
                      {copied ? `✓ ${t("panel.copied")}` : t("remote.copyLink")}
                    </button>
                    <button type="button" className="button" onClick={() => window.atlas?.openExternal(pairing.url)}>
                      {t("panel.openBrowser")}
                    </button>
                  </div>
                  {(() => {
                    const pct = Math.min(100, Math.round((qrLeft / qrDuration) * 100));
                    return (
                      <div className="remote-expiry-wrap" data-low={qrLeft > 0 && qrLeft <= 20 || undefined}>
                        <div className="remote-expiry-bar">
                          <div className="remote-expiry-fill" style={{ width: `${pct}%` }} />
                        </div>
                        <span className="setting-hint">
                          {qrExpired ? t("remote.expired") : t("remote.expiresAt").replace("{time}", formatCountdown(qrLeft))}
                        </span>
                      </div>
                    );
                  })()}
                </div>
              </div>
            </Card>
          ) : (
            <Empty>{t("remote.noQR")}</Empty>
          )}
        </Section>
      )}

      {pending.length > 0 && (
        <Section title={t("remote.pendingTitle")}>
          {pending.map((p) => (
            <div key={p.id} className="remote-pending-card">
              <div className="remote-pending-info">
                <strong>{p.name || t("remote.unnamedDevice")}</strong>
                <span className="setting-hint">
                  {[p.remote, p.user_agent].filter(Boolean).join(" · ")}
                </span>
              </div>
              <div className="remote-pending-code" aria-label={t("remote.verificationCode")}>
                {codeDigits(p.code).map((digit, idx) => (
                  <span key={`${p.id}-${idx}`} className="remote-code-digit">
                    {digit}
                  </span>
                ))}
              </div>
              <div className="remote-pending-actions">
                <button type="button" className="button" data-variant="primary" disabled={busy} onClick={() => void handleDecidePending(p.id, true)}>
                  {t("remote.approve")}
                </button>
                <button type="button" className="button" disabled={busy} onClick={() => void handleDecidePending(p.id, false)}>
                  {t("remote.reject")}
                </button>
              </div>
            </div>
          ))}
        </Section>
      )}

      <Section
        title={t("remote.devicesTitle")}
        action={
          devices.length > 1 ? (
            <ConfirmButton
              label={t("remote.revokeAll")}
              confirmLabel={t("remote.revokeAll")}
              disabled={busy}
              onConfirm={() => handleRevokeAll()}
            />
          ) : undefined
        }
      >
        {devices.length === 0 ? (
          <Empty>{t("remote.noDevices")}</Empty>
        ) : (
          <Card>
            {devices.map((dev) => {
              const devLabel = dev.name || t("remote.unnamedDevice");
              return (
                <Row
                  key={dev.id}
                  title={devLabel}
                  hint={`${t("remote.lastSeen").replace("{time}", formatTimestamp(dev.last_seen))}${dev.user_agent ? ` · ${dev.user_agent}` : ""}`}
                >
                  <div className="remote-device-controls">
                    <span className="remote-preview-toggle">
                      <span>{t("remote.previews")}</span>
                      <Switch
                        label={`${t("remote.previews")}: ${devLabel}`}
                        checked={dev.previews}
                        disabled={!!previewBusy[dev.id]}
                        onChange={(v) => void handleTogglePreviews(dev.id, v)}
                      />
                    </span>
                    <ConfirmButton
                      label={t("remote.revoke")}
                      confirmLabel={t("remote.revoke")}
                      ariaLabel={`${t("remote.revoke")}: ${devLabel}`}
                      disabled={busy}
                      onConfirm={() => handleRevoke(dev.id)}
                    />
                  </div>
                </Row>
              );
            })}
          </Card>
        )}
      </Section>
    </div>
  );
}
