// What fills the context window, measured against what the provider reported.
// The total is exact; the breakdown is estimated from the messages in the
// current (post-summary) conversation. Whatever the messages do not explain is
// the system prompt, tool definitions, rules, skills and MCP tools the model is
// sent with every turn, shown as the System bucket.

import type { Message, Part } from "../api/types";
import { baseName } from "./format";
import { t, type Key } from "./i18n";
import { category as toolCategory, toolArg } from "./tools";

export type ContextCategory =
  | "compaction"
  | "shell"
  | "agents"
  | "codemode"
  | "files"
  | "media"
  | "chat"
  | "reasoning"
  | "notices"
  | "skills"
  | "cm_catalog"
  | "mcp"
  | "agents_local"
  | "agents_global"
  | "baseline"
  | "unattributed";

export const SESSION_CATEGORIES: ContextCategory[] = ["compaction", "shell", "agents", "codemode", "files", "media", "chat", "reasoning", "notices"];
export const SETUP_CATEGORIES: ContextCategory[] = ["skills", "cm_catalog", "mcp", "agents_local", "agents_global", "baseline"];

export const CONTEXT_CATEGORIES: Record<ContextCategory, { label: Key; short: Key }> = {
  compaction: { label: "category.checkpoint", short: "category.checkpoint" },
  shell: { label: "category.shell", short: "category.shell" },
  agents: { label: "category.subagents", short: "category.subagents" },
  codemode: { label: "category.codeMode", short: "category.codeMode" },
  files: { label: "category.files", short: "category.files" },
  media: { label: "category.images", short: "category.images" },
  chat: { label: "category.messages", short: "category.messages" },
  reasoning: { label: "category.thinking", short: "category.thinking" },
  notices: { label: "category.notices", short: "category.notices" },
  skills: { label: "category.skills", short: "category.skills" },
  cm_catalog: { label: "category.toolCatalog", short: "category.toolCatalogShort" },
  mcp: { label: "category.mcp", short: "category.mcpShort" },
  agents_local: { label: "category.agentsLocal", short: "category.agentsLocalShort" },
  agents_global: { label: "category.agentsGlobal", short: "category.agentsGlobalShort" },
  baseline: { label: "category.system", short: "category.system" },
  unattributed: { label: "category.unattributed", short: "category.unattributed" },
};

export type ContextItemRefKind = "part" | "summary" | "system" | "wire";

export interface ContextItemRef {
  kind?: ContextItemRefKind;
  messageID?: string;
  partIndex?: number;
  partID?: string;
  toolName?: string;
  source?: string;
  /** Position in the captured wire inventory (kind "wire"). */
  wireMessageIndex?: number;
  wirePartIndex?: number;
}

export interface ContextItemMedia {
  mime: string;
  bytes: number;
  width?: number;
  height?: number;
}

export interface ContextItem {
  id: string;
  cat: ContextCategory;
  label: string;
  labelKey?: Key;
  labelCount?: number;
  tokens: number;
  chars: number;
  inTok?: number;
  outTok?: number;
  ref?: ContextItemRef | null;
  media?: ContextItemMedia;
  /** Wire order across all buckets; system overhead sorts before messages. */
  order: number;
}

export interface ContextBucket {
  id: ContextCategory;
  estTok: number;
  displayTok: number;
  shareUsed: number;
  count: number;
  inTok?: number;
  outTok?: number;
  items: ContextItem[];
}

export interface ContextStep {
  index: number;
  prompt: number;
  delta: number;
  input: number;
  cacheRead: number;
  cacheWrite: number;
  cachePct: number;
  primaryCat: ContextCategory;
  label: string;
  modelSwitched: boolean;
  afterCompaction: boolean;
  items: { cat: ContextCategory; tokens: number }[];
}

export interface ContextMedia {
  count: number;
  bytes: number;
  sampleDims: string[];
  mimes: string[];
}

export type ContextReconcile =
  | { kind: "no_request" }
  | { kind: "under"; residualTok: number; residualPct: number }
  | { kind: "tolerance"; overPct: number; scale: number }
  | { kind: "drift"; overPct: number; scale: number }
  | { kind: "mismatch"; overPct: number };

export interface ContextRawItem {
  idx: number;
  id: string;
  slot: "system" | "tools" | "messages";
  wire: string;
  role: string;
  cat: ContextCategory;
  label: string;
  tokens: number;
  chars: number;
  offsetTok: number;
  ref?: ContextItemRef | null;
  item: ContextItem;
}

export interface ContextWirePart {
  kind: "text" | "reasoning" | "tool_call" | "tool_result" | "media" | string;
  text?: string;
  tokens: number;
  chars?: number;
  tool_name?: string;
  tool_call_id?: string;
  is_error?: boolean;
  media_type?: string;
  media_bytes?: number;
  data?: string;
  truncated?: boolean;
}

export interface ContextWireMessage {
  role: string;
  parts: ContextWirePart[];
}

export interface ContextWirePayload {
  session_id?: string;
  model?: string;
  step?: number;
  captured_at?: number;
  truncated?: boolean;
  system?: { role?: string; text: string }[];
  tools?: { name: string; description?: string; input_schema?: unknown; bytes?: number; estimated_tokens?: number }[];
  /** Messages exactly as sent in the last request, after condensation and masking. */
  messages?: ContextWireMessage[];
  /** Estimated tokens of each tool part actually sent after masking. */
  tool_call_tokens?: Record<string, number>;
  tool_result_tokens?: Record<string, number>;
}

function wireTokenOverride(tokens: Record<string, number> | undefined, id: string): number | null {
  if (!tokens || !id) return null;
  const value = tokens[id];
  return typeof value === "number" && Number.isFinite(value) && value > 0 ? Math.round(value) : null;
}

export interface ContextCacheInput {
  lastInput: number;
  lastRead: number;
  lastWrite: number;
  sessionInput: number;
  sessionRead: number;
  sessionWrite: number;
  misses: number;
  stepCount?: number;
}

export interface ContextSnapshotInput {
  sid: string;
  messages: Message[];
  used: number;
  limit: number;
  estimated?: boolean;
  cache?: ContextCacheInput | null;
  wire?: ContextWirePayload | null;
}

export interface ContextSnapshot {
  sid: string;
  source: "session" | "empty";
  measured: number;
  /** Message-derived estimate before the residual system bucket is added. */
  baseEstTok: number;
  /** Bucket sum including the residual system bucket. */
  estTotal: number;
  limit: number | null;
  compactionTrigger: number | null;
  usagePct: number | null;
  estPct: number | null;
  overflow: boolean;
  compacted: boolean;
  estimated: boolean;
  hasCache: boolean;
  cacheRead: number;
  cachePct: number;
  sessCachePct: number;
  sessCachePctText: string;
  sessCacheRead: number;
  sessCacheIn: number;
  sessCacheWrite: number;
  cacheMissCount: number;
  cacheStepCount: number;
  reconcile: ContextReconcile;
  scale: number;
  unattributedTok: number;
  buckets: ContextBucket[];
  steps: ContextStep[];
  media: ContextMedia;
  rawItems: ContextRawItem[];
  /** Raw system messages and tool definitions captured from the last request. */
  wire?: ContextWirePayload | null;
}

// ---------------------------------------------------------------------------
// Legacy helpers used by the composer popover and tested by unit tests.
// ---------------------------------------------------------------------------

export type ContextPart = "system" | "summary" | "user" | "assistant" | "tools";

export interface ContextShare {
  part: ContextPart;
  tokens: number;
}

const CHARS_PER_TOKEN = 4;
const IMAGE_TOKENS = 1200;

export const estimateTokens = (text: string): number => (text.length > 0 ? Math.max(1, Math.ceil(text.length / CHARS_PER_TOKEN)) : 0);

