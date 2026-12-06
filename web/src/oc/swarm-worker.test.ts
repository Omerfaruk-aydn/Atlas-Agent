import { describe, expect, test } from "vitest"
import { parseGhostUserPersona, workerKindChip } from "./swarm-worker"

describe("swarm worker kind helpers", () => {
  test("parseGhostUserPersona extracts persona from ghost_users labels", () => {
    expect(parseGhostUserPersona("ghost_users:novice (http://localhost:3000)")).toBe("novice")
    expect(parseGhostUserPersona("ghost_users:keyboard_only (https://example.com/app)")).toBe("keyboard_only")
    expect(parseGhostUserPersona("ghost_users:screen_reader (http://127.0.0.1:8080)")).toBe("screen_reader")
    expect(parseGhostUserPersona("ghost_users:mobile")).toBe("mobile")
    expect(parseGhostUserPersona("  ghost_users:impatient (http://localhost:5173)  ")).toBe("impatient")
    expect(parseGhostUserPersona("ghost_user:adversarial (http://localhost:3000)")).toBe("adversarial")
    expect(parseGhostUserPersona("ghost_users:custom(http://localhost:3000)")).toBe("custom")
    expect(parseGhostUserPersona("ghost_users: (http://localhost:3000)")).toBe("")
    expect(parseGhostUserPersona("ghost_users:")).toBe("")
    expect(parseGhostUserPersona("regular-worker")).toBe("")
    expect(parseGhostUserPersona(undefined)).toBe("")
  })

  test("workerKindChip maps verifier, red, ghost_user and ignores author or unknown kinds", () => {
    expect(workerKindChip({ kind: "verifier", label: "check" })).toEqual({
      kind: "verifier",
      kindKey: "atlas.swarm.verifier",
      verdict: undefined,
      verdictKey: undefined,
      tone: "muted",
    })
    expect(workerKindChip({ kind: "verifier", label: "check", verdict: "pass" })).toEqual({
      kind: "verifier",
      kindKey: "atlas.swarm.verifier",
      verdict: "pass",
      verdictKey: "atlas.swarm.verdict.pass",
      tone: "muted",
    })
    expect(workerKindChip({ kind: "red", label: "fuzz" })).toEqual({
      kind: "red",
      kindKey: "atlas.swarm.red",
      verdict: undefined,
      verdictKey: undefined,
      tone: "danger",
    })
    expect(workerKindChip({ kind: "red", label: "fuzz", verdict: "clean" })?.tone).toBe("success")
    expect(workerKindChip({ kind: "red", label: "fuzz", verdict: "findings" })?.tone).toBe("warning")
    expect(workerKindChip({ kind: "red", label: "fuzz", verdict: "invalid" })?.tone).toBe("danger")
    expect(workerKindChip({ kind: "red", label: "fuzz", verdict: "future_verdict" })).toEqual({
      kind: "red",
      kindKey: "atlas.swarm.red",
      verdict: "future_verdict",
      verdictKey: undefined,
      tone: "danger",
    })
    expect(workerKindChip({ kind: "ghost_user", label: "ghost_users:novice (http://localhost:3000)" })).toEqual({
      kind: "ghost_user",
      kindKey: "atlas.swarm.ghostUser",
      persona: "novice",
      tone: "info",
    })
    expect(workerKindChip({ kind: "ghost_user", label: "unformatted" })).toEqual({
      kind: "ghost_user",
      kindKey: "atlas.swarm.ghostUser",
      persona: undefined,
      tone: "info",
    })
    expect(workerKindChip({ kind: "author", label: "build" })).toBeUndefined()
    expect(workerKindChip({ kind: "future_kind", label: "scout" })).toBeUndefined()
    expect(workerKindChip({ label: "no-kind" })).toBeUndefined()
  })
})
