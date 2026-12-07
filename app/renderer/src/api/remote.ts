// Remote control & QR pairing endpoints on the local gateway.

import { http } from "./http";

export interface HomeNetworkAddress {
  Interface: string;
  Address: string;
}

export interface RemotePairing {
  url: string;
  qr_data_url: string;
  expires_at: number;
}

export interface RemotePendingDevice {
  id: string;
  name: string;
  code: string;
  user_agent?: string;
  remote?: string;
  expires_at: number;
}

export interface RemoteDevice {
  id: string;
  name: string;
  created_at: number;
  last_seen: number;
  previews: boolean;
  user_agent?: string;
}

export interface RemoteWANProviders {
  cloudflared: boolean;
  tailscale: boolean;
  relay_url?: string;
}

export interface RemoteStatus {
  running: boolean;
  mode: "off" | "local" | "lan" | "relay" | "funnel" | "tunnel" | string;
  urls: string[];
  fingerprint?: string;
  relay_host?: string;
  relay_connected: boolean;
  wan_provider?: "auto" | "cloudflared" | "tailscale" | "relay" | string;
  wan_providers?: RemoteWANProviders;
  lan_addresses: HomeNetworkAddress[];
  selected_lan?: string;
  pending: RemotePendingDevice[];
  devices: RemoteDevice[];
  pairing?: RemotePairing;
}

export type RemoteNetworkMode = "local" | "lan" | "wan";
export type RemoteWANProvider = "auto" | "cloudflared" | "tailscale" | "relay";

export interface RemoteStartOptions {
  mode: RemoteNetworkMode;
  lanAddress?: string;
  wanProvider?: RemoteWANProvider;
  relayUrl?: string;
}

function remoteBase(workspaceId: string): string {
  return `/api/workspaces/${encodeURIComponent(workspaceId)}/remote`;
}

export function getRemoteStatus(workspaceId: string): Promise<RemoteStatus> {
  return http.get<RemoteStatus>(remoteBase(workspaceId));
}

export function startRemote(workspaceId: string, opts: RemoteStartOptions): Promise<RemoteStatus> {
  return http.post<RemoteStatus>(`${remoteBase(workspaceId)}/start`, {
    mode: opts.mode,
    lan: opts.mode === "lan",
    ...(opts.lanAddress ? { lan_address: opts.lanAddress } : {}),
    ...(opts.mode === "wan" && opts.wanProvider ? { wan_provider: opts.wanProvider } : {}),
    ...(opts.mode === "wan" && opts.relayUrl ? { relay_url: opts.relayUrl } : {}),
  });
}

export function stopRemote(workspaceId: string): Promise<RemoteStatus> {
  return http.post<RemoteStatus>(`${remoteBase(workspaceId)}/stop`);
}

export function pairRemote(workspaceId: string): Promise<RemotePairing> {
  return http.post<RemotePairing>(`${remoteBase(workspaceId)}/pair`);
}

export function decideRemotePending(workspaceId: string, pendingId: string, accept: boolean): Promise<RemoteStatus> {
  return http.post<RemoteStatus>(`${remoteBase(workspaceId)}/pending/${encodeURIComponent(pendingId)}`, { accept });
}

export function setRemoteDevicePreviews(workspaceId: string, deviceId: string, enabled: boolean): Promise<RemoteStatus> {
  return http.post<RemoteStatus>(`${remoteBase(workspaceId)}/devices/${encodeURIComponent(deviceId)}/previews`, { enabled });
}

export function revokeRemoteDevice(workspaceId: string, deviceId: string): Promise<RemoteStatus> {
  return http.del<RemoteStatus>(`${remoteBase(workspaceId)}/devices/${encodeURIComponent(deviceId)}`);
}

export function revokeAllRemoteDevices(workspaceId: string): Promise<RemoteStatus> {
  return http.del<RemoteStatus>(`${remoteBase(workspaceId)}/devices`);
}