function tally(m: Message, totals: Record<ContextPart, number>) {
  const own: ContextPart = m.is_summary_message ? "summary" : m.role === "user" ? "user" : "assistant";
  for (const p of m.parts) {
    switch (p.type) {
      case "text":
        totals[own] += estimateTokens(p.data.text);
        break;
      case "reasoning":
        totals[own] += estimateTokens(p.data.thinking);
        break;
      case "tool_call":
        totals.tools += estimateTokens(p.data.input);
        break;
      case "tool_result":
        totals.tools += estimateTokens(p.data.content);
        break;
      case "shell_command":
        totals.tools += estimateTokens(p.data.command + p.data.output);
        break;
      case "binary":
      case "image_url":
        totals[own] += IMAGE_TOKENS;
        break;
    }
  }
}

/** How worried the meter should look about a share of the window. */
export type ContextLevel = "calm" | "filling" | "high" | "critical";

export function contextLevel(share: number): ContextLevel {
  if (share >= 0.92) return "critical";
  if (share >= 0.8) return "high";
  if (share >= 0.5) return "filling";
  return "calm";
}

/** Whole percent, or "<1%" while something is still used. */
export function formatShare(share: number): string {
  if (share > 0 && share < 0.01) return "<1%";
  return `${Math.round(share * 100)}%`;
}

/** One category's part of the used window, for the legend. */
export function formatPartShare(tokens: number, used: number): string {
  if (used <= 0 || tokens <= 0) return "0%";
  const share = tokens / used;
  if (share < 0.001) return "<0.1%";
  if (share >= 0.9995) return "100%";
  if (share < 0.1) return `${(share * 100).toFixed(1)}%`;
  if (Math.round(share * 100) >= 100) return `${(share * 100).toFixed(1)}%`;
  return `${Math.round(share * 100)}%`;
}

/** Tokens still free in the window. */
export function remainingTokens(windowSize: number, used: number): number {
  return Math.max(0, windowSize - used);
}

/** Shares of `used` tokens in a fixed order, with empty ones left out. */
export function contextShares(messages: Message[], used: number): ContextShare[] {
  const lastSummary = messages.findLastIndex((m) => m.is_summary_message);
  const totals: Record<ContextPart, number> = { system: 0, summary: 0, user: 0, assistant: 0, tools: 0 };
  for (const m of messages.slice(Math.max(0, lastSummary))) tally(m, totals);

  const counted = totals.summary + totals.user + totals.assistant + totals.tools;
  // Estimates can overshoot the real total; the shares still have to add up.
  const scale = counted > used ? used / counted : 1;
  const shares: ContextShare[] = (["summary", "user", "assistant", "tools"] as const).map((part) => ({ part, tokens: Math.round(totals[part] * scale) }));
  const rest = used - shares.reduce((sum, s) => sum + s.tokens, 0);
  return [{ part: "system" as const, tokens: Math.max(0, rest) }, ...shares].filter((s) => s.tokens > 0);
}

// ---------------------------------------------------------------------------
// Formatting and labels.
// ---------------------------------------------------------------------------

/** Compact token counts in the style of the context panel: 1.2M / 212k / 540. */
export function fmtTok(n: number): string {
  const abs = Math.abs(n || 0);
  const sign = n < 0 ? "-" : "";
  if (abs >= 1_000_000) {
    const v = abs / 1_000_000;
    if (v >= 10 || Math.abs(v - Math.round(v)) < 0.004) return `${sign}${Math.round(v)}M`;
    if (v < 2 && Math.abs(v * 10 - Math.round(v * 10)) >= 0.08) return `${sign}${v.toFixed(2)}M`;
    return `${sign}${v.toFixed(1)}M`;
  }
  if (abs >= 10_000) return `${sign}${Math.round(abs / 1000)}k`;
  if (abs >= 1000) return `${sign}${(abs / 1000).toFixed(1)}k`;
  return `${sign}${Math.round(abs)}`;
}

export function fmtBytes(b: number): string {
  if (b >= 1024 * 1024) return `${(b / (1024 * 1024)).toFixed(1)} MB`;
  if (b >= 1024) return `${Math.round(b / 1024)} KB`;
  return `${Math.round(b || 0)} B`;
}

export function fmtPct(ratio: number): string {
  const p = (ratio || 0) * 100;
  if (p <= 0) return "0%";
  if (p < 0.1) return "<0.1%";
  return p < 1 ? `${p.toFixed(1)}%` : `${Math.round(p)}%`;
}

export function fill(template: string, params: Record<string, string | number>): string {
  return template.replace(/\{(\w+)\}/g, (_, key: string) => String(params[key] ?? ""));
}

export function itemLabel(item: Pick<ContextItem, "label" | "labelKey" | "labelCount">): string {
  if (item.labelKey) {
    const text = t(item.labelKey);
    return item.labelCount != null ? fill(text, { count: item.labelCount }) : text;
  }
  return item.label || t("context.item.untitled");
}

export function bucketLabel(bucket: ContextBucket, media: ContextMedia): string {
  if (bucket.id === "agents_global") return bucket.count > 1 ? fill(t("category.agentsGlobalCount"), { count: bucket.count }) : t("category.agentsGlobal");
  if (bucket.id === "agents_local") return bucket.count > 1 ? fill(t("category.agentsLocalCount"), { count: bucket.count }) : t("category.agentsLocal");
  if (bucket.id === "media") {
    let hasNonImage = media.mimes.some((m) => /^(application\/pdf|pdf|audio|video)/i.test(m));
    if (!hasNonImage) hasNonImage = bucket.items.some((it) => /\.(pdf|mp3|wav|m4a|ogg|flac|mp4|webm|mov)$/i.test(it.label));
    return t(hasNonImage ? "category.media" : "category.images");
  }
  return t(CONTEXT_CATEGORIES[bucket.id].label);
}

export function categoryShort(cat: ContextCategory): string {
  return t(CONTEXT_CATEGORIES[cat].short);
}

export function categoryLabel(cat: ContextCategory): string {
  return t(CONTEXT_CATEGORIES[cat].label);
}

// ---------------------------------------------------------------------------
// Snapshot analysis.
// ---------------------------------------------------------------------------

const CATEGORY_ORDER: ContextCategory[] = [
  "compaction",
  "shell",
  "agents",
  "codemode",
  "files",
  "media",
  "chat",
  "reasoning",
  "notices",
  "skills",
  "cm_catalog",
  "mcp",
  "agents_local",
  "agents_global",
  "baseline",
  "unattributed",
];

function contextCatForTool(name: string): ContextCategory {
  const cat = toolCategory(name);
  switch (cat) {
    case "read":
    case "edit":
    case "write":
    case "search":
    case "list":
    case "lsp":
      return "files";
    case "shell":
    case "test":
      return "shell";
    case "agent":
      return "agents";
    default:
      return "codemode";
  }
}

function preview(text: string, max = 56): string {
  const s = text.replace(/\s+/g, " ").trim();
  if (!s) return "";
  return s.length <= max ? s : `${s.slice(0, max - 1)}…`;
}

/** Condensed step records are user messages the harness wrote in place of old steps. */
function isCondensedText(text: string | undefined): boolean {
  return (text ?? "").trimStart().startsWith("<condensed_steps");
}

function mimeOfDataUrl(url: string): string {
  const match = /^data:([^;,]+)/i.exec(url);
  return match?.[1]?.toLowerCase() ?? "";
}

function bytesOfDataUrl(url: string): number {
  if (!url.startsWith("data:")) return 0;
  const at = url.indexOf(",");
  if (at < 0) return 0;
  return Math.round((url.length - at - 1) * 0.75);
}

/** Single authoritative reconciliation from measured provider prompt vs unscaled estimate. */
export function computeReconcile(measured: number, estTotal: number): { reconcile: ContextReconcile; scale: number; unattributedTok: number } {
  if (measured <= 0) return { reconcile: { kind: "no_request" }, scale: 1, unattributedTok: 0 };
  if (estTotal <= measured) {
    const residualTok = measured - estTotal;
    return { reconcile: { kind: "under", residualTok, residualPct: Math.round((residualTok / measured) * 100) }, scale: 1, unattributedTok: residualTok };
  }
  const over = (estTotal - measured) / measured;
  const overPct = Math.max(1, Math.round(over * 100));
  if (over <= 0.05) return { reconcile: { kind: "tolerance", overPct, scale: measured / estTotal }, scale: measured / estTotal, unattributedTok: 0 };
  if (over <= 0.15) return { reconcile: { kind: "drift", overPct, scale: measured / estTotal }, scale: measured / estTotal, unattributedTok: 0 };
  return { reconcile: { kind: "mismatch", overPct }, scale: 0, unattributedTok: 0 };
}

