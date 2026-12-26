import { onCleanup, onMount } from "solid-js"
import { createStore } from "solid-js/store"
import { makeEventListener } from "@solid-primitives/event-listener"
import { createBlobReference } from "@/runtime/persistence/drafts"
import { uuid } from "@/runtime/persistence/uuid"
import { isAttachment } from "../prompt-parts"
import type { ComposerPrompt } from "../types"
import type { ImageAttachmentPart, PathAttachmentPart } from "../state"
import type { AttachmentDestination } from "./destination"
import { uploads } from "./uploads"

type AttachmentReject = "unsupported" | "tooLarge" | "tooMany"

type PromptTarget = {
  current: () => ComposerPrompt
  cursor: () => number | undefined
  set: (prompt: ComposerPrompt, cursor?: number) => void
}

export type ComposerAttachmentConfig = {
  picker?: (
    options: { defaultPath?: string; multiple?: boolean; accept?: string[] },
    onFile: (file: File) => Promise<unknown>,
  ) => Promise<void>
  directory: () => string
  destination: () => AttachmentDestination
  isDialogActive: () => boolean
  duplicate: () => void
  onError: (error: unknown) => void
  onUploadError: (error: unknown) => void
  /** Why a file was not attached (blocked type, too large, too many). */
  onReject?: (reason: AttachmentReject, file: File) => void
  readClipboardImage?: () => Promise<File | null>
  getPathForFile?: (file: File) => string
  onDragCancel?: (callback: () => void) => () => void
  store?: (file: File) => Promise<{ id: string; url: string }>
}

