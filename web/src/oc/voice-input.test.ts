import { afterEach, describe, expect, test, vi } from "vitest"
import { api, ApiError, extractErrorMessage } from "../api/client"
import { pcmWav } from "./voice-wav"

afterEach(() => {
  vi.unstubAllGlobals()
})

function ascii(view: DataView, start: number, length: number): string {
  let out = ""
  for (let i = 0; i < length; i++) out += String.fromCharCode(view.getUint8(start + i))
  return out
}

describe("pcmWav", () => {
  test("writes valid 16 kHz mono 16-bit PCM WAV header and samples", () => {
    const blocks = [new Float32Array([-1.5, -1, 0]), new Float32Array([0.5, 1, 2])]
    const buf = pcmWav(blocks, 16000)
    const view = new DataView(buf)

    // 44-byte header + 6 samples * 2 bytes
    expect(buf.byteLength).toBe(44 + 12)
    expect(ascii(view, 0, 4)).toBe("RIFF")
    expect(view.getUint32(4, true)).toBe(36 + 12)
    expect(ascii(view, 8, 4)).toBe("WAVE")
    expect(ascii(view, 12, 4)).toBe("fmt ")
    expect(view.getUint32(16, true)).toBe(16) // PCM fmt chunk size
    expect(view.getUint16(20, true)).toBe(1) // AudioFormat = PCM
    expect(view.getUint16(22, true)).toBe(1) // NumChannels = mono
    expect(view.getUint32(24, true)).toBe(16000) // SampleRate
    expect(view.getUint32(28, true)).toBe(32000) // ByteRate = 16000 * 1 * 2
    expect(view.getUint16(32, true)).toBe(2) // BlockAlign = 1 * 2
    expect(view.getUint16(34, true)).toBe(16) // BitsPerSample
    expect(ascii(view, 36, 4)).toBe("data")
    expect(view.getUint32(40, true)).toBe(12) // Subchunk2Size

    // Encoded and clamped int16 samples
    expect(view.getInt16(44, true)).toBe(-32768)
    expect(view.getInt16(46, true)).toBe(-32768)
    expect(view.getInt16(48, true)).toBe(0)
    expect(view.getInt16(50, true)).toBe(Math.round(0.5 * 32767))
    expect(view.getInt16(52, true)).toBe(32767)
    expect(view.getInt16(54, true)).toBe(32767)
  })
})

describe("extractErrorMessage", () => {
  test("prefers message field, falls back to error field, then fallback", () => {
    expect(extractErrorMessage({ message: "recognizer unavailable" }, "Service Unavailable")).toBe("recognizer unavailable")
    expect(extractErrorMessage({ error: "model download failed" }, "Service Unavailable")).toBe("model download failed")
    expect(extractErrorMessage({ message: "from message", error: "from error" }, "Fallback")).toBe("from message")
    expect(extractErrorMessage({ message: "   ", error: "from error" }, "Fallback")).toBe("from error")
    expect(extractErrorMessage({}, "Fallback")).toBe("Fallback")
    expect(extractErrorMessage(null, "Fallback")).toBe("Fallback")
  })
})

describe("api speech endpoints", () => {
  test("transcribeSpeech sends POST with audio/wav, X-Atlas-CSRF, and language query param", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ csrf: "token-123" }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ text: "merhaba dünya" }), { status: 200 }))
    vi.stubGlobal("fetch", fetchMock)

    await api.bootstrap()
    const wav = pcmWav([new Float32Array([0, 0.25])], 16000)
    const result = await api.transcribeSpeech("ws 1/a", "tr-TR", wav)

    expect(result).toEqual({ text: "merhaba dünya" })
    expect(fetchMock).toHaveBeenCalledTimes(2)
    const [path, init] = fetchMock.mock.calls[1] as unknown as [string, RequestInit]
    expect(path).toBe("/api/workspaces/ws%201%2Fa/speech?language=tr-TR")
    expect(init.method).toBe("POST")
    expect(init.body).toBe(wav)
    expect(init.credentials).toBe("same-origin")
    const headers = init.headers as Record<string, string>
    expect(headers["Content-Type"]).toBe("audio/wav")
    expect(headers["X-Atlas-CSRF"]).toBe("token-123")
    expect(headers["Accept"]).toBe("application/json")
  })

  test("transcribeSpeech surfaces JSON error and message fields on failure", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ message: "no offline speech recognizer installed" }), {
          status: 503,
          statusText: "Service Unavailable",
        }),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ error: "invalid wav header" }), {
          status: 422,
          statusText: "Unprocessable Entity",
        }),
      )
    vi.stubGlobal("fetch", fetchMock)

    const wav = pcmWav([new Float32Array([0])], 16000)
    await expect(api.transcribeSpeech("ws-1", "en-US", wav)).rejects.toMatchObject({
      status: 503,
      message: "no offline speech recognizer installed",
    })
    const err = await api.transcribeSpeech("ws-1", "en-US", wav).catch((e) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect(err.status).toBe(422)
    expect(err.message).toBe("invalid wav header")
  })
})