interface DraftBucket {
  id: ContextCategory;
  estTok: number;
  count: number;
  inTok: number;
  outTok: number;
  items: ContextItem[];
}

function resolveLimit(limit: number): number | null {
  return Number.isFinite(limit) && limit > 0 ? Math.round(limit) : null;
}

export interface WireEntry {
  id: string;
  source: string;
  slot: "system" | "tools";
  label: string;
  text: string;
  weight: number;
  wire: string;
}

function buildWireEntries(wire: ContextWirePayload | null): WireEntry[] {
  if (!wire) return [];
  const entries: WireEntry[] = [];
  const system = wire.system ?? [];
  for (let i = 0; i < system.length; i++) {
    const text = system[i]?.text ?? "";
    if (!text) continue;
    entries.push({
      id: `wire:system:${i}`,
      source: `system:${i}`,
      slot: "system",
      label: i === 0 ? t("context.item.systemPrompt") : preview(text, 52),
      text,
      weight: Math.max(1, text.length),
      wire: `system[${i}]`,
    });
  }
  const tools = wire.tools ?? [];
  for (let i = 0; i < tools.length; i++) {
    const tool = tools[i];
    if (!tool) continue;
    const text = JSON.stringify({ name: tool.name, description: tool.description ?? "", input_schema: tool.input_schema ?? {} }, null, 2);
    entries.push({
      id: `wire:tool:${i}`,
      source: `tool:${i}`,
      slot: "tools",
      label: tool.name || "tool",
      text,
      weight: Math.max(1, tool.bytes ?? text.length),
      wire: `tools[${i}]`,
    });
  }
  return entries;
}

function distributeWireTokens(weights: number[], total: number): number[] {
  const n = weights.length;
  if (n === 0) return [];
  if (total <= 0) return weights.map(() => 0);
  if (total < n) return weights.map((_, i) => (i < total ? 1 : 0));
  const remaining = total - n;
  const sum = weights.reduce((acc, w) => acc + Math.max(1, w), 0);
  const raw = weights.map((w) => remaining * (Math.max(1, w) / sum));
  const out = raw.map((v) => 1 + Math.floor(v));
  let left = total - out.reduce((acc, v) => acc + v, 0);
  const order = raw.map((v, i) => ({ i, frac: v - Math.floor(v) })).sort((a, b) => b.frac - a.frac);
  for (let k = 0; left > 0 && order.length > 0; k++, left--) out[order[k % order.length]!.i]! += 1;
  return out;
}