export function createComposerAttachments(
  input: ComposerAttachmentConfig & {
    capture: () => PromptTarget
    editor: () => HTMLElement | undefined
    focusEditor: () => void
    addPart: (part: ComposerPrompt[number]) => boolean
    setDraggingType: (type: "image" | "@mention" | null) => void
  },
) {
  const clearDrag = () => {
    input.setDraggingType(null)
  }

  const capture = () => {
    const prompt = input.capture()
    const editor = input.editor()

    if (!editor) return

    return { prompt, cursor: prompt.cursor() ?? cursorPosition(editor) }
  }

  // Uploads this composer started; they finish (or fail) even if the composer unmounts.
  const [pending, setPending] = createStore<{ ids: string[] }>({ ids: [] })

  // Every accepted file travels inline with the prompt unless the server has
  // a local path or upload route for it. The gateway accepts images, audio,
  // video, PDF, office documents, text and arbitrary data files; the agent
  // and model decide how to read what they were sent.
  const add = async (file: File, target = capture(), clipboard = false) => {
    if (!target) return false
    const mime = await attachmentMime(file)
    if (!mime) {
      input.onReject?.("unsupported", file)

      return false
    }
    if (target.prompt.current().filter(isAttachment).length >= MAX_ATTACHMENTS) {
      input.onReject?.("tooMany", file)

      return false
    }
    const destination = input.destination()
    const sourcePath = input.getPathForFile?.(file) || undefined

    if (destination.local && sourcePath) return addPath(target, { filename: file.name, mime, path: sourcePath })
    if (file.size > MAX_INLINE_BYTES) {
      if (destination.upload) {
        void stage(file, mime, target, destination)
        return true
      }
      input.onReject?.("tooLarge", file)

      return false
    }

    return addInline(file, mime, target, clipboard)
  }

  const addInline = async (file: File, mime: string, target: NonNullable<ReturnType<typeof capture>>, clipboard: boolean) => {
    const blob = input.store ? await input.store(file) : await createBlobReference(file)
    const sourcePath = input.getPathForFile?.(file) || undefined

    // Native clipboard images arrive with a fresh timestamped filename on every paste, so identical
    // clipboard content is matched on bytes alone.
    const duplicate = target.prompt
      .current()
      .some(
        (part) =>
          part.type === "image" &&
          part.blob.id === blob.id &&
          (sourcePath
            ? part.sourcePath === sourcePath
            : !part.sourcePath && (clipboard || part.filename === file.name)),
      )

    if (duplicate) {
      input.duplicate()

      return true
    }

    const attachment: ImageAttachmentPart = { type: "image", id: uuid(), filename: file.name, sourcePath, mime, blob }
    target.prompt.set([...target.prompt.current(), attachment], target.cursor)

    return true
  }

  const addPath = (
    target: NonNullable<ReturnType<typeof capture>>,
    attachment: Pick<PathAttachmentPart, "filename" | "mime" | "path">,
  ) => {
    if (target.prompt.current().some((part) => part.type === "path" && part.path === attachment.path)) {
      input.duplicate()

      return true
    }

    target.prompt.set([...target.prompt.current(), { type: "path", id: uuid(), ...attachment }], target.prompt.cursor())

    return true
  }

  const stage = async (
    file: File,
    mime: string,
    target: NonNullable<ReturnType<typeof capture>>,
    destination: AttachmentDestination,
  ) => {
    const id = uuid()
    setPending("ids", (ids) => [...ids, id])

    const upload = destination.upload
    if (!upload) return
    const path = await uploads
      .track({ id, filename: file.name, mime, size: file.size }, (report, signal) =>
        upload(file, report, signal),
      )
      .catch((error: unknown) => {
        input.onUploadError(error)

        return undefined
      })
      .finally(() => setPending("ids", (ids) => ids.filter((item) => item !== id)))

    if (path) addPath(target, { filename: file.name, mime, path })
  }

  const addAttachments = async (files: File[], target = capture()) => {
    return files.reduce(async (result, file) => {
      const previous = await result

      return (await add(file, target)) || previous
    }, Promise.resolve(false))
  }

  const handlePaste = async (event: ClipboardEvent) => {
    const clipboardData = event.clipboardData

    if (!clipboardData) return
    const target = capture()

    if (!target) return
    event.preventDefault()
    event.stopPropagation()

    const files = Array.from(clipboardData.items).flatMap((item) => {
      if (item.kind !== "file") return []
      const file = item.getAsFile()

      return file ? [file] : []
    })

    if (files.length > 0) {
      await addAttachments(files, target)

      return
    }

    const plainText = clipboardData.getData("text/plain") ?? ""

    if (input.readClipboardImage && !plainText) {
      const file = await input.readClipboardImage()

      if (file && (await add(file, target, true))) return
    }

    if (!plainText) return
    const text = plainText.includes("\r") ? plainText.replace(/\r\n?/g, "\n") : plainText

    const put = () => {
      if (input.addPart({ type: "text", content: text, start: 0, end: 0 })) return true
      input.focusEditor()

      return input.addPart({ type: "text", content: text, start: 0, end: 0 })
    }

    if (text.includes("\n") || largePaste(text)) {
      put()

      return
    }

    if (typeof document.execCommand === "function" && document.execCommand("insertText", false, text)) return
    put()
  }

  const handleDrop = async (event: DragEvent) => {
    if (input.isDialogActive()) return
    event.preventDefault()
    clearDrag()
    const plainText = event.dataTransfer?.getData("text/plain")

    if (plainText?.startsWith("file:")) {
      const path = plainText.slice("file:".length)
      input.focusEditor()
      input.addPart({ type: "file", path, content: `@${path}`, start: 0, end: 0 })

      return
    }

    const files = event.dataTransfer?.files

    if (files) await addAttachments(Array.from(files))
  }

  onMount(() => {
    const cancel = input.onDragCancel?.(clearDrag)

    if (cancel) onCleanup(cancel)
    makeEventListener(document, "dragover", (event) => {
      if (input.isDialogActive()) return
      event.preventDefault()

      if (event.dataTransfer?.types.includes("Files")) input.setDraggingType("image")
      else if (event.dataTransfer?.types.includes("text/plain")) input.setDraggingType("@mention")
    })
    makeEventListener(document, "dragleave", (event) => {
      if (!input.isDialogActive() && !event.relatedTarget) clearDrag()
    })
    makeEventListener(document, "keydown", (event) => {
      if (event.key === "Escape") clearDrag()
    })
    makeEventListener(document, "drop", handleDrop)
  })

  return {
    addAttachments,
    handlePaste,
    handleDrop,
    /** Uploads still in flight for this composer; sending waits for them. */
    pending: () => uploads.items().filter((item) => pending.ids.includes(item.id)),
    cancel(id: string) {
      uploads.items().find((item) => item.id === id)?.cancel()
    },
    pick(fallback: () => void, done: () => void) {
      if (!input.picker) {
        fallback()

        return
      }

      void input
        .picker({ defaultPath: input.directory(), multiple: true }, (file) => add(file))
        .then(done)
        .catch(input.onError)
    },
  }
}

const MAX_ATTACHMENTS = 10
// Matches the gateway's per-file limit (internal/webui/api.go).
const MAX_INLINE_BYTES = 25 * 1024 * 1024

