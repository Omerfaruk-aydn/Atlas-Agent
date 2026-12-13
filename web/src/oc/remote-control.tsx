import { Button } from "@atlas/ui/button"
import { Select } from "@atlas/ui/select"
import { createEffect, createSignal, For, onCleanup, Show } from "solid-js"
import { SettingsRow } from "@/settings/row"
import { api } from "../api/client"
import type { RemoteNetworkMode, RemotePairing, RemoteStatus, RemoteWANProvider } from "../api/types"
import { t as at, type MessageKey } from "../i18n"
import { currentWorkspace, workspaces } from "../state/app"
import { showToast } from "./toast"

function formatTime(unixSeconds: number): string {
  if (!unixSeconds) return "—"
  return new Date(unixSeconds * 1000).toLocaleString()
}

function formatCountdown(secondsLeft: number): string {
  const s = Math.max(0, secondsLeft)
  const mins = Math.floor(s / 60)
  const secs = s % 60
  return `${mins}:${String(secs).padStart(2, "0")}`
}

function codeDigits(code: string): string[] {
  return code.replace(/\s+/g, "").split("")
}

function modeText(mode: string): string {
  switch (mode) {
    case "lan":
      return at("remote.modeLan")
    case "local":
      return at("remote.modeLocal")
    case "relay":
      return at("remote.modeRelay")
    case "funnel":
      return at("remote.modeFunnel")
    case "tunnel":
      return at("remote.modeTunnel")
    default:
      return at("remote.modeOff")
  }
}

