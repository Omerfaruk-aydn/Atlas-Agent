import { describe, expect, test } from "vitest"
import type { SwarmWorker } from "../api/client"
import { formatCount, formatElapsed, formatUsd, summarizeBudget, workerTiming } from "./swarm-format"

const NOW = Date.parse("2026-01-01T12:00:00Z")

describe("swarm format", () => {
  test("formatCount compacts without rounding into 1000k", () => {
    expect(formatCount(-3)).toBe("0")
    expect(formatCount(Number.NaN)).toBe("0")
    expect(formatCount(950)).toBe("950")
    expect(formatCount(1000)).toBe("1k")
    expect(formatCount(1500)).toBe("1.5k")
    expect(formatCount(120_000)).toBe("120k")
    expect(formatCount(999_949)).toBe("999.9k")
    expect(formatCount(999_950)).toBe("1M")
    expect(formatCount(2_540_000)).toBe("2.5M")
  })

  test("formatUsd clamps invalid values", () => {
    expect(formatUsd(1.234)).toBe("$1.23")
    expect(formatUsd(-1)).toBe("$0.00")
    expect(formatUsd(Number.NaN)).toBe("$0.00")
  })

  test("summarizeBudget omits missing limits and reports the tightest cap", () => {
    expect(summarizeBudget(undefined)).toBeUndefined()
    expect(summarizeBudget({ spent_usd: 0, tokens: 0 })).toBeUndefined()

    const full = summarizeBudget({
      spent_usd: 1.23,
      limit_usd: 5,
      tokens: 120_000,
      limit_tokens: 2_000_000,
      warning: true,
    })
    expect(full).toEqual({ usd: "$1.23 / $5.00", tokens: "120k / 2M", ratio: 1.23 / 5, level: "warning" })

    const noLimits = summarizeBudget({ spent_usd: 0.5, tokens: 900 })
    expect(noLimits).toEqual({ usd: "$0.50", tokens: "900", ratio: undefined, level: "ok" })

    const tokenCapOnly = summarizeBudget({ spent_usd: 0, tokens: 3_000_000, limit_tokens: 2_000_000, exhausted: true })
    expect(tokenCapOnly?.usd).toBe("")
    expect(tokenCapOnly?.ratio).toBe(1)
    expect(tokenCapOnly?.level).toBe("exhausted")

    // Exhausted wins over warning, and an empty exhausted budget is still shown.
    expect(summarizeBudget({ spent_usd: 0, tokens: 0, warning: true, exhausted: true })?.level).toBe("exhausted")
  })

  test("formatElapsed handles invalid and future starts", () => {
    expect(formatElapsed("2026-01-01T11:59:15Z", NOW)).toBe("45s")
    expect(formatElapsed("2026-01-01T11:57:00Z", NOW)).toBe("3m")
    expect(formatElapsed("2026-01-01T10:55:00Z", NOW)).toBe("1h5m")
    expect(formatElapsed(undefined, NOW)).toBe("")
    expect(formatElapsed("garbage", NOW)).toBe("")
    expect(formatElapsed("2026-01-01T12:00:05Z", NOW)).toBe("")
  })

  test("workerTiming covers running, idle, finished and malformed workers", () => {
    const base: SwarmWorker = { id: "w", label: "w", state: "running", started_at: "2026-01-01T11:57:00Z" }
    expect(workerTiming(base, NOW)).toEqual({ elapsed: "3m", idle: "" })
    expect(workerTiming({ ...base, last_progress: "2026-01-01T11:59:30Z" }, NOW)).toEqual({ elapsed: "3m", idle: "" })
    expect(workerTiming({ ...base, last_progress: "2026-01-01T11:55:00Z" }, NOW)).toEqual({ elapsed: "3m", idle: "5m" })
    expect(workerTiming({ ...base, started_at: "x", last_progress: "2026-01-01T11:55:00Z" }, NOW)).toEqual({
      elapsed: "",
      idle: "",
    })
    const done: SwarmWorker = {
      ...base,
      state: "done",
      started_at: "2026-01-01T11:00:00Z",
      finished_at: "2026-01-01T11:12:00Z",
    }
    expect(workerTiming(done, NOW)).toEqual({ elapsed: "12m", idle: "" })
    expect(workerTiming({ ...done, finished_at: undefined }, NOW)).toEqual({ elapsed: "", idle: "" })
    expect(workerTiming({ ...done, finished_at: "bad" }, NOW)).toEqual({ elapsed: "", idle: "" })
  })
})