export function buildContextSnapshot(input: ContextSnapshotInput): ContextSnapshot {
  const { sid } = input;
  const wire = input.wire ?? null;
  const wireEntries = buildWireEntries(wire);
  const messages = input.messages ?? [];
  const measured = Math.max(0, Math.round(Number.isFinite(input.used) ? input.used : 0));
  const limit = resolveLimit(input.limit);
  const lastSummary = messages.findLastIndex((m) => m.is_summary_message);
  const wireMessages = Array.isArray(wire?.messages) ? wire.messages : [];
  const hasWireInventory = wireMessages.length > 0;
  const compacted = lastSummary >= 0 || wireMessages.some((m) => m.parts.some((p) => p.kind === "text" && isCondensedText(p.text)));
  const included = messages.slice(Math.max(0, lastSummary));

  const callInfo = new Map<string, { name: string; arg: string }>();
  for (const m of included) {
    for (const p of m.parts) {
      if (p.type === "tool_call") callInfo.set(p.data.id, { name: p.data.name, arg: toolArg(p.data) });
    }
  }

  const drafts = new Map<ContextCategory, DraftBucket>();
  const ensureBucket = (id: ContextCategory): DraftBucket => {
    let bucket = drafts.get(id);
    if (!bucket) {
      bucket = { id, estTok: 0, count: 0, inTok: 0, outTok: 0, items: [] };
      drafts.set(id, bucket);
    }
    return bucket;
  };

  let order = 0;
  let mediaCount = 0;
  let mediaBytes = 0;
  const mediaMimes: string[] = [];
  const mediaDims: string[] = [];

  const addItem = (cat: ContextCategory, item: Omit<ContextItem, "cat" | "order"> & { order?: number }): ContextItem | null => {
    const tokens = Math.round(item.tokens);
    if (!(tokens > 0)) return null;
    const resolved: ContextItem = { ...item, cat, tokens, order: item.order ?? order++ };
    const bucket = ensureBucket(cat);
    bucket.estTok += tokens;
    bucket.count += 1;
    bucket.inTok += resolved.inTok ?? 0;
    bucket.outTok += resolved.outTok ?? 0;
    bucket.items.push(resolved);
    if (cat === "media" && resolved.media) {
      mediaCount += 1;
      mediaBytes += Math.max(0, resolved.media.bytes || 0);
      if (resolved.media.mime && !mediaMimes.includes(resolved.media.mime)) mediaMimes.push(resolved.media.mime);
      if (resolved.media.width && resolved.media.height) {
        const dim = `${resolved.media.width}x${resolved.media.height}`;
        if (!mediaDims.includes(dim)) mediaDims.push(dim);
      }
    }
    return resolved;
  };

  const addMedia = (catM: Message, pi: number, mime: string, data: string, label: string, extraId = "") => {
    if (!mime) return;
    const normalized = mime.toLowerCase();
    const bytes = data.startsWith("data:") ? bytesOfDataUrl(data) : Math.round(data.length * 0.75);
    const isImage = normalized.startsWith("image/");
    const ref: ContextItemRef = { kind: "part", messageID: catM.id, partIndex: pi };
    addItem("media", {
      id: `${catM.id}:${pi}${extraId}`,
      label,
      labelKey: label ? undefined : isImage ? "context.item.image" : "context.item.attachment",
      tokens: IMAGE_TOKENS,
      chars: data.length,
      ref,
      media: { mime: normalized, bytes },
    });
  };

  if (hasWireInventory) {
    // Price the request as it was actually sent: condensed records, masked
    // tool output and filtered reasoning replace the stored history. Full
    // persisted history would overstate the context by hundreds of percent
    // in long sessions even though it is not what the provider received.
    const wireCalls = new Map<string, { name: string; arg: string }>();
    for (const m of wireMessages) {
      for (const p of m.parts) {
        if (p.kind !== "tool_call" || !p.tool_call_id) continue;
        const name = p.tool_name || "tool";
        wireCalls.set(p.tool_call_id, { name, arg: toolArg({ id: p.tool_call_id, name, input: p.text ?? "" }) });
      }
    }
    for (let mi = 0; mi < wireMessages.length; mi++) {
      const m = wireMessages[mi]!;
      for (let pi = 0; pi < m.parts.length; pi++) {
        const p = m.parts[pi]!;
        const tokens = Math.round(Number(p.tokens) || 0);
        if (!(tokens > 0)) continue;
        const ref: ContextItemRef = { kind: "wire", wireMessageIndex: mi, wirePartIndex: pi };
        switch (p.kind) {
          case "text": {
            const text = p.text ?? "";
            const condensed = isCondensedText(text);
            const cat: ContextCategory = condensed ? "compaction" : m.role === "system" || m.role === "tool" ? "baseline" : "chat";
            addItem(cat, {
              id: `wire:${mi}:${pi}`,
              labelKey: condensed ? "context.item.condensedSteps" : undefined,
              label: condensed ? "" : preview(text) || t("context.item.message"),
              tokens,
              chars: p.chars ?? text.length,
              ref,
            });
            break;
          }
          case "reasoning":
            addItem("reasoning", {
              id: `wire:${mi}:${pi}`,
              labelKey: "context.item.thinking",
              label: "",
              tokens,
              chars: p.chars ?? (p.text ?? "").length,
              ref,
            });
            break;
          case "tool_call": {
            const name = p.tool_name || "tool";
            const info = p.tool_call_id ? wireCalls.get(p.tool_call_id) : undefined;
            const arg = info?.arg || "";
            addItem(contextCatForTool(name), {
              id: `wire:${mi}:${pi}`,
              label: `${name}${arg ? ` · ${arg}` : ""}`,
              tokens,
              chars: p.chars ?? (p.text ?? "").length,
              inTok: tokens,
              ref: { ...ref, toolName: name, partID: p.tool_call_id },
            });
            break;
          }
          case "tool_result": {
            const callId = p.tool_call_id ?? "";
            const info = callId ? wireCalls.get(callId) : undefined;
            const name = p.tool_name || info?.name || "tool";
            const arg = info?.arg || preview(p.text ?? "", 40);
            addItem(contextCatForTool(name), {
              id: `wire:${mi}:${pi}`,
              label: `${name}${arg ? ` · ${arg}` : ""}`,
              tokens,
              chars: p.chars ?? (p.text ?? "").length,
              outTok: tokens,
              ref: { ...ref, toolName: name, partID: callId },
            });
            break;
          }
          case "media": {
            const mime = (p.media_type || "application/octet-stream").toLowerCase();
            const bytes = Math.max(0, Number(p.media_bytes) || 0);
            const path = p.text ? baseName(p.text) : "";
            const isImage = mime.startsWith("image/");
            addItem("media", {
              id: `wire:${mi}:${pi}`,
              label: path || mime,
              labelKey: path ? undefined : isImage ? "context.item.image" : "context.item.attachment",
              tokens,
              chars: p.chars ?? p.text?.length ?? 0,
              ref,
              media: { mime, bytes },
            });
            break;
          }
        }
      }
    }
    const wireTools = wire?.tools ?? [];
    for (let ti = 0; ti < wireTools.length; ti++) {
      const tool = wireTools[ti];
      if (!tool) continue;
      const text = JSON.stringify({ name: tool.name, description: tool.description ?? "", input_schema: tool.input_schema ?? {} });
      const tokens = tool.estimated_tokens && tool.estimated_tokens > 0 ? Math.round(tool.estimated_tokens) : estimateTokens(text);
      addItem("baseline", {
        id: `wire:tool:${ti}`,
        label: tool.name || "tool",
        tokens,
        chars: tool.bytes ?? text.length,
        ref: { kind: "system", source: `tool:${ti}` },
      });
    }
  } else
  for (const m of included) {
    for (let pi = 0; pi < m.parts.length; pi++) {
      const p: Part = m.parts[pi]!;
      const ref: ContextItemRef = { kind: m.is_summary_message ? "summary" : "part", messageID: m.id, partIndex: pi };
      switch (p.type) {
        case "text": {
          const text = p.data.text ?? "";
          const tokens = estimateTokens(text);
          if (!tokens) break;
          const cat: ContextCategory = m.is_summary_message ? "compaction" : m.role === "system" ? "baseline" : "chat";
          addItem(cat, {
            id: `${m.id}:${pi}`,
            labelKey: m.is_summary_message ? "context.item.summary" : undefined,
            label: m.is_summary_message ? "" : preview(text) || t("context.item.message"),
            tokens,
            chars: text.length,
            ref,
          });
          break;
        }
        case "reasoning": {
          const text = p.data.thinking ?? "";
          const tokens = estimateTokens(text);
          if (!tokens) break;
          addItem("reasoning", { id: `${m.id}:${pi}`, labelKey: "context.item.thinking", label: "", tokens, chars: text.length, ref });
          break;
        }
        case "tool_call": {
          const text = p.data.input ?? "";
          // The persisted call can contain the full file body that masking
          // replaced in the last request; prefer the sent token count.
          const tokens = wireTokenOverride(wire?.tool_call_tokens, p.data.id) ?? estimateTokens(text) + estimateTokens(p.data.name);
          if (!tokens) break;
          const cat = contextCatForTool(p.data.name);
          const arg = toolArg(p.data);
          addItem(cat, {
            id: `${m.id}:${pi}`,
            label: `${p.data.name}${arg ? ` · ${arg}` : ""}`,
            tokens,
            chars: text.length,
            inTok: tokens,
            ref: { ...ref, toolName: p.data.name, partID: p.data.id },
          });
          break;
        }
        case "tool_result": {
          const content = p.data.content ?? "";
          const metadata = p.data.metadata ?? "";
          // Old results are masked in the request while history keeps the
          // full text. The wire payload carries the sent tokens by call id.
          const tokens = wireTokenOverride(wire?.tool_result_tokens, p.data.tool_call_id) ?? estimateTokens(content) + estimateTokens(metadata);
          const info = callInfo.get(p.data.tool_call_id);
          const name = p.data.name || info?.name || "tool";
          if (tokens > 0) {
            const cat = contextCatForTool(name);
            const arg = info?.arg || preview(content, 40);
            addItem(cat, {
              id: `${m.id}:${pi}`,
              label: `${name}${arg ? ` · ${arg}` : ""}`,
              tokens,
              chars: content.length,
              outTok: tokens,
              ref: { ...ref, toolName: name, partID: p.data.tool_call_id },
            });
          }
          if (p.data.data && p.data.mime_type) addMedia(m, pi, p.data.mime_type, p.data.data, name, ":media");
          break;
        }
        case "shell_command": {
          const cmd = p.data.command ?? "";
          const out = p.data.output ?? "";
          const inTok = estimateTokens(cmd);
          const outTok = estimateTokens(out);
          if (inTok + outTok <= 0) break;
          addItem("shell", {
            id: `${m.id}:${pi}`,
            label: `$ ${preview(cmd, 48)}`,
            tokens: inTok + outTok,
            chars: cmd.length + out.length,
            inTok,
            outTok,
            ref,
          });
          break;
        }
        case "image_url": {
          const url = p.data.url ?? "";
          const mime = mimeOfDataUrl(url) || "image/*";
          addItem("media", {
            id: `${m.id}:${pi}`,
            labelKey: "context.item.image",
            label: "",
            tokens: IMAGE_TOKENS,
            chars: url.length,
            ref,
            media: { mime, bytes: bytesOfDataUrl(url) },
          });
          break;
        }
        case "binary": {
          const data = p.data.Data ?? "";
          const mime = (p.data.MIMEType || "application/octet-stream").toLowerCase();
          const bytes = Math.round(data.length * 0.75);
          const path = p.data.Path ? baseName(p.data.Path) : "";
          const isImage = mime.startsWith("image/");
          addItem("media", {
            id: `${m.id}:${pi}`,
            label: path || mime,
            labelKey: path ? undefined : isImage ? "context.item.image" : "context.item.attachment",
            tokens: IMAGE_TOKENS,
            chars: data.length,
            ref,
            media: { mime, bytes },
          });
          break;
        }
        case "finish":
          break;
      }
    }
  }

  let baseEstTok = 0;
  for (const bucket of drafts.values()) baseEstTok += bucket.estTok;
  const { reconcile, scale } = computeReconcile(measured, baseEstTok);
  const suppressed = reconcile.kind === "mismatch";
  let baselineAdded = 0;

  if (reconcile.kind === "under" && reconcile.residualTok > 0) {
    baselineAdded = reconcile.residualTok;
    const bucket = ensureBucket("baseline");
    const item: ContextItem = {
      id: "system-overhead",
      cat: "baseline",
      labelKey: "context.item.systemOverhead",
      label: "",
      tokens: baselineAdded,
      chars: 0,
      ref: { kind: "system", source: "system" },
      order: -1,
    };
    bucket.estTok += baselineAdded;
    bucket.count += 1;
    bucket.items.push(item);
  }

  const usedDenom = measured > 0 ? measured : Math.max(1, baseEstTok);
  const activeScale = reconcile.kind === "tolerance" || reconcile.kind === "drift" ? scale : 1;
  const buckets: ContextBucket[] = [];
  for (const id of CATEGORY_ORDER) {
    const draft = drafts.get(id);
    if (!draft || draft.estTok <= 0) continue;
    const displayTok = suppressed ? 0 : measured > 0 ? Math.round(draft.estTok * activeScale) : draft.estTok;
    const shareUsed = (measured > 0 && !suppressed ? displayTok : draft.estTok) / usedDenom;
    draft.items.sort((a, b) => b.tokens - a.tokens || a.order - b.order);
    buckets.push({
      id: draft.id,
      estTok: draft.estTok,
      displayTok,
      shareUsed,
      count: draft.count,
      ...(draft.inTok > 0 ? { inTok: draft.inTok } : {}),
      ...(draft.outTok > 0 ? { outTok: draft.outTok } : {}),
      items: draft.items,
    });
  }
  buckets.sort((a, b) => b.estTok - a.estTok);

  // Per-message token totals by category, for the temporal strip.
  const messageIdIndex = new Map<string, number>();
  included.forEach((m, i) => messageIdIndex.set(m.id, i));
  const stats = new Map<number, { tokens: number; cats: Map<ContextCategory, number> }>();
  for (const bucket of buckets) {
    if (bucket.id === "baseline") continue;
    for (const item of bucket.items) {
      let idx: number | undefined;
      if (hasWireInventory) {
        if (item.ref?.kind === "wire") idx = item.ref.wireMessageIndex;
      } else if (item.ref?.messageID) {
        idx = messageIdIndex.get(item.ref.messageID);
      }
      if (idx == null) continue;
      let entry = stats.get(idx);
      if (!entry) {
        entry = { tokens: 0, cats: new Map() };
        stats.set(idx, entry);
      }
      const tokenCount = measured > 0 && !suppressed ? Math.round(item.tokens * activeScale) : item.tokens;
      entry.tokens += tokenCount;
      entry.cats.set(bucket.id, (entry.cats.get(bucket.id) ?? 0) + tokenCount);
    }
  }

  const steps: ContextStep[] = [];
  let cumulative = 0;
  let pendingDelta = 0;
  let pendingCats = new Map<ContextCategory, number>();
  let previousModel = "";
  let afterCompaction = false;

  const flushStep = (model: string, switched: boolean) => {
    const items = [...pendingCats.entries()].map(([cat, tokens]) => ({ cat, tokens }));
    let primaryCat: ContextCategory = "chat";
    let best = -1;
    for (const entry of items) {
      if (entry.tokens > best) {
        best = entry.tokens;
        primaryCat = entry.cat;
      }
    }
    steps.push({
      index: steps.length + 1,
      prompt: baselineAdded + cumulative,
      delta: pendingDelta,
      input: baselineAdded + cumulative,
      cacheRead: 0,
      cacheWrite: 0,
      cachePct: 0,
      primaryCat,
      label: model,
      modelSwitched: switched,
      afterCompaction,
      items,
    });
    pendingDelta = 0;
    pendingCats = new Map();
    afterCompaction = false;
  };

  if (hasWireInventory) {
    for (let mi = 0; mi < wireMessages.length; mi++) {
      const m = wireMessages[mi]!;
      const entry = stats.get(mi);
      cumulative += entry?.tokens ?? 0;
      pendingDelta += entry?.tokens ?? 0;
      if (entry) for (const [cat, tokens] of entry.cats) pendingCats.set(cat, (pendingCats.get(cat) ?? 0) + tokens);
      if (m.parts.some((p) => p.kind === "text" && isCondensedText(p.text))) afterCompaction = true;
      if (m.role === "assistant") {
        const label = wire?.model || previousModel;
        flushStep(label, false);
        if (label) previousModel = label;
      }
    }
  } else {
    for (let mi = 0; mi < included.length; mi++) {
      const m = included[mi]!;
      const entry = stats.get(mi);
      cumulative += entry?.tokens ?? 0;
      pendingDelta += entry?.tokens ?? 0;
      if (entry) for (const [cat, tokens] of entry.cats) pendingCats.set(cat, (pendingCats.get(cat) ?? 0) + tokens);
      if (m.is_summary_message) afterCompaction = true;
      if (m.role === "assistant") {
        const switched = previousModel !== "" && m.model !== "" && m.model !== previousModel;
        flushStep(m.model || previousModel, switched);
        if (m.model) previousModel = m.model;
      }
    }
  }
  if (steps.length === 0 && cumulative > 0) {
    const totalCats = new Map<ContextCategory, number>();
    for (const entry of stats.values()) for (const [cat, tokens] of entry.cats) totalCats.set(cat, (totalCats.get(cat) ?? 0) + tokens);
    pendingCats = totalCats;
    pendingDelta = cumulative;
    flushStep(previousModel, false);
  }

  // Cache summary, when the host provides provider cache counters.
  const cache = input.cache ?? null;
  const cacheSteps = cache ? cache.stepCount ?? steps.length : 0;
  const hasCache = !!cache && (cache.stepCount ?? 0) > 0 && (cache.sessionRead > 0 || cache.lastRead > 0 || cache.sessionWrite > 0 || cache.sessionInput > 0);
  const lastRead = cache?.lastRead ?? 0;
  const lastInput = cache?.lastInput ?? 0;
  const lastWrite = cache?.lastWrite ?? 0;
  const lastDenom = lastInput + lastRead + lastWrite;
  const cachePct = lastDenom > 0 ? Math.round((lastRead / lastDenom) * 100) : measured > 0 ? Math.round((lastRead / measured) * 100) : 0;
  const sessDenom = (cache?.sessionInput ?? 0) + (cache?.sessionRead ?? 0) + (cache?.sessionWrite ?? 0);
  const sessRatio = sessDenom > 0 ? ((cache?.sessionRead ?? 0) / sessDenom) * 100 : cachePct;

  const media: ContextMedia = {
    count: mediaCount,
    bytes: mediaBytes,
    sampleDims: mediaDims.slice(0, 4),
    mimes: mediaMimes.slice(0, 4),
  };

  const rawItems: ContextRawItem[] = [];
  const byOrder = buckets.flatMap((b) => b.items).sort((a, b) => a.order - b.order);
  let offsetTok = 0;
  let expandedWire = false;
  for (const item of byOrder) {
    if (!hasWireInventory && !expandedWire && wireEntries.length > 0 && item.id === "system-overhead" && item.tokens > 0) {
      const allocated = distributeWireTokens(
        wireEntries.map((entry) => entry.weight),
        item.tokens,
      );
      for (let wi = 0; wi < wireEntries.length; wi++) {
        const entry = wireEntries[wi]!;
        const tokens = allocated[wi] ?? 0;
        const wireItem: ContextItem = {
          ...item,
          id: entry.id,
          label: entry.label,
          labelKey: undefined,
          tokens,
          chars: entry.text.length,
          ref: { kind: "system", source: entry.source },
        };
        rawItems.push({
          idx: rawItems.length,
          id: entry.id,
          slot: entry.slot,
          wire: entry.wire,
          role: "system",
          cat: item.cat,
          label: entry.label,
          tokens,
          chars: entry.text.length,
          offsetTok,
          ref: wireItem.ref,
          item: wireItem,
        });
        offsetTok += tokens;
      }
      expandedWire = true;
      continue;
    }
    const wireRef = item.ref?.kind === "wire" ? item.ref : null;
    const wireMessage = wireRef?.wireMessageIndex != null ? wireMessages[wireRef.wireMessageIndex] : undefined;
    const toolSchema = item.ref?.kind === "system" && (item.ref.source ?? "").startsWith("tool:");
    const slot: ContextRawItem["slot"] = toolSchema
      ? "tools"
      : item.ref?.kind === "system" || wireMessage?.role === "system"
        ? "system"
        : "messages";
    const rawWire = toolSchema
      ? `tools[${(item.ref?.source ?? "").slice("tool:".length)}]`
      : wireRef && wireRef.wireMessageIndex != null && wireRef.wirePartIndex != null
        ? `messages[${wireRef.wireMessageIndex}].parts[${wireRef.wirePartIndex}]`
        : item.ref?.kind === "system"
          ? "system[0]"
          : wireOf(item, included);
    const raw: ContextRawItem = {
      idx: rawItems.length,
      id: item.id,
      slot,
      wire: rawWire,
      role: wireMessage ? wireMessage.role : item.ref?.kind === "system" ? "system" : roleOf(item, included),
      cat: item.cat,
      label: itemLabel(item),
      tokens: item.tokens,
      chars: item.chars,
      offsetTok,
      ref: item.ref,
      item,
    };
    offsetTok += item.tokens;
    rawItems.push(raw);
  }

  const compactionTrigger = limit ? Math.max(1, limit - Math.max(16000, Math.round(limit * 0.15))) : null;
  const estTotal = baseEstTok + baselineAdded;
  const estimated = !!input.estimated || (measured <= 0 && estTotal > 0);

  return {
    sid,
    source: "session",
    measured,
    baseEstTok,
    estTotal,
    limit,
    compactionTrigger,
    usagePct: limit && measured > 0 ? Math.round((measured / limit) * 100) : null,
    estPct: limit && measured <= 0 && estTotal > 0 ? Math.round((estTotal / limit) * 100) : null,
    overflow: limit != null && measured > limit,
    compacted,
    estimated,
    hasCache,
    cacheRead: lastRead,
    cachePct,
    sessCachePct: Math.round(sessRatio),
    sessCachePctText: `${sessRatio.toFixed(2)}%`,
    sessCacheRead: cache?.sessionRead ?? 0,
    sessCacheIn: cache?.sessionInput ?? 0,
    sessCacheWrite: cache?.sessionWrite ?? 0,
    cacheMissCount: cache?.misses ?? 0,
    cacheStepCount: hasCache ? cacheSteps : 0,
    reconcile,
    scale: activeScale,
    unattributedTok: 0,
    buckets,
    steps,
    media,
    rawItems,
    wire,
  };
}

