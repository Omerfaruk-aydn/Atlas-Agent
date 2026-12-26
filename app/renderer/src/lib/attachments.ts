// Files going along with a message. The limits match the gateway's
// (internal/webui/api.go): checking here gives a clear message before upload.

import type { Attachment } from "../api/types";
import { t } from "./i18n";

export const MAX_ATTACHMENTS = 10;
export const MAX_FILE_BYTES = 25 << 20;
export const MAX_TOTAL_BYTES = 50 << 20;

const TEXT_EXTENSIONS = new Set(
  "txt md markdown json jsonc yaml yml toml ini cfg conf env log csv tsv xml html htm css scss less js jsx mjs cjs ts tsx mts cts go py rb rs java kt c h cpp cc hpp cs php sh bash zsh ps1 bat sql lua swift dart vue svelte gradle make mk rtf".split(" "),
);

const EXTENSION_MIMES: Record<string, string> = {
  // Images.
  png: "image/png", jpg: "image/jpeg", jpeg: "image/jpeg", gif: "image/gif", webp: "image/webp",
  bmp: "image/bmp", avif: "image/avif", tif: "image/tiff", tiff: "image/tiff",
  // Audio.
  mp3: "audio/mpeg", wav: "audio/wav", m4a: "audio/mp4", aac: "audio/aac", ogg: "audio/ogg",
  oga: "audio/ogg", opus: "audio/opus", flac: "audio/flac", wma: "audio/x-ms-wma", aiff: "audio/aiff", aif: "audio/aiff",
  // Video.
  mp4: "video/mp4", m4v: "video/mp4", webm: "video/webm", mov: "video/quicktime", mkv: "video/x-matroska",
  avi: "video/x-msvideo", mpeg: "video/mpeg", mpg: "video/mpeg", wmv: "video/x-ms-wmv", flv: "video/x-flv", "3gp": "video/3gpp", ogv: "video/ogg",
  // Documents and archives.
  pdf: "application/pdf", doc: "application/msword",
  docx: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
  xls: "application/vnd.ms-excel",
  xlsx: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
  ppt: "application/vnd.ms-powerpoint",
  pptx: "application/vnd.openxmlformats-officedocument.presentationml.presentation",
  odt: "application/vnd.oasis.opendocument.text",
  ods: "application/vnd.oasis.opendocument.spreadsheet",
  odp: "application/vnd.oasis.opendocument.presentation",
  epub: "application/epub+zip",
  zip: "application/zip", rar: "application/vnd.rar", "7z": "application/x-7z-compressed",
  tar: "application/x-tar", gz: "application/gzip", bz2: "application/x-bzip2", xz: "application/x-xz",
};

const BLOCKED_EXTENSIONS = new Set(
  "exe com scr pif cpl msi msp mst dll sys drv ocx jar jnlp lnk hta reg iso img vhd vhdx dmg cab appx msix msixbundle appxbundle gadget svg".split(" "),
);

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
]);

export interface Pending {
  id: string;
  file: File;
  mime: string;
  preview?: string;
}

function extensionOf(name: string): string {
  const at = name.lastIndexOf(".");
  return at > 0 ? name.slice(at + 1).toLowerCase() : "";
}

function normalizedType(raw: string): string {
  const type = raw.split(";", 1)[0]!.trim().toLowerCase();
  if (type === "image/jpg") return "image/jpeg";
  if (type === "audio/mp3") return "audio/mpeg";
  if (type === "audio/wave" || type === "audio/x-wav") return "audio/wav";
  if (type === "audio/x-m4a") return "audio/mp4";
  if (type === "text/json") return "application/json";
  return type;
}

/** A MIME type the gateway accepts, or "" when the file cannot be attached. */
export function attachmentMime(file: Pick<File, "name" | "type">): string {
  const type = normalizedType(file.type);
  const ext = extensionOf(file.name);
  if (ext && BLOCKED_EXTENSIONS.has(ext)) return "";
  if (type && BLOCKED_MIMES.has(type)) return "";
  if (type && type !== "application/octet-stream") return type;
  const byExtension = EXTENSION_MIMES[ext];
  if (byExtension) return byExtension;
  if (TEXT_EXTENSIONS.has(ext)) return "text/plain";
  // Unknown binary files are still attachable; the model/gateway sees an
  // octet-stream attachment with its original file name.
  return "application/octet-stream";
}

/** Adds what fits. The returned message says what did not, if anything. */
export function addFiles(current: Pending[], files: File[]): { next: Pending[]; error: string } {
  const next = current.slice();
  let total = next.reduce((sum, p) => sum + p.file.size, 0);
  let error = "";
  for (const file of files) {
    const mime = attachmentMime(file);
    if (next.length >= MAX_ATTACHMENTS) {
      error = t("attach.tooMany");
      break;
    }
    if (!mime) {
      error = `${file.name}: ${t("attach.badType")}`;
    } else if (file.size > MAX_FILE_BYTES) {
      error = `${file.name}: ${t("attach.tooBig")}`;
    } else if (total + file.size > MAX_TOTAL_BYTES) {
      error = t("attach.totalTooBig");
    } else {
      total += file.size;
      next.push({ id: crypto.randomUUID(), file, mime, preview: mime.startsWith("image/") ? URL.createObjectURL(file) : undefined });
    }
  }
  return { next, error };
}

function base64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(reader.error ?? new Error("read failed"));
    reader.onload = () => resolve(String(reader.result).split(",", 2)[1] ?? "");
    reader.readAsDataURL(file);
  });
}

export async function encode(pending: Pending[]): Promise<Attachment[]> {
  return Promise.all(pending.map(async (p) => ({ file_name: p.file.name || "attachment", mime_type: p.mime, content: await base64(p.file) })));
}
