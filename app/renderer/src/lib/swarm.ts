// Pure helpers for the chat /swarm command and message-board rendering.

import type { SwarmBudget, SwarmWorker } from "../api/types";

/** Compact token count: 950, 120k, 2M. Never rounds up into "1000k". */
export function formatCount(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0";
  const trim = (v: number) => v.toFixed(1).replace(/\.0$/, "");
  if (n >= 999_950) return `${trim(n / 1_000_000)}M`;
  if (n >= 1_000) return `${trim(n / 1_000)}k`;
  return String(Math.round(n));
}

export function formatUsd(n: number): string {
  return `$${(Number.isFinite(n) && n > 0 ? n : 0).toFixed(2)}`;
}

export interface BudgetSummary {
  /** "$1.23 / $5.00", or "" when there is nothing to show. */
  usd: string;
  /** Token figure without the unit: "120k / 2M" or "120k"; "" when empty. */
  tokens: string;
  /** Fraction of the tightest cap used, 0..1; undefined when no cap is set. */
  ratio?: number;
  level: "ok" | "warning" | "exhausted";
}

/** Reduces a budget to display strings, omitting missing limits. */
export function summarizeBudget(budget: SwarmBudget | undefined): BudgetSummary | undefined {
  if (!budget) return undefined;
  const limitUsd = budget.limit_usd && budget.limit_usd > 0 ? budget.limit_usd : 0;
  const limitTokens = budget.limit_tokens && budget.limit_tokens > 0 ? budget.limit_tokens : 0;
  const spent = budget.spent_usd > 0 ? budget.spent_usd : 0;
  const tokens = budget.tokens > 0 ? budget.tokens : 0;
  const usd = limitUsd ? `${formatUsd(spent)} / ${formatUsd(limitUsd)}` : spent > 0 ? formatUsd(spent) : "";
  const tokenText = limitTokens
    ? `${formatCount(tokens)} / ${formatCount(limitTokens)}`
    : tokens > 0
      ? formatCount(tokens)
      : "";
  const ratios: number[] = [];
  if (limitUsd) ratios.push(spent / limitUsd);
  if (limitTokens) ratios.push(tokens / limitTokens);
  const ratio = ratios.length ? Math.min(1, Math.max(...ratios)) : undefined;
  const level = budget.exhausted ? "exhausted" : budget.warning ? "warning" : "ok";
  if (!usd && !tokenText && level === "ok") return undefined;
  return { usd, tokens: tokenText, ratio, level };
}

/** Short duration: 45s, 3m, 1h5m. Empty when the start is missing/invalid or in the future. */
export function formatElapsed(start: string | undefined, end: number): string {
  if (!start) return "";
  const from = Date.parse(start);
  if (!Number.isFinite(from) || end < from) return "";
  const secs = Math.floor((end - from) / 1000);
  if (secs < 60) return `${secs}s`;
  const mins = Math.floor(secs / 60);
  if (mins < 60) return `${mins}m`;
  return `${Math.floor(mins / 60)}h${mins % 60}m`;
}

export interface WorkerTiming {
  /** Elapsed time for a running worker, total run time for a finished one. */
  elapsed: string;
  /** Time since the last model step; only set for running workers idle for a minute or more. */
  idle: string;
}

export function workerTiming(worker: SwarmWorker, now: number): WorkerTiming {
  if (worker.state === "running") {
    const elapsed = formatElapsed(worker.started_at, now);
    const last = worker.last_progress ? Date.parse(worker.last_progress) : NaN;
    const idle = Number.isFinite(last) && now - last >= 60_000 ? formatElapsed(worker.last_progress, now) : "";
    return { elapsed, idle: elapsed ? idle : "" };
  }
  const end = worker.finished_at ? Date.parse(worker.finished_at) : NaN;
  return { elapsed: Number.isFinite(end) ? formatElapsed(worker.started_at, end) : "", idle: "" };
}

/**
 * Extracts the persona name from a ghost_user worker label such as
 * "ghost_users:novice (http://localhost:3000)". Returns "" when absent.
 */
export function parseGhostUserPersona(label: string | undefined): string {
  if (!label) return "";
  const trimmed = label.trim();
  let rest = "";
  if (trimmed.startsWith("ghost_users:")) {
    rest = trimmed.slice("ghost_users:".length);
  } else if (trimmed.startsWith("ghost_user:")) {
    rest = trimmed.slice("ghost_user:".length);
  } else {
    return "";
  }
  rest = rest.trim();
  const paren = rest.indexOf("(");
  if (paren >= 0) {
    rest = rest.slice(0, paren);
  }
  return rest.trim();
}

export interface WorkerKindChip {
  kind: "verifier" | "red" | "ghost_user";
  verdict?: string;
  persona?: string;
}

/**
 * Describes the role chip for a swarm worker, or undefined for kinds that do
 * not display a chip (such as "author" or unknown future kinds).
 */
export function workerKindChip(worker: Pick<SwarmWorker, "kind" | "label" | "verdict">): WorkerKindChip | undefined {
  switch (worker.kind) {
    case "verifier":
      return { kind: "verifier", verdict: worker.verdict || undefined };
    case "red":
      return { kind: "red", verdict: worker.verdict || undefined };
    case "ghost_user":
      return { kind: "ghost_user", persona: parseGhostUserPersona(worker.label) || undefined };
    default:
      return undefined;
  }
}

export type SwarmCommand =
  | { kind: "open" }
  | { kind: "stop" }
  | { kind: "start"; task: string };

const STOP_WORDS = new Set(["stop", "off", "clear"]);

/**
 * Parses a composer prompt as a `/swarm` command.
 * Returns null if the prompt is not a `/swarm` command.
 */
export function parseSwarmCommand(input: string): SwarmCommand | null {
  const trimmed = input.trim();
  const match = /^\/swarm(?:\s+([\s\S]*))?$/i.exec(trimmed);
  if (!match) return null;
  const arg = (match[1] ?? "").trim();
  if (!arg) return { kind: "open" };
  if (STOP_WORDS.has(arg.toLowerCase())) return { kind: "stop" };
  return { kind: "start", task: arg };
}

export interface TextSegment {
  text: string;
  mention?: boolean;
}

/**
 * Splits a board message into plain text and `@mention` segments so mentions
 * can be highlighted without losing surrounding punctuation.
 */
export function splitMentions(text: string): TextSegment[] {
  if (!text) return [];
  const out: TextSegment[] = [];
  const re = /(^|[^\w])(@[A-Za-z0-9_-]+)/g;
  let last = 0;
  let m: RegExpExecArray | null;
  while ((m = re.exec(text)) !== null) {
    const prefix = m[1];
    const mention = m[2];
    const mentionStart = m.index + prefix.length;
    if (mentionStart > last) {
      out.push({ text: text.slice(last, mentionStart) });
    }
    out.push({ text: mention, mention: true });
    last = mentionStart + mention.length;
  }
  if (last < text.length) {
    out.push({ text: text.slice(last) });
  }
  return out;
}
