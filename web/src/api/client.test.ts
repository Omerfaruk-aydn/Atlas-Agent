import { afterEach, describe, expect, test, vi } from "vitest"
import { api, ApiError, type SwarmStatus } from "./client"

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("api swarm endpoints", () => {
  test("swarm sends GET to /api/workspaces/{id}/sessions/{sid}/swarm", async () => {
    const payload: SwarmStatus = {
      active: true,
      task: "Ship feature",
      started_at: "2026-12-02T09:00:00Z",
      members: [{ name: "coder", state: "working", since: "2026-12-02T09:00:01Z" }],
      workers: [{ id: "w1", label: "tests", state: "running", started_at: "2026-12-02T09:00:02Z" }],
      messages: [{ seq: 1, name: "coordinator", text: "@coder please start", time: "09:00:03", to: ["coder"] }],
      alerts: [],
    }
    const fetchMock = vi.fn(async () => new Response(JSON.stringify(payload), { status: 200 }))
    vi.stubGlobal("fetch", fetchMock)

    const result = await api.swarm("ws 1", "sess/2")

    expect(result).toEqual(payload)
    expect(fetchMock).toHaveBeenCalledOnce()
    const [path, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(path).toBe("/api/workspaces/ws%201/sessions/sess%2F2/swarm")
    expect(init.method).toBe("GET")
    expect(init.body).toBeUndefined()
    expect(init.credentials).toBe("same-origin")
  })

  test("setSwarm sends POST with task payload and CSRF header", async () => {
    const fetchMock = vi.fn(async () => new Response(null, { status: 204 }))
    vi.stubGlobal("fetch", fetchMock)

    await api.setSwarm("ws-1", "sess-2", "Run parallel audit")

    expect(fetchMock).toHaveBeenCalledOnce()
    const [path, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(path).toBe("/api/workspaces/ws-1/sessions/sess-2/swarm")
    expect(init.method).toBe("POST")
    expect(init.body).toBe(JSON.stringify({ task: "Run parallel audit" }))
    const headers = init.headers as Record<string, string>
    expect(headers["Content-Type"]).toBe("application/json")
    expect(headers).toHaveProperty("X-Atlas-CSRF")
  })

  test("setSwarm with empty string stops the swarm", async () => {
    const fetchMock = vi.fn(async () => new Response(null, { status: 204 }))
    vi.stubGlobal("fetch", fetchMock)

    await api.setSwarm("ws-1", "sess-2", "")

    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(init.method).toBe("POST")
    expect(init.body).toBe(JSON.stringify({ task: "" }))
  })

  test("setSwarm surfaces API errors with status and message", async () => {
    const fetchMock = vi.fn(
      async () =>
        new Response(JSON.stringify({ message: "session is busy" }), {
          status: 409,
          statusText: "Conflict",
        }),
    )
    vi.stubGlobal("fetch", fetchMock)

    await expect(api.setSwarm("ws-1", "sess-2", "task")).rejects.toMatchObject({
      status: 409,
      message: "session is busy",
    })
    await expect(api.setSwarm("ws-1", "sess-2", "task")).rejects.toBeInstanceOf(ApiError)
  })
})