const EXTENSION_MIMES = new Map<string, string>([
  // Images.
  ["png", "image/png"], ["jpg", "image/jpeg"], ["jpeg", "image/jpeg"], ["gif", "image/gif"],
  ["webp", "image/webp"], ["bmp", "image/bmp"], ["avif", "image/avif"], ["tif", "image/tiff"], ["tiff", "image/tiff"],
  // Audio.
  ["mp3", "audio/mpeg"], ["wav", "audio/wav"], ["m4a", "audio/mp4"], ["aac", "audio/aac"],
  ["ogg", "audio/ogg"], ["oga", "audio/ogg"], ["opus", "audio/opus"], ["flac", "audio/flac"],
  ["wma", "audio/x-ms-wma"], ["aiff", "audio/aiff"], ["aif", "audio/aiff"],
  // Video.
  ["mp4", "video/mp4"], ["m4v", "video/mp4"], ["webm", "video/webm"], ["mov", "video/quicktime"],
  ["mkv", "video/x-matroska"], ["avi", "video/x-msvideo"], ["mpeg", "video/mpeg"], ["mpg", "video/mpeg"],
  ["wmv", "video/x-ms-wmv"], ["flv", "video/x-flv"], ["3gp", "video/3gpp"], ["ogv", "video/ogg"],
  // Documents and archives.
  ["pdf", "application/pdf"], ["doc", "application/msword"],
  ["docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"],
  ["xls", "application/vnd.ms-excel"],
  ["xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"],
  ["ppt", "application/vnd.ms-powerpoint"],
  ["pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation"],
  ["odt", "application/vnd.oasis.opendocument.text"], ["ods", "application/vnd.oasis.opendocument.spreadsheet"],
  ["odp", "application/vnd.oasis.opendocument.presentation"], ["epub", "application/epub+zip"],
  ["zip", "application/zip"], ["rar", "application/vnd.rar"], ["7z", "application/x-7z-compressed"],
  ["tar", "application/x-tar"], ["gz", "application/gzip"], ["bz2", "application/x-bzip2"], ["xz", "application/x-xz"],
])

const BLOCKED_EXTENSIONS = new Set(
  "exe com scr pif cpl msi msp mst dll sys drv ocx jar jnlp lnk hta reg iso img vhd vhdx dmg cab appx msix msixbundle appxbundle gadget svg".split(" "),
)

const BLOCKED_MIMES = new Set([
  "application/x-msdownload",
  "application/x-dosexec",
  "application/x-msdos-program",
  "application/x-executable",
  "application/x-ms-installer",
  "application/x-msi",
  "application/vnd.microsoft.portable-executable",
  "application/x-apple-diskimage",
  "application/x-shockwave-flash",
  "image/svg+xml",
])

const textMimes = new Set([
  "application/json",
  "application/ld+json",
  "application/toml",
  "application/x-toml",
  "application/x-yaml",
  "application/xml",
  "application/yaml",
  "application/x-ndjson",
])

// Text-like files normalize to text/plain so the chip labels them as text;
// every other file keeps its real media type. Blocked executables and active
// SVG return "" and are refused before they reach the prompt.
export async function attachmentMime(file: File) {
  const type = file.type.split(";", 1)[0]?.trim().toLowerCase() ?? ""
  const index = file.name.lastIndexOf(".")
  const suffix = index <= 0 ? "" : file.name.slice(index + 1).toLowerCase()

  if (suffix && BLOCKED_EXTENSIONS.has(suffix)) return ""
  if (type && BLOCKED_MIMES.has(type)) return ""

  let bytes: Uint8Array | null = null
  try {
    bytes = new Uint8Array(await file.slice(0, 4096).arrayBuffer())
  } catch {
    // A synthetic File without readable bytes still follows its declared type.
    bytes = null
  }
  if (bytes) {
    if (bytes.length >= 2 && bytes[0] === 0x4d && bytes[1] === 0x5a) return ""
    if (bytes.length >= 4 && bytes[0] === 0x7f && bytes[1] === 0x45 && bytes[2] === 0x4c && bytes[3] === 0x46) return ""
    if (bytes.length >= 4 && bytes[0] === 0xca && bytes[1] === 0xfe && bytes[2] === 0xba && bytes[3] === 0xbe) return ""
  }

  if (type.startsWith("image/")) return type
  if (type.startsWith("audio/") || type.startsWith("video/")) return type === "audio/mp3" ? "audio/mpeg" : type
  if (type === "application/pdf" || type.startsWith("application/vnd.") || type === "application/msword" || type === "application/rtf" || type === "application/zip" || type === "application/epub+zip" || type === "application/x-tar" || type === "application/gzip" || type === "application/x-7z-compressed" || type === "application/vnd.rar") {
    return type
  }
  if ((!type || type === "application/octet-stream") && suffix && EXTENSION_MIMES.has(suffix)) {
    return EXTENSION_MIMES.get(suffix)!
  }
  if (type.startsWith("text/") || textMimes.has(type) || type.endsWith("+json") || type.endsWith("+xml")) {
    return "text/plain"
  }

  const binary = type && type !== "application/octet-stream" ? type : "application/octet-stream"
  if (!bytes) return binary
  if (bytes.some((byte) => byte === 0)) return binary
  const control = bytes.filter((byte) => byte < 9 || (byte > 13 && byte < 32)).length
  if (bytes.length > 0 && control / bytes.length > 0.3) return binary
  return "text/plain"
}

function cursorPosition(editor: HTMLElement) {
  const selection = window.getSelection()

  if (!selection || selection.rangeCount === 0) return 0
  const range = selection.getRangeAt(0)

  if (!editor.contains(range.startContainer)) return 0
  const before = range.cloneRange()
  before.selectNodeContents(editor)
  before.setEnd(range.startContainer, range.startOffset)

  return before.toString().replace(/\u200B/g, "").length
}

function largePaste(text: string) {
  if (text.length >= 8000) return true

  return text.split("\n").length - 1 >= 120
}
