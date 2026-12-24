import { useCallback, useEffect, useState } from "react";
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
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [nowSec, setNowSec] = useState(() => Math.floor(Date.now() / 1000));
  const [qrDuration, setQrDuration] = useState(120);

  const refresh = useCallback(async () => {
    if (!workspaceId) return;
    try {
      const next = await getRemoteStatus(workspaceId);
      setStatus(next);
      setError(null);
      if (next.selected_lan) {
        setSelectedLan(next.selected_lan);
      } else if (!selectedLan && next.lan_addresses.length > 0) {
        setSelectedLan(next.lan_addresses[0].Address);
      }
      if (!relayUrl && next.wan_providers?.relay_url) {
        setRelayUrl(next.wan_providers.relay_url);
      }
      if (!next.running) {
        setPairing(null);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    }
  }, [workspaceId, selectedLan, relayUrl]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  // Poll while running so incoming phone pairing requests appear automatically.
  useEffect(() => {
    if (!workspaceId || !status?.running) return;
    const timer = window.setInterval(() => {
      void refresh();
    }, 2500);
    return () => window.clearInterval(timer);
  }, [workspaceId, status?.running, refresh]);

  // Live 1s countdown for the active QR code expiry bar.
  useEffect(() => {
    if (!pairing) return;
    setNowSec(Math.floor(Date.now() / 1000));
    const timer = window.setInterval(() => {
      setNowSec(Math.floor(Date.now() / 1000));
    }, 1000);
    return () => window.clearInterval(timer);
  }, [pairing]);

  if (!workspaceId) {
    return <p className="settings-note">{t("remote.noWorkspace")}</p>;
  }

  const handleStart = async () => {
    setBusy(true);
    setError(null);
    try {
      const next = await startRemote(workspaceId, {
        mode: networkMode,
        lanAddress: networkMode === "lan" ? selectedLan : undefined,
        wanProvider: networkMode === "wan" ? wanProvider : undefined,
        relayUrl: networkMode === "wan" && wanProvider === "relay" ? relayUrl.trim() : undefined,
      });
      setStatus(next);
      if (next.pairing) {
        setPairing(next.pairing);
        setQrDuration(Math.max(30, next.pairing.expires_at - Math.floor(Date.now() / 1000)));
      }
    } catch (err) {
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
    try {
      const next = await stopRemote(workspaceId);
      setStatus(next);
      setPairing(null);
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setError(msg);
      toast(msg, "danger");
    } finally {
      setBusy(false);
    }
  };

  const handleNewQR = async () => {
    setBusy(true);
    setError(null);
    try {
      const next = await pairRemote(workspaceId);
      setPairing(next);
      setQrDuration(Math.max(30, next.expires_at - Math.floor(Date.now() / 1000)));
    } catch (err) {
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
      window.setTimeout(() => setCopied(false), 1600);
      toast(t("panel.copied"));
    } catch {
      toast(t("remote.copyFailed"), "danger");
    }
  };

  const handleDecidePending = async (pendingId: string, accept: boolean) => {
    setBusy(true);
    try {
      const next = await decideRemotePending(workspaceId, pendingId, accept);
      setStatus(next);
    } catch (err) {
      toast(err instanceof Error ? err.message : String(err), "danger");
    } finally {
      setBusy(false);
    }
  };

  const handleTogglePreviews = async (deviceId: string, enabled: boolean) => {
    try {
      const next = await setRemoteDevicePreviews(workspaceId, deviceId, enabled);
      setStatus(next);
    } catch (err) {
      toast(err instanceof Error ? err.message : String(err), "danger");
    }
  };

  const handleRevoke = async (deviceId: string) => {
    setBusy(true);
    try {
      const next = await revokeRemoteDevice(workspaceId, deviceId);
      setStatus(next);
    } catch (err) {
      toast(err instanceof Error ? err.message : String(err), "danger");
    } finally {
      setBusy(false);
    }
  };

  const handleRevokeAll = async () => {
    setBusy(true);
    try {
      const next = await revokeAllRemoteDevices(workspaceId);
      setStatus(next);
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

  return (
    <div className="remote-settings">
      <div className="setting">
        <div className="setting-text">
          <div className="remote-status-head">
            <span>{t("remote.status")}</span>
            <span className="chip" data-tone={status?.running ? "success" : undefined}>
              {status?.running && <span className="remote-live-dot" aria-hidden="true" />}
              {status?.running ? t("remote.active") : t("remote.off")}
            </span>
          </div>
          <span className="setting-hint">
            {status ? modeLabel(status.mode) : "…"}
            {status?.fingerprint ? ` · ${t("remote.fingerprint")}: ${status.fingerprint.slice(0, 16)}…` : ""}
          </span>
        </div>
        <div className="setting-control remote-actions">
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
      </div>

      {!status?.running && (
        <>
          <div className="setting">
            <div className="setting-text">
              <div>{t("remote.networkMode")}</div>
              <span className="setting-hint">{t("remote.networkModeHint")}</span>
            </div>
            <div className="setting-control">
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
            </div>
          </div>

          {networkMode === "lan" && lanOptions.length > 0 && (
            <div className="setting">
              <div className="setting-text">
                <div>{t("remote.lanAddress")}</div>
                <span className="setting-hint">{t("remote.lanAddressHint")}</span>
              </div>
              <div className="setting-control">
                <Picker
                  label={t("remote.lanAddress")}
                  value={selectedLan}
                  options={lanOptions}
                  onChange={setSelectedLan}
                />
              </div>
            </div>
          )}

          {networkMode === "wan" && (
            <>
              <div className="setting">
                <div className="setting-text">
                  <div>{t("remote.wanProvider")}</div>
                  <span className="setting-hint">{wanMissingHint ?? t("remote.wanProviderHint")}</span>
                </div>
                <div className="setting-control">
                  <Picker
                    label={t("remote.wanProvider")}
                    value={wanProvider}
                    options={wanOptions}
                    onChange={(v) => setWanProvider(v as RemoteWANProvider)}
                  />
                </div>
              </div>
              {wanProvider === "relay" && (
                <div className="setting">
                  <div className="setting-text">
                    <div>{t("remote.relayUrl")}</div>
                    <span className="setting-hint">{t("remote.relayUrlHint")}</span>
                  </div>
                  <div className="setting-control">
                    <input
                      type="url"
                      className="input"
                      placeholder="https://relay.example.com"
                      value={relayUrl}
                      onChange={(e) => setRelayUrl(e.target.value)}
                    />
                  </div>
                </div>
              )}
            </>
          )}
        </>
      )}

      {error && <p className="remote-error">{error}</p>}

      {status?.running && (
        <div className="remote-qr-section">
          <div className="remote-qr-header">
            <div>
              <h3 className="settings-heading">{t("remote.qrTitle")}</h3>
              <p className="settings-note">{t("remote.qrHint")}</p>
            </div>
            <button type="button" className="button" disabled={busy} onClick={() => void handleNewQR()}>
              {t("remote.newQR")}
            </button>
          </div>

          {pairing ? (
            <div className="remote-qr-card">
              <div className="remote-qr-frame">
                <span className="remote-qr-corner tl" aria-hidden="true" />
                <span className="remote-qr-corner tr" aria-hidden="true" />
                <span className="remote-qr-corner bl" aria-hidden="true" />
                <span className="remote-qr-corner br" aria-hidden="true" />
                <img src={pairing.qr_data_url} alt={t("remote.qrAlt")} className="remote-qr-img" />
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
                  const left = Math.max(0, pairing.expires_at - nowSec);
                  const pct = Math.min(100, Math.round((left / qrDuration) * 100));
                  return (
                    <div className="remote-expiry-wrap">
                      <div className="remote-expiry-bar">
                        <div className="remote-expiry-fill" style={{ width: `${pct}%` }} />
                      </div>
                      <span className="setting-hint">
                        {t("remote.expiresAt").replace("{time}", formatCountdown(left))}
                      </span>
                    </div>
                  );
                })()}
              </div>
            </div>
          ) : (
            <p className="settings-note">{t("remote.noQR")}</p>
          )}
        </div>
      )}

      {status && status.pending.length > 0 && (
        <div className="remote-pending-section">
          <h3 className="settings-heading">{t("remote.pendingTitle")}</h3>
          {status.pending.map((p) => (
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
        </div>
      )}

      <div className="remote-devices-section">
        <div className="remote-devices-head">
          <h3 className="settings-heading">{t("remote.devicesTitle")}</h3>
          {status && status.devices.length > 1 && (
            <button type="button" className="button" disabled={busy} onClick={() => void handleRevokeAll()}>
              {t("remote.revokeAll")}
            </button>
          )}
        </div>

        {!status || status.devices.length === 0 ? (
          <p className="settings-note">{t("remote.noDevices")}</p>
        ) : (
          status.devices.map((dev) => (
            <div key={dev.id} className="setting">
              <div className="setting-text">
                <div>{dev.name || t("remote.unnamedDevice")}</div>
                <span className="setting-hint">
                  {t("remote.lastSeen").replace("{time}", formatTimestamp(dev.last_seen))}
                  {dev.user_agent ? ` · ${dev.user_agent}` : ""}
                </span>
              </div>
              <div className="setting-control remote-device-controls">
                <label className="remote-preview-toggle">
                  <span>{t("remote.previews")}</span>
                  <Switch
                    label={t("remote.previews")}
                    checked={dev.previews}
                    onChange={(v) => void handleTogglePreviews(dev.id, v)}
                  />
                </label>
                <button type="button" className="button" disabled={busy} onClick={() => void handleRevoke(dev.id)}>
                  {t("remote.revoke")}
                </button>
              </div>
            </div>
          ))
        )}
      </div>
    </div>
  );
}
