import type { SwarmBudget, SwarmWorker } from "../api/client"

/** Compact token count: 950, 120k, 2M. Never rounds up into "1000k". */
export function formatCount(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0"
  const trim = (v: number) => v.toFixed(1).replace(/\.0$/, "")
  if (n >= 999_950) return `${trim(n / 1_000_000)}M`
  if (n >= 1_000) return `${trim(n / 1_000)}k`
  return String(Math.round(n))
}

export function formatUsd(n: number): string {
  return `$${(Number.isFinite(n) && n > 0 ? n : 0).toFixed(2)}`
}

export interface BudgetSummary {
  /** "$1.23 / $5.00", or "" when there is nothing to show. */
  usd: string
  /** Token figure without the unit: "120k / 2M" or "120k"; "" when empty. */
  tokens: string
  /** Fraction of the tightest cap used, 0..1; undefined when no cap is set. */
  ratio?: number
  level: "ok" | "warning" | "exhausted"
}

export function summarizeBudget(budget: SwarmBudget | undefined): BudgetSummary | undefined {
  if (!budget) return undefined
  const limitUsd = budget.limit_usd && budget.limit_usd > 0 ? budget.limit_usd : 0
  const limitTokens = budget.limit_tokens && budget.limit_tokens > 0 ? budget.limit_tokens : 0
  const spent = budget.spent_usd > 0 ? budget.spent_usd : 0
  const tokens = budget.tokens > 0 ? budget.tokens : 0
  const usd = limitUsd ? `${formatUsd(spent)} / ${formatUsd(limitUsd)}` : spent > 0 ? formatUsd(spent) : ""
  const tokenText = limitTokens
    ? `${formatCount(tokens)} / ${formatCount(limitTokens)}`
    : tokens > 0
      ? formatCount(tokens)
      : ""
  const ratios: number[] = []
  if (limitUsd) ratios.push(spent / limitUsd)
  if (limitTokens) ratios.push(tokens / limitTokens)
  const ratio = ratios.length ? Math.min(1, Math.max(...ratios)) : undefined
  const level = budget.exhausted ? "exhausted" : budget.warning ? "warning" : "ok"
  if (!usd && !tokenText && level === "ok") return undefined
  return { usd, tokens: tokenText, ratio, level }
}

/** Short duration: 45s, 3m, 1h5m. Empty when the start is missing/invalid or in the future. */
export function formatElapsed(start: string | undefined, end: number): string {
  if (!start) return ""
  const from = Date.parse(start)
  if (!Number.isFinite(from) || end < from) return ""
  const secs = Math.floor((end - from) / 1000)
  if (secs < 60) return `${secs}s`
  const mins = Math.floor(secs / 60)
  if (mins < 60) return `${mins}m`
  return `${Math.floor(mins / 60)}h${mins % 60}m`
}

export interface WorkerTiming {
  /** Elapsed time for a running worker, total run time for a finished one. */
  elapsed: string
  /** Time since the last model step; only set for running workers idle for a minute or more. */
  idle: string
}

export function workerTiming(worker: SwarmWorker, now: number): WorkerTiming {
  if (worker.state === "running") {
    const elapsed = formatElapsed(worker.started_at, now)
    const last = worker.last_progress ? Date.parse(worker.last_progress) : NaN
    const idle = Number.isFinite(last) && now - last >= 60_000 ? formatElapsed(worker.last_progress, now) : ""
    return { elapsed, idle: elapsed ? idle : "" }
  }
  const end = worker.finished_at ? Date.parse(worker.finished_at) : NaN
  return { elapsed: Number.isFinite(end) ? formatElapsed(worker.started_at, end) : "", idle: "" }
}