export function RemoteControl() {
  const store = () => currentWorkspace() ?? workspaces()[0]
  const [status, setStatus] = createSignal<RemoteStatus | undefined>(undefined)
  const [pairing, setPairing] = createSignal<RemotePairing | undefined>(undefined)
  const [networkMode, setNetworkMode] = createSignal<RemoteNetworkMode>("lan")
  const [wanProvider, setWanProvider] = createSignal<RemoteWANProvider>("auto")
  const [relayUrl, setRelayUrl] = createSignal<string>("")
  const [selectedLan, setSelectedLan] = createSignal<string>("")
  const [busy, setBusy] = createSignal(false)
  const [error, setError] = createSignal<string>("")
  const [copied, setCopied] = createSignal(false)
  const [nowSec, setNowSec] = createSignal(Math.floor(Date.now() / 1000))
  const [qrDuration, setQrDuration] = createSignal(120)

  const refresh = async () => {
    const s = store()
    if (!s) return
    try {
      const next = await api.remoteStatus(s.id)
      setStatus(next)
      setError("")
      if (next.selected_lan) {
        setSelectedLan(next.selected_lan)
      } else if (!selectedLan() && next.lan_addresses.length > 0) {
        setSelectedLan(next.lan_addresses[0].Address)
      }
      if (!relayUrl() && next.wan_providers?.relay_url) {
        setRelayUrl(next.wan_providers.relay_url)
      }
      if (!next.running) {
        setPairing(undefined)
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
  }

  createEffect(() => {
    const s = store()
    if (!s) return
    void refresh()
  })

  createEffect(() => {
    const s = store()
    const running = status()?.running
    if (!s || !running) return
    const timer = window.setInterval(() => {
      void refresh()
    }, 2500)
    onCleanup(() => window.clearInterval(timer))
  })

  createEffect(() => {
    const p = pairing()
    if (!p) return
    setNowSec(Math.floor(Date.now() / 1000))
    const timer = window.setInterval(() => {
      setNowSec(Math.floor(Date.now() / 1000))
    }, 1000)
    onCleanup(() => window.clearInterval(timer))
  })

  const start = async () => {
    const s = store()
    if (!s) return
    setBusy(true)
    setError("")
    try {
      const mode = networkMode()
      const next = await api.remoteStart(s.id, {
        mode,
        lanAddress: mode === "lan" ? selectedLan() : undefined,
        wanProvider: mode === "wan" ? wanProvider() : undefined,
        relayUrl: mode === "wan" && wanProvider() === "relay" ? relayUrl().trim() : undefined,
      })
      setStatus(next)
      setPairing(next.pairing)
      if (next.pairing) {
        setQrDuration(Math.max(30, next.pairing.expires_at - Math.floor(Date.now() / 1000)))
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err)
      setError(msg)
      showToast({ title: msg })
    } finally {
      setBusy(false)
    }
  }

  const stop = async () => {
    const s = store()
    if (!s) return
    setBusy(true)
    try {
      const next = await api.remoteStop(s.id)
      setStatus(next)
      setPairing(undefined)
    } catch (err) {
      showToast({ title: err instanceof Error ? err.message : String(err) })
    } finally {
      setBusy(false)
    }
  }

  const generateQR = async () => {
    const s = store()
    if (!s) return
    setBusy(true)
    try {
      const next = await api.remotePair(s.id)
      setPairing(next)
      setQrDuration(Math.max(30, next.expires_at - Math.floor(Date.now() / 1000)))
    } catch (err) {
      showToast({ title: err instanceof Error ? err.message : String(err) })
    } finally {
      setBusy(false)
    }
  }

  const copyLink = async (url: string) => {
    try {
      await navigator.clipboard.writeText(url)
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1600)
      showToast({ title: at("remote.copied") })
    } catch {
      showToast({ title: at("remote.copyFailed") })
    }
  }

  const decidePending = async (pid: string, accept: boolean) => {
    const s = store()
    if (!s) return
    setBusy(true)
    try {
      setStatus(await api.remoteDecidePending(s.id, pid, accept))
    } catch (err) {
      showToast({ title: err instanceof Error ? err.message : String(err) })
    } finally {
      setBusy(false)
    }
  }

  const togglePreviews = async (did: string, enabled: boolean) => {
    const s = store()
    if (!s) return
    try {
      setStatus(await api.remoteSetPreviews(s.id, did, enabled))
    } catch (err) {
      showToast({ title: err instanceof Error ? err.message : String(err) })
    }
  }

  const revokeDevice = async (did: string) => {
    const s = store()
    if (!s) return
    setBusy(true)
    try {
      setStatus(await api.remoteRevokeDevice(s.id, did))
    } catch (err) {
      showToast({ title: err instanceof Error ? err.message : String(err) })
    } finally {
      setBusy(false)
    }
  }

  const revokeAll = async () => {
    const s = store()
    if (!s) return
    setBusy(true)
    try {
      setStatus(await api.remoteRevokeAll(s.id))
    } catch (err) {
      showToast({ title: err instanceof Error ? err.message : String(err) })
    } finally {
      setBusy(false)
    }
  }

  const networkOptions = () => [
    { value: "lan" as const, label: at("remote.modeLan") },
    { value: "wan" as const, label: at("remote.modeWan") },
    { value: "local" as const, label: at("remote.modeLocal") },
  ]

  const wanOptions = (): { value: RemoteWANProvider; label: string }[] => [
    { value: "auto", label: at("remote.wanAuto") },
    {
      value: "cloudflared",
      label: status()?.wan_providers?.cloudflared ? at("remote.wanCloudflaredReady") : at("remote.wanCloudflaredMissing"),
    },
    {
      value: "tailscale",
      label: status()?.wan_providers?.tailscale ? at("remote.wanTailscaleReady") : at("remote.wanTailscaleMissing"),
    },
    { value: "relay", label: at("remote.wanRelay") },
  ]

  const wanMissingHint = () => {
    if (networkMode() !== "wan") return ""
    if (wanProvider() === "cloudflared" && !status()?.wan_providers?.cloudflared) {
      return at("remote.wanCloudflaredInstall")
    }
    if (wanProvider() === "tailscale" && !status()?.wan_providers?.tailscale) {
      return at("remote.wanTailscaleInstall")
    }
    return ""
  }

  const lanOptions = () =>
    (status()?.lan_addresses ?? []).map((a) => ({
      value: a.Address,
      label: `${a.Address} (${a.Interface})`,
    }))

  return (
    <>
      <div class="settings-tab-header">
        <div class="settings-tab-header-row">
          <div class="flex flex-col gap-1">
            <h2 class="settings-tab-title">{at("settingsNav.remote")}</h2>
            <span class="text-11-regular text-v2-text-text-muted">{at("remote.description")}</span>
          </div>
        </div>
      </div>
      <div class="settings-tab-body">
        <Show when={store()} fallback={<p class="text-14-regular text-v2-text-text-muted">{at("remote.noWorkspace")}</p>}>
          <div class="settings-section">
            <div class="settings-section-list">
              <SettingsRow
                title={at("remote.status")}
                description={
                  status()?.running
                    ? `${modeText(status()!.mode)}${status()?.fingerprint ? ` · ${at("remote.fingerprint")}: ${status()!.fingerprint!.slice(0, 16)}…` : ""}`
                    : at("remote.modeOff")
                }
              >
                <div class="flex items-center gap-2">
                  <span class="inline-flex items-center gap-1.5 rounded-full border border-v2-border-border-muted bg-v2-surface-surface-subtle px-2.5 py-0.5 text-12-regular text-v2-text-text-muted">
                    <Show when={status()?.running}>
                      <span class="h-2 w-2 rounded-full bg-emerald-500 animate-pulse" aria-hidden="true" />
                    </Show>
                    {status()?.running ? at("remote.active") : at("remote.off")}
                  </span>
                  <Show
                    when={status()?.running}
                    fallback={
                      <Button size="small" variant="submit" disabled={busy()} onClick={() => void start()}>
                        {at("remote.start")}
                      </Button>
                    }
                  >
                    <Button size="small" variant="outline" disabled={busy()} onClick={() => void stop()}>
                      {at("remote.stop")}
                    </Button>
                  </Show>
                </div>
              </SettingsRow>

              <Show when={!status()?.running}>
                <SettingsRow title={at("remote.networkMode")} description={at("remote.networkModeHint")}>
                  <Select
                    options={networkOptions()}
                    current={networkOptions().find((o) => o.value === networkMode())}
                    value={(o) => o.value}
                    label={(o) => o.label}
                    placement="bottom-end"
                    gutter={6}
                    onSelect={(o) => {
                      if (o) setNetworkMode(o.value)
                    }}
                  />
                </SettingsRow>
                <Show when={networkMode() === "lan" && lanOptions().length > 0}>
                  <SettingsRow title={at("remote.lanAddress")} description={at("remote.lanAddressHint")}>
                    <Select
                      options={lanOptions()}
                      current={lanOptions().find((o) => o.value === selectedLan())}
                      value={(o) => o.value}
                      label={(o) => o.label}
                      placement="bottom-end"
                      gutter={6}
                      onSelect={(o) => {
                        if (o) setSelectedLan(o.value)
                      }}
                    />
                  </SettingsRow>
                </Show>
                <Show when={networkMode() === "wan"}>
                  <SettingsRow
                    title={at("remote.wanProvider")}
                    description={wanMissingHint() || at("remote.wanProviderHint")}
                  >
                    <Select
                      options={wanOptions()}
                      current={wanOptions().find((o) => o.value === wanProvider())}
                      value={(o) => o.value}
                      label={(o) => o.label}
                      placement="bottom-end"
                      gutter={6}
                      onSelect={(o) => {
                        if (o) setWanProvider(o.value)
                      }}
                    />
                  </SettingsRow>
                  <Show when={wanProvider() === "relay"}>
                    <SettingsRow title={at("remote.relayUrl")} description={at("remote.relayUrlHint")}>
                      <input
                        type="url"
                        class="h-8 w-64 rounded-md border border-v2-border-border-base bg-v2-surface-surface-base px-2.5 text-13-regular text-v2-text-text-base focus:border-v2-border-border-focus focus:outline-none"
                        placeholder="https://relay.example.com"
                        value={relayUrl()}
                        onInput={(e) => setRelayUrl(e.currentTarget.value)}
                      />
                    </SettingsRow>
                  </Show>
                </Show>
              </Show>
            </div>
          </div>

          <Show when={error()}>
            <p class="text-12-regular text-v2-text-text-danger">{error()}</p>
          </Show>

          <Show when={status()?.running}>
            <div class="settings-section">
              <div class="flex items-center justify-between gap-3 mb-2">
                <div>
                  <h3 class="settings-section-title">{at("remote.qrTitle")}</h3>
                  <p class="text-12-regular text-v2-text-text-muted">{at("remote.qrHint")}</p>
                </div>
                <Button size="small" variant="outline" disabled={busy()} onClick={() => void generateQR()}>
                  {at("remote.newQR")}
                </Button>
              </div>
              <Show
                when={pairing()}
                fallback={<p class="text-13-regular text-v2-text-text-muted">{at("remote.noQR")}</p>}
              >
                {(p) => {
                  const left = () => Math.max(0, p().expires_at - nowSec())
                  const pct = () => Math.min(100, Math.round((left() / qrDuration()) * 100))
                  return (
                    <div class="flex flex-wrap items-center gap-4 rounded-lg border border-v2-border-border-muted bg-v2-surface-surface-subtle p-4">
                      <div class="relative rounded-lg bg-white p-3.5 shadow-sm shrink-0">
                        <span class="pointer-events-none absolute top-1.5 left-1.5 h-3.5 w-3.5 rounded-tl border-t-2 border-l-2 border-neutral-400" aria-hidden="true" />
                        <span class="pointer-events-none absolute top-1.5 right-1.5 h-3.5 w-3.5 rounded-tr border-t-2 border-r-2 border-neutral-400" aria-hidden="true" />
                        <span class="pointer-events-none absolute bottom-1.5 left-1.5 h-3.5 w-3.5 rounded-bl border-b-2 border-l-2 border-neutral-400" aria-hidden="true" />
                        <span class="pointer-events-none absolute bottom-1.5 right-1.5 h-3.5 w-3.5 rounded-br border-b-2 border-r-2 border-neutral-400" aria-hidden="true" />
                        <img src={p().qr_data_url} alt={at("remote.qrAlt")} class="block w-44 h-44" />
                      </div>
                      <div class="flex-1 min-w-52 flex flex-col gap-2">
                        <code class="block rounded border border-v2-border-border-muted bg-v2-background-base px-2.5 py-2 text-12-regular break-all select-all">
                          {p().url}
                        </code>
                        <div class="flex flex-wrap gap-2">
                          <Button size="small" variant="outline" onClick={() => void copyLink(p().url)}>
                            {copied() ? `✓ ${at("remote.copied")}` : at("remote.copyLink")}
                          </Button>
                          <Button size="small" variant="ghost" onClick={() => window.open(p().url, "_blank", "noopener")}>
                            {at("remote.openBrowser")}
                          </Button>
                        </div>
                        <div class="flex flex-col gap-1">
                          <div class="h-1 w-full overflow-hidden rounded-full bg-v2-surface-surface-base">
                            <div class="h-full rounded-full bg-v2-text-text-brand transition-all duration-300" style={{ width: `${pct()}%` }} />
                          </div>
                          <span class="text-12-regular text-v2-text-text-muted">
                            {at("remote.expiresAt" as MessageKey, { time: formatCountdown(left()) })}
                          </span>
                        </div>
                      </div>
                    </div>
                  )
                }}
              </Show>
            </div>
          </Show>

          <Show when={(status()?.pending.length ?? 0) > 0}>
            <div class="settings-section">
              <h3 class="settings-section-title">{at("remote.pendingTitle")}</h3>
              <div class="flex flex-col gap-2">
                <For each={status()!.pending}>
                  {(p) => (
                    <div class="flex flex-wrap items-center gap-3 rounded-lg border border-v2-border-border-strong bg-v2-surface-surface-subtle p-3">
                      <div class="flex-1 min-w-40">
                        <div class="text-14-medium">{p.name || at("remote.unnamedDevice")}</div>
                        <div class="text-12-regular text-v2-text-text-muted">
                          {[p.remote, p.user_agent].filter(Boolean).join(" · ")}
                        </div>
                      </div>
                      <div class="inline-flex items-center gap-1">
                        <For each={codeDigits(p.code)}>
                          {(digit) => (
                            <span class="inline-grid h-9 w-7 place-items-center rounded border border-v2-border-border-muted bg-v2-background-base font-mono text-16-medium">
                              {digit}
                            </span>
                          )}
                        </For>
                      </div>
                      <div class="flex gap-2">
                        <Button size="small" variant="submit" disabled={busy()} onClick={() => void decidePending(p.id, true)}>
                          {at("remote.approve")}
                        </Button>
                        <Button size="small" variant="outline" disabled={busy()} onClick={() => void decidePending(p.id, false)}>
                          {at("remote.reject")}
                        </Button>
                      </div>
                    </div>
                  )}
                </For>
              </div>
            </div>
          </Show>

          <div class="settings-section">
            <div class="flex items-center justify-between gap-2 mb-2">
              <h3 class="settings-section-title">{at("remote.devicesTitle")}</h3>
              <Show when={(status()?.devices.length ?? 0) > 1}>
                <Button size="small" variant="ghost" disabled={busy()} onClick={() => void revokeAll()}>
                  {at("remote.revokeAll")}
                </Button>
              </Show>
            </div>
            <Show
              when={(status()?.devices.length ?? 0) > 0}
              fallback={<p class="text-13-regular text-v2-text-text-muted">{at("remote.noDevices")}</p>}
            >
              <div class="settings-section-list">
                <For each={status()!.devices}>
                  {(dev) => (
                    <SettingsRow
                      title={dev.name || at("remote.unnamedDevice")}
                      description={`${at("remote.lastSeen" as MessageKey, { time: formatTime(dev.last_seen) })}${dev.user_agent ? ` · ${dev.user_agent}` : ""}`}
                    >
                      <div class="flex items-center gap-2">
                        <Button size="small" variant="ghost" onClick={() => void togglePreviews(dev.id, !dev.previews)}>
                          {dev.previews ? at("remote.previewsOn") : at("remote.previewsOff")}
                        </Button>
                        <Button size="small" variant="outline" disabled={busy()} onClick={() => void revokeDevice(dev.id)}>
                          {at("remote.revoke")}
                        </Button>
                      </div>
                    </SettingsRow>
                  )}
                </For>
              </div>
            </Show>
          </div>
        </Show>
      </div>
    </>
  )
}