function wireOf(item: ContextItem, included: Message[]): string {
  const ref = item.ref;
  if (!ref?.messageID) return "";
  const mi = included.findIndex((m) => m.id === ref.messageID);
  if (mi < 0) return "";
  return ref.partIndex != null ? `messages[${mi}].parts[${ref.partIndex}]` : `messages[${mi}]`;
}

function roleOf(item: ContextItem, included: Message[]): string {
  const ref = item.ref;
  if (!ref?.messageID) return "system";
  const message = included.find((m) => m.id === ref.messageID);
  if (!message) return "user";
  return message.is_summary_message ? "system" : message.role;
}

/** Snapshot for an empty or not-yet-loaded session. */
export function emptyContextSnapshot(sid: string, limit: number): ContextSnapshot {
  const snap = buildContextSnapshot({ sid, messages: [], used: 0, limit });
  return { ...snap, source: "empty" };
}

// ---------------------------------------------------------------------------
// Squarified treemap layout (Bruls-Huizing-van Wijk), canonical 480x96.
// ---------------------------------------------------------------------------

export interface TreemapInput {
  id: string;
  value: number;
}

export interface TreemapLeaf<T extends TreemapInput> {
  item: T;
  rx: number;
  ry: number;
  rw: number;
  rh: number;
}

