import { beforeAll, describe, expect, test, vi } from "vitest"

let attachmentMime: (file: File) => Promise<string>

beforeAll(async () => {
  if (typeof window !== "undefined" && typeof window.matchMedia !== "function") {
    Object.defineProperty(window, "matchMedia", {
      writable: true,
      value: vi.fn().mockImplementation((query: string) => ({
        matches: false,
        media: query,
        onchange: null,
        addListener: vi.fn(),
        removeListener: vi.fn(),
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        dispatchEvent: vi.fn(),
      })),
    })
  }
  ;({ attachmentMime } = await import("./attachments"))
})

const file = (name: string, type: string, bytes?: Uint8Array) =>
  ({
    name,
    type,
    slice: () => ({ arrayBuffer: async () => (bytes ?? new Uint8Array([0x78])).buffer }),
  }) as unknown as File

describe("composer attachment mime", () => {
  test("accepts images, audio, video, PDF, documents and unknown data", async () => {
    expect(await attachmentMime(file("photo.png", "image/png"))).toBe("image/png")
    expect(await attachmentMime(file("song.mp3", "audio/mpeg"))).toBe("audio/mpeg")
    expect(await attachmentMime(file("clip.mp4", "video/mp4"))).toBe("video/mp4")
    expect(await attachmentMime(file("clip.mp4", ""))).toBe("video/mp4")
    expect(await attachmentMime(file("voice.wav", "audio/wav"))).toBe("audio/wav")
    expect(await attachmentMime(file("paper.pdf", "application/pdf"))).toBe("application/pdf")
    expect(await attachmentMime(file("paper.pdf", "application/octet-stream"))).toBe("application/pdf")
    expect(await attachmentMime(file("report.docx", ""))).toBe("application/vnd.openxmlformats-officedocument.wordprocessingml.document")
    expect(await attachmentMime(file("data.bin", "application/octet-stream", new Uint8Array([0, 1, 2, 255])))).toBe("application/octet-stream")
    expect(await attachmentMime(file("notes.go", ""))).toBe("text/plain")
  })

  test("refuses executables, installers and active SVG", async () => {
    expect(await attachmentMime(file("a.exe", "application/x-msdownload"))).toBe("")
    expect(await attachmentMime(file("a.svg", "image/svg+xml"))).toBe("")
    expect(await attachmentMime(file("evil.svg", "application/octet-stream"))).toBe("")
    expect(await attachmentMime(file("setup.msi", "application/octet-stream", new Uint8Array([1, 2, 3])))).toBe("")
    expect(await attachmentMime(file("evil.png", "image/png", new Uint8Array([0x4d, 0x5a, 0x90, 0x00])))).toBe("")
  })
})
