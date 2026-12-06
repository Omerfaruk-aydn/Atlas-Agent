import { describe, expect, test } from "vitest"
import { cliCommands, parseSwarmCommand } from "./cli-commands"

describe("parseSwarmCommand", () => {
  test("parses bare /swarm as open", () => {
    expect(parseSwarmCommand("/swarm")).toEqual({ kind: "open" })
    expect(parseSwarmCommand("  /swarm   ")).toEqual({ kind: "open" })
    expect(parseSwarmCommand("/SWARM")).toEqual({ kind: "open" })
  })

  test("parses /swarm stop, off, and clear as stop", () => {
    expect(parseSwarmCommand("/swarm stop")).toEqual({ kind: "stop" })
    expect(parseSwarmCommand("/swarm off")).toEqual({ kind: "stop" })
    expect(parseSwarmCommand("/swarm clear")).toEqual({ kind: "stop" })
    expect(parseSwarmCommand("/swarm   STOP  ")).toEqual({ kind: "stop" })
  })

  test("parses /swarm <task> as start with trimmed task", () => {
    expect(parseSwarmCommand("/swarm build the auth module")).toEqual({
      kind: "start",
      task: "build the auth module",
    })
    expect(parseSwarmCommand("/swarm   fix lint\nand add tests  ")).toEqual({
      kind: "start",
      task: "fix lint\nand add tests",
    })
  })

  test("ignores non-swarm inputs", () => {
    expect(parseSwarmCommand("hello world")).toBeNull()
    expect(parseSwarmCommand("/swarming task")).toBeNull()
    expect(parseSwarmCommand("/goal reach 100%")).toBeNull()
    expect(parseSwarmCommand("")).toBeNull()
  })
})

describe("cliCommands", () => {
  test("registers /swarm dialog command", () => {
    const cmd = cliCommands.find((c) => c.name === "swarm")
    expect(cmd).toEqual({
      name: "swarm",
      description: "Run the task as a swarm of parallel agents on a shared board",
      action: { type: "dialog", name: "swarm" },
    })
  })
})