export function layoutTreemap<T extends TreemapInput>(items: T[], w0 = 480, h0 = 96): TreemapLeaf<T>[] {
  const list = items.filter((it) => it.value > 0).sort((a, b) => b.value - a.value);
  const total = list.reduce((acc, it) => acc + it.value, 0);
  if (list.length === 0 || total <= 0 || w0 <= 0 || h0 <= 0) return [];

  function worstAspect(row: T[], rowSum: number, side: number, remSum: number, remArea: number): number {
    if (rowSum <= 0 || side <= 0 || remSum <= 0 || remArea <= 0) return Infinity;
    const thickness = ((rowSum / remSum) * remArea) / side;
    if (thickness <= 0) return Infinity;
    let worst = 0;
    for (const it of row) {
      const len = ((it.value / remSum) * remArea) / thickness;
      const ratio = len > thickness ? len / thickness : thickness / Math.max(0.0001, len);
      if (ratio > worst) worst = ratio;
    }
    return worst;
  }

  const leaves: TreemapLeaf<T>[] = [];
  let x = 0;
  let y = 0;
  let w = w0;
  let h = h0;
  let remSum = total;
  let idx = 0;
  while (idx < list.length) {
    const horiz = w >= h;
    const side = horiz ? h : w;
    const remArea = w * h;
    const row: T[] = [list[idx]!];
    let rowSum = list[idx]!.value;
    idx += 1;
    while (idx < list.length) {
      const cand = list[idx]!;
      const currentWorst = worstAspect(row, rowSum, side, remSum, remArea);
      row.push(cand);
      if (worstAspect(row, rowSum + cand.value, side, remSum, remArea) <= currentWorst) {
        rowSum += cand.value;
        idx += 1;
      } else {
        row.pop();
        break;
      }
    }
    if (remSum < rowSum) remSum = rowSum;
    const frac = remSum > 0 ? Math.max(0, Math.min(1, rowSum / remSum)) : 0;
    if (horiz) {
      const stripW = w * frac;
      let cy = y;
      for (const it of row) {
        const share = it.value / rowSum;
        const ih = h * share;
        leaves.push({ item: it, rx: x / w0, ry: cy / h0, rw: stripW / w0, rh: ih / h0 });
        cy += ih;
      }
      x += stripW;
      w = Math.max(0, w - stripW);
    } else {
      const stripH = h * frac;
      let cx = x;
      for (const it of row) {
        const share = it.value / rowSum;
        const iw = w * share;
        leaves.push({ item: it, rx: cx / w0, ry: y / h0, rw: iw / w0, rh: stripH / h0 });
        cx += iw;
      }
      y += stripH;
      h = Math.max(0, h - stripH);
    }
    remSum -= rowSum;
  }
  return leaves;
}

// ---------------------------------------------------------------------------
// Derived helpers for the panel.
// ---------------------------------------------------------------------------

export interface ContextDerived {
  smallSet: Set<ContextCategory>;
  activeTok: number;
  isEst: boolean;
  denom: number;
  suppressed: boolean;
  useDisp: boolean;
  railSegs: { cat: ContextCategory; value: number }[];
  railRemFree: number;
  hasNotch: boolean;
  notchRatio: number;
  sessionBuckets: ContextBucket[];
  setupBuckets: ContextBucket[];
  sessionSum: number;
  setupSum: number;
  hasOtherRow: boolean;
  hasMediaRow: boolean;
  hasUnattrTile: boolean;
  showCache: boolean;
  cacheLow: boolean;
}

