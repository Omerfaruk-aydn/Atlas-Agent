import type { SwarmWorker } from "../api/types"

const KNOWN_VERDICTS = new Set(["pass", "changes_required", "blocked", "clean", "findings", "invalid"])

export type SwarmChipTone = "muted" | "info" | "success" | "warning" | "danger"

export interface SwarmWorkerChipInfo {
  kind: "verifier" | "red" | "ghost_user"
  kindKey: string
  verdict?: string
  verdictKey?: string
  persona?: string
  tone: SwarmChipTone
}

/**
 * Extracts the persona name from a ghost_user worker label such as
 * "ghost_users:novice (http://localhost:3000)". Returns "" when absent.
 */
export function parseGhostUserPersona(label: string | undefined): string {
  if (!label) return ""
  const trimmed = label.trim()
  let rest = ""
  if (trimmed.startsWith("ghost_users:")) {
    rest = trimmed.slice("ghost_users:".length)
  } else if (trimmed.startsWith("ghost_user:")) {
    rest = trimmed.slice("ghost_user:".length)
  } else {
    return ""
  }
  rest = rest.trim()
  const paren = rest.indexOf("(")
  if (paren >= 0) {
    rest = rest.slice(0, paren)
  }
  return rest.trim()
}

function verdictKeyFor(verdict: string | undefined): string | undefined {
  if (!verdict || !KNOWN_VERDICTS.has(verdict)) return undefined
  return `atlas.swarm.verdict.${verdict}`
}

/**
 * Describes the role chip for a swarm worker, or undefined for kinds that do
 * not display a chip (such as "author" or unknown future kinds).
 */
export function workerKindChip(worker: Pick<SwarmWorker, "kind" | "label" | "verdict">): SwarmWorkerChipInfo | undefined {
  switch (worker.kind) {
    case "verifier": {
      const verdict = worker.verdict || undefined
      return {
        kind: "verifier",
        kindKey: "atlas.swarm.verifier",
        verdict,
        verdictKey: verdictKeyFor(verdict),
        tone: "muted",
      }
    }
    case "red": {
      const verdict = worker.verdict || undefined
      const tone: SwarmChipTone = verdict === "clean" ? "success" : verdict === "findings" ? "warning" : "danger"
      return {
        kind: "red",
        kindKey: "atlas.swarm.red",
        verdict,
        verdictKey: verdictKeyFor(verdict),
        tone,
      }
    }
    case "ghost_user": {
      const persona = parseGhostUserPersona(worker.label) || undefined
      return {
        kind: "ghost_user",
        kindKey: "atlas.swarm.ghostUser",
        persona,
        tone: "info",
      }
    }
    default:
      return undefined
  }
}
