// Types and helpers for two-way Design Canvas <-> Live Code sync and Pixel
// Contract Guard UI in Atlas Design Studio.

import { http } from "../../api/http";

export type SyncStateKind = "unlinked" | "synced" | "canvas_ahead" | "code_ahead" | "conflict";

export interface SyncConflict {
  file: string;
  node_id?: string;
  property?: string;
  canvas_value?: string;
  code_value?: string;
  message: string;
}

export interface SyncManifestSummary {
  design_file: string;
  page_id: string;
  framework: string;
  markup_files: string[];
  style_files?: string[];
  app_url?: string;
  entries: { node_id: string; node_name: string; markup_file: string; style_file?: string }[];
  sync_revision: number;
  last_origin: string;
}

export interface DiffRegionResult {
  name: string;
  x: number;
  y: number;
  width: number;
  height: number;
  diff_pixels: number;
  total_pixels: number;
  diff_percent: number;
  max_delta_e: number;
  passed: boolean;
}

export interface ViewportCheckResult {
  viewport: { name: string; width: number; height: number };
  passed: boolean;
  diff_percent: number;
  diff_pixels: number;
  total_pixels: number;
  aa_pixels_ignored: number;
  max_delta_e: number;
  baseline_path?: string;
  actual_path?: string;
  diff_image_path?: string;
  regions?: DiffRegionResult[];
  error?: string;
}

export interface ContractCheckReport {
  passed: boolean;
  design_file: string;
  page_id: string;
  app_url: string;
  checked_at: number;
  summary: string;
  viewports: ViewportCheckResult[];
}

export interface SyncStatusReport {
  linked: boolean;
  design_file: string;
  manifest?: SyncManifestSummary;
  state: SyncStateKind;
  conflicts?: SyncConflict[];
  contracts?: { viewport: { name: string; width: number; height: number }; approved_at: number }[];
  last_check?: ContractCheckReport;
  watcher_active: boolean;
}

export type SyncBadgeTone = "muted" | "ok" | "warn" | "danger";

export interface SyncBadge {
  tone: SyncBadgeTone;
  labelKey:
    | "design.sync.unlinked"
    | "design.sync.synced"
    | "design.sync.canvasAhead"
    | "design.sync.codeAhead"
    | "design.sync.conflict"
    | "design.sync.contractFail";
}

/** Derives the toolbar indicator tone and i18n label key from a sync status report. */
export function syncBadgeFor(status: SyncStatusReport | null): SyncBadge {
  if (!status || !status.linked) {
    return { tone: "muted", labelKey: "design.sync.unlinked" };
  }
  if (status.state === "conflict" || (status.conflicts && status.conflicts.length > 0)) {
    return { tone: "danger", labelKey: "design.sync.conflict" };
  }
  if (status.last_check && !status.last_check.passed) {
    return { tone: "danger", labelKey: "design.sync.contractFail" };
  }
  if (status.state === "canvas_ahead") {
    return { tone: "warn", labelKey: "design.sync.canvasAhead" };
  }
  if (status.state === "code_ahead") {
    return { tone: "warn", labelKey: "design.sync.codeAhead" };
  }
  return { tone: "ok", labelKey: "design.sync.synced" };
}

/** Returns only the failing regions from a viewport check result, sorted worst-first. */
export function failingRegionsOf(vp: ViewportCheckResult): DiffRegionResult[] {
  return (vp.regions ?? [])
    .filter((r) => !r.passed || r.diff_pixels > 0)
    .sort((a, b) => b.diff_percent - a.diff_percent);
}

/** Builds the workspace-scoped URL for a Pixel Contract Guard PNG artifact. */
export function syncArtifactURL(wsId: string, relPath: string): string {
  return `/api/workspaces/${encodeURIComponent(wsId)}/design/sync/artifact?path=${encodeURIComponent(relPath)}`;
}

export async function fetchSyncStatus(wsId: string, name: string): Promise<SyncStatusReport> {
  return http.get<SyncStatusReport>(`/api/workspaces/${encodeURIComponent(wsId)}/design/sync/status?name=${encodeURIComponent(name)}`);
}

export async function pushCanvasToCode(wsId: string, name: string, force = false): Promise<unknown> {
  return http.post(`/api/workspaces/${encodeURIComponent(wsId)}/design/sync/push`, { name, force });
}

export async function pullCodeToCanvas(wsId: string, name: string): Promise<unknown> {
  return http.post(`/api/workspaces/${encodeURIComponent(wsId)}/design/sync/pull`, { name });
}

export async function runContractCheck(wsId: string, name: string): Promise<ContractCheckReport> {
  return http.post<ContractCheckReport>(`/api/workspaces/${encodeURIComponent(wsId)}/design/sync/contract/check`, { name });
}