export function deriveContext(snap: ContextSnapshot): ContextDerived {
  const smallSet = new Set<ContextCategory>();
  const denom = Math.max(1, snap.measured > 0 ? snap.measured : snap.estTotal);
  for (const b of snap.buckets) {
    if (b.displayTok > 0 && b.displayTok / denom < 0.018) smallSet.add(b.id);
  }
  const activeTok = snap.measured > 0 ? snap.measured : snap.estTotal;
  const isEst = !(snap.measured > 0) && snap.estTotal > 0;
  const suppressed = snap.reconcile.kind === "mismatch";
  const useDisp = snap.measured > 0 && !suppressed;
  const railDenom = snap.limit && snap.limit > 0 ? Math.max(snap.limit, activeTok) : Math.max(1, activeTok);
  const safeD = Math.max(1, railDenom);

  const railSegs: { cat: ContextCategory; value: number }[] = [];
  let shownSum = 0;
  const sessionBuckets: ContextBucket[] = [];
  const setupBuckets: ContextBucket[] = [];
  let sessionSum = 0;
  let setupSum = 0;
  let hasMediaBucket = false;
  for (const b of snap.buckets) {
    if (b.id === "media" && b.estTok > 0) hasMediaBucket = true;
    if (b.displayTok > 0 && b.displayTok / safeD >= 0.0025) {
      railSegs.push({ cat: b.id, value: b.displayTok });
      shownSum += b.displayTok;
    }
    const tok = useDisp ? b.displayTok : b.estTok;
    if (SESSION_CATEGORIES.includes(b.id)) {
      sessionBuckets.push(b);
      sessionSum += tok;
    }
    if (SETUP_CATEGORIES.includes(b.id)) {
      setupBuckets.push(b);
      setupSum += tok;
    }
  }
  if (snap.unattributedTok > 0 && snap.unattributedTok / safeD >= 0.0025) {
    railSegs.push({ cat: "unattributed", value: snap.unattributedTok });
    shownSum += snap.unattributedTok;
  }
  const railRemFree = Math.max(0, safeD - shownSum);
  const hasNotch = !!(snap.compactionTrigger && snap.compactionTrigger > 0 && snap.compactionTrigger < safeD);
  const notchRatio = hasNotch && snap.compactionTrigger ? snap.compactionTrigger / safeD : 0;
  const hasOtherRow = snap.reconcile.kind === "under" && snap.unattributedTok >= Math.max(400, denom * 0.015);
  const hasMediaRow = snap.media.count > 0 && !hasMediaBucket;
  const hasUnattrTile = snap.unattributedTok > 0 && snap.unattributedTok / denom >= 0.015;
  const showCache = snap.hasCache && snap.measured > 0;
  const cacheLow = snap.hasCache && snap.cacheStepCount >= 3 && snap.sessCachePct < 50;
  return {
    smallSet,
    activeTok,
    isEst,
    denom,
    suppressed,
    useDisp,
    railSegs,
    railRemFree,
    hasNotch,
    notchRatio,
    sessionBuckets,
    setupBuckets,
    sessionSum,
    setupSum,
    hasOtherRow,
    hasMediaRow,
    hasUnattrTile,
    showCache,
    cacheLow,
  };
}

export const SMALL_KEY = "__small";
export type ContextFocus = ContextCategory | typeof SMALL_KEY | "unattributed" | null;

export function focusMatches(focus: ContextFocus, cat: ContextCategory, smallSet: Set<ContextCategory>): boolean {
  if (!focus) return false;
  if (focus === SMALL_KEY) return smallSet.has(cat);
  return focus === cat;
}

// ---------------------------------------------------------------------------
// Raw item text resolution and export.
// ---------------------------------------------------------------------------

export interface ContextToolSection {
  kind: "input" | "output" | "error";
  label: string;
  text: string;
  tokens: number;
}

export interface ContextToolView {
  inp: string;
  out: string;
  err: string;
  inTok: number;
  outTok: number;
  errTok: number;
  outFrac: number;
  errFrac: number;
}

export interface ContextPartMediaPreview {
  name: string;
  mime: string;
  bytes: number;
  dataUrl?: string;
  nonImage?: boolean;
  modality?: "pdf" | "audio" | "video" | "binary";
}

export interface ResolvedContextPart {
  text: string;
  meta: string;
  sections?: ContextToolSection[];
  images?: ContextPartMediaPreview[];
}

const MAX_RAW_TEXT = 120_000;

function truncateRaw(text: string): string {
  return text.length > MAX_RAW_TEXT ? `${text.slice(0, MAX_RAW_TEXT)}\n\n[truncated]` : text;
}

function prettyJson(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}

function findPart(messages: Message[], ref: ContextItemRef): { message: Message; part: Part } | null {
  if (!ref.messageID) return null;
  const message = messages.find((m) => m.id === ref.messageID);
  if (!message) return null;
  if (ref.partIndex == null) return { message, part: message.parts[0] ?? ({ type: "text", data: { text: "" } } as Part) };
  const part = message.parts[ref.partIndex];
  return part ? { message, part } : null;
}

function mediaPreviewOf(mime: string, data: string, name: string): ContextPartMediaPreview {
  const normalized = (mime || "application/octet-stream").toLowerCase();
  const bytes = data.startsWith("data:") ? bytesOfDataUrl(data) : Math.round(data.length * 0.75);
  if (normalized.startsWith("image/")) {
    const dataUrl = data.startsWith("data:") ? data : `data:${normalized};base64,${data}`;
    return { name, mime: normalized, bytes, dataUrl };
  }
  const modality: ContextPartMediaPreview["modality"] = normalized === "application/pdf" || normalized === "pdf" ? "pdf" : normalized.startsWith("audio/") ? "audio" : normalized.startsWith("video/") ? "video" : "binary";
  return { name, mime: normalized, bytes, nonImage: true, modality };
}

function toolInfoFor(messages: Message[], ref: ContextItemRef): { sections: ContextToolSection[]; images: ContextPartMediaPreview[] } | null {
  if (!ref.messageID) return null;
  let call: Extract<Part, { type: "tool_call" }> | null = null;
  let result: Extract<Part, { type: "tool_result" }> | null = null;
  const target = findPart(messages, ref);
  if (!target) return null;
  if (target.part.type === "tool_call") {
    call = target.part;
    const callId = call.data.id;
    for (const m of messages) {
      for (const p of m.parts) {
        if (p.type === "tool_result" && p.data.tool_call_id === callId) {
          result = p;
          break;
        }
      }
      if (result) break;
    }
  } else if (target.part.type === "tool_result") {
    result = target.part;
    const callId = result.data.tool_call_id;
    for (const m of messages) {
      for (const p of m.parts) {
        if (p.type === "tool_call" && p.data.id === callId) {
          call = p;
          break;
        }
      }
      if (call) break;
    }
  }
  if (!call && !result) return null;
  const inputRaw = call ? prettyJson(call.data.input) : "";
  const outputRaw = result ? result.data.content || "" : "";
  const errorRaw = result && result.data.is_error ? result.data.metadata || outputRaw : "";
  const sections: ContextToolSection[] = [
    { kind: "input", label: "Input", text: truncateRaw(inputRaw), tokens: estimateTokens(inputRaw) },
    { kind: "output", label: "Output", text: truncateRaw(outputRaw), tokens: estimateTokens(outputRaw) },
  ];
  if (errorRaw) sections.push({ kind: "error", label: "Error", text: truncateRaw(errorRaw), tokens: estimateTokens(errorRaw) });
  const images: ContextPartMediaPreview[] = [];
  if (result?.data.data && result.data.mime_type) images.push(mediaPreviewOf(result.data.mime_type, result.data.data, result.data.name || ref.toolName || "media"));
  return { sections, images };
}

export function toolViewOf(sections: ContextToolSection[] | undefined): ContextToolView | null {
  if (!sections || sections.length === 0) return null;
  const input = sections.find((s) => s.kind === "input");
  const output = sections.find((s) => s.kind === "output");
  const error = sections.find((s) => s.kind === "error");
  const lines = (s: string) => (s ? s.split("\n").length + Math.floor(s.length / 72) : 1);
  const lIn = lines(input?.text ?? "");
  const lOut = lines(output?.text ?? "");
  const lErr = error ? lines(error.text) : 0;
  const total = Math.max(1, lIn + lOut + lErr);
  return {
    inp: input?.text ?? "",
    out: output?.text ?? "",
    err: error?.text ?? "",
    inTok: input?.tokens ?? 0,
    outTok: output?.tokens ?? 0,
    errTok: error?.tokens ?? 0,
    outFrac: lIn / total,
    errFrac: (lIn + lOut) / total,
  };
}

function wireText(part: ContextWirePart): string {
  const text = part.text ?? "";
  return truncateRaw(part.truncated ? `${text}\n\n[truncated]` : text);
}

function wireToolInfo(wireMessages: ContextWireMessage[], callId: string): { sections: ContextToolSection[]; images: ContextPartMediaPreview[] } | null {
  let callPart: ContextWirePart | undefined;
  let resultPart: ContextWirePart | undefined;
  for (const m of wireMessages) {
    for (const p of m.parts) {
      if (p.kind === "tool_call" && p.tool_call_id === callId) callPart = p;
      else if (p.kind === "tool_result" && p.tool_call_id === callId) resultPart = p;
    }
  }
  if (!callPart && !resultPart) return null;
  const inputRaw = callPart ? prettyJson(callPart.text ?? "") : "";
  const outputRaw = resultPart?.text ?? "";
  const errorRaw = resultPart?.is_error ? outputRaw : "";
  const sections: ContextToolSection[] = [
    { kind: "input", label: "Input", text: truncateRaw(inputRaw), tokens: estimateTokens(inputRaw) },
    { kind: "output", label: "Output", text: truncateRaw(outputRaw), tokens: estimateTokens(outputRaw) },
  ];
  if (errorRaw) sections.push({ kind: "error", label: "Error", text: truncateRaw(errorRaw), tokens: estimateTokens(errorRaw) });
  const images: ContextPartMediaPreview[] = [];
  if (resultPart?.data && resultPart.media_type) {
    images.push(mediaPreviewOf(resultPart.media_type, resultPart.data, callPart?.tool_name || "media"));
  }
  return { sections, images };
}

/** Resolves the reader pane for a raw item from loaded messages and captured wire data. */
export function resolveContextPart(raw: ContextRawItem, messages: Message[], wire?: ContextWirePayload | null): ResolvedContextPart {
  const item = raw.item;
  const ref = item.ref ?? null;
  if (!ref) return { text: "", meta: "" };
  if (ref.kind === "wire" && wire?.messages && ref.wireMessageIndex != null && ref.wirePartIndex != null) {
    const message = wire.messages[ref.wireMessageIndex];
    const part = message?.parts[ref.wirePartIndex];
    if (!part) return { text: "", meta: "" };
    switch (part.kind) {
      case "text":
        return {
          text: wireText(part),
          meta: message.role === "system" ? t("category.system") : message.role === "user" ? t("context.raw.userMessage") : t("context.raw.assistantMessage"),
        };
      case "reasoning":
        return { text: wireText(part), meta: t("context.item.thinking") };
      case "tool_call":
      case "tool_result": {
        const callId = part.tool_call_id ?? ref.partID ?? "";
        const info = callId ? wireToolInfo(wire.messages, callId) : null;
        if (info) {
          const text = info.sections.map((s) => `── ${s.label.toUpperCase()} ──\n${s.text}`).join("\n\n");
          return { text, meta: part.tool_name || ref.toolName || "tool", sections: info.sections, images: info.images.length ? info.images : undefined };
        }
        if (part.kind === "tool_call") {
          const input = prettyJson(part.text ?? "");
          return {
            text: truncateRaw(input),
            meta: part.tool_name || "tool",
            sections: [
              { kind: "input", label: "Input", text: truncateRaw(input), tokens: estimateTokens(input) },
              { kind: "output", label: "Output", text: "", tokens: 0 },
            ],
          };
        }
        return { text: wireText(part), meta: part.tool_name || "tool" };
      }
      case "media": {
        const mime = (part.media_type || "application/octet-stream").toLowerCase();
        const bytes = Math.max(0, Number(part.media_bytes) || 0);
        const name = part.text || mime;
        const images = part.data ? [mediaPreviewOf(mime, part.data, name)] : undefined;
        return { text: truncateRaw(`[${mime} · ${fmtBytes(bytes)}]`), meta: name, images };
      }
      default:
        return { text: wireText(part), meta: part.kind };
    }
  }
  if (ref.kind === "system") {
    const source = ref.source ?? "";
    const systemMatch = /^system:(\d+)$/.exec(source);
    if (wire && systemMatch) {
      const index = Number(systemMatch[1]);
      const part = wire.system?.[index];
      if (part) return { text: truncateRaw(part.text ?? ""), meta: `system[${index}]${wire.truncated ? " · truncated" : ""}` };
    }
    const toolMatch = /^tool:(\d+)$/.exec(source);
    if (wire && toolMatch) {
      const index = Number(toolMatch[1]);
      const tool = wire.tools?.[index];
      if (tool) {
        const text = JSON.stringify({ name: tool.name, description: tool.description ?? "", input_schema: tool.input_schema ?? {} }, null, 2);
        return { text: truncateRaw(text), meta: `${tool.name}${wire.truncated ? " · truncated" : ""}` };
      }
    }
    return { text: t("context.raw.systemOverhead"), meta: t("context.raw.estimated") };
  }
  const target = findPart(messages, ref);
  if (!target) return { text: "", meta: "", images: undefined };
  const { message, part } = target;
  switch (part.type) {
    case "text":
      return {
        text: truncateRaw(part.data.text ?? ""),
        meta: message.is_summary_message ? t("context.item.summary") : message.role === "user" ? t("context.raw.userMessage") : t("context.raw.assistantMessage"),
      };
    case "reasoning":
      return { text: truncateRaw(part.data.thinking ?? ""), meta: t("context.item.thinking") };
    case "tool_call":
    case "tool_result": {
      const tool = toolInfoFor(messages, ref);
      if (tool) {
        const text = tool.sections.map((s) => `── ${s.label.toUpperCase()} ──\n${s.text}`).join("\n\n");
        return { text, meta: ref.toolName || "tool", sections: tool.sections, images: tool.images.length ? tool.images : undefined };
      }
      const text = part.type === "tool_call" ? prettyJson(part.data.input ?? "") : part.data.content ?? "";
      return { text: truncateRaw(text), meta: part.data.name || ref.toolName || "tool" };
    }
    case "shell_command":
      return {
        text: truncateRaw(`$ ${part.data.command ?? ""}${part.data.output ? `\n\n${part.data.output}` : ""}`),
        meta: t("category.shell"),
      };
    case "image_url": {
      const url = part.data.url ?? "";
      const mime = mimeOfDataUrl(url) || "image/*";
      const preview = mediaPreviewOf(mime, url, t("context.item.image"));
      return { text: `[${mime} · ${fmtBytes(preview.bytes)}]`, meta: t("context.item.image"), images: [preview] };
    }
    case "binary": {
      const mime = part.data.MIMEType || "application/octet-stream";
      const name = part.data.Path ? baseName(part.data.Path) : mime;
      return { text: truncateRaw(`[${mime} · ${fmtBytes(Math.round((part.data.Data?.length ?? 0) * 0.75))}]`), meta: name, images: [mediaPreviewOf(mime, part.data.Data ?? "", name)] };
    }
    case "continuation":
      return { text: truncateRaw(`${part.data.kind}${part.data.reason ? ` · ${part.data.reason}` : ""}`), meta: t("gate.title") };
    case "finish":
      return { text: truncateRaw(JSON.stringify(part.data, null, 2)), meta: "finish" };
  }
}

export function contextExportJSON(snap: ContextSnapshot, session?: { id: string; title?: string; model?: string } | null): string {
  const report = {
    version: 1,
    generated_at: new Date().toISOString(),
    session: { id: snap.sid, title: session?.title ?? "", model: session?.model ?? "" },
    limit: snap.limit,
    measured: snap.measured,
    estimated_total: snap.estTotal,
    usage_percent: snap.usagePct,
    estimated_percent: snap.estPct,
    compacted: snap.compacted,
    compaction_trigger: snap.compactionTrigger,
    reconcile: snap.reconcile,
    cache: snap.hasCache
      ? {
          pct: snap.cachePct,
          session_pct: snap.sessCachePct,
          read: snap.sessCacheRead,
          input: snap.sessCacheIn,
          write: snap.sessCacheWrite,
          misses: snap.cacheMissCount,
          requests: snap.cacheStepCount,
        }
      : null,
    media: snap.media,
    buckets: snap.buckets.map((b) => ({
      id: b.id,
      tokens: b.estTok,
      display_tokens: b.displayTok,
      share: b.shareUsed,
      count: b.count,
      items: b.items.map((it) => ({
        id: it.id,
        label: itemLabel(it),
        tokens: it.tokens,
        chars: it.chars,
      })),
    })),
    steps: snap.steps.map((s) => ({
      index: s.index,
      prompt: s.prompt,
      delta: s.delta,
      cache_read: s.cacheRead,
      primary: s.primaryCat,
      label: s.label,
      model_switched: s.modelSwitched,
      after_compaction: s.afterCompaction,
    })),
  };
  return JSON.stringify(report, null, 2);
}
