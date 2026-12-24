// A small badge for the kind of a file, by its extension: a rounded square
// with the kind's colour and short letters, or the atom for a React file.

import { IconDriveFile } from "../../primitives/icons";

const KINDS: Record<string, { label: string; color: string }> = {
  js: { label: "JS", color: "#e5c07b" },
  cjs: { label: "JS", color: "#e5c07b" },
  mjs: { label: "JS", color: "#e5c07b" },
  ts: { label: "TS", color: "#6ea8fe" },
  mts: { label: "TS", color: "#6ea8fe" },
  cts: { label: "TS", color: "#6ea8fe" },
  json: { label: "{}", color: "#98e0a8" },
  jsonc: { label: "{}", color: "#98e0a8" },
  css: { label: "CSS", color: "#c59be0" },
  scss: { label: "CSS", color: "#e58cb0" },
  less: { label: "CSS", color: "#7ea2ff" },
  html: { label: "<>", color: "#f0883e" },
  htm: { label: "<>", color: "#f0883e" },
  xml: { label: "XML", color: "#f0883e" },
  md: { label: "MD", color: "#7ea2ff" },
  mdx: { label: "MD", color: "#7ea2ff" },
  go: { label: "GO", color: "#62c7d6" },
  py: { label: "PY", color: "#f2c94c" },
  rb: { label: "RB", color: "#f17471" },
  rs: { label: "RS", color: "#f0a068" },
  yml: { label: "YML", color: "#f17471" },
  yaml: { label: "YML", color: "#f17471" },
  toml: { label: "TML", color: "#f0a068" },
  sh: { label: "SH", color: "#98e0a8" },
  bash: { label: "SH", color: "#98e0a8" },
  zsh: { label: "SH", color: "#98e0a8" },
  ps1: { label: "PS", color: "#7ea2ff" },
  sql: { label: "SQL", color: "#62c7d6" },
  svg: { label: "SVG", color: "#f0a068" },
  png: { label: "IMG", color: "#98e0a8" },
  jpg: { label: "IMG", color: "#98e0a8" },
  jpeg: { label: "IMG", color: "#98e0a8" },
  gif: { label: "IMG", color: "#98e0a8" },
  webp: { label: "IMG", color: "#98e0a8" },
  ico: { label: "IMG", color: "#98e0a8" },
  c: { label: "C", color: "#6ea8fe" },
  h: { label: "H", color: "#c59be0" },
  cpp: { label: "C++", color: "#6ea8fe" },
  cs: { label: "C#", color: "#8dd6a0" },
  java: { label: "JAVA", color: "#f0883e" },
  kt: { label: "KT", color: "#c59be0" },
  php: { label: "PHP", color: "#8b9df9" },
  lua: { label: "LUA", color: "#6ea8fe" },
  txt: { label: "TXT", color: "#a0a0a0" },
  lock: { label: "LCK", color: "#a0a0a0" },
};

const NAMES: Record<string, { label: string; color: string }> = {
  dockerfile: { label: "DKR", color: "#6ea8fe" },
  makefile: { label: "MK", color: "#e5c07b" },
  ".gitignore": { label: "GIT", color: "#f0a068" },
  ".gitattributes": { label: "GIT", color: "#f0a068" },
};

function Atom() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="#58c4dc" strokeWidth="2" aria-hidden="true">
      <circle cx="12" cy="12" r="2.4" fill="#58c4dc" stroke="none" />
      <ellipse cx="12" cy="12" rx="9.5" ry="4" />
      <ellipse cx="12" cy="12" rx="9.5" ry="4" transform="rotate(60 12 12)" />
      <ellipse cx="12" cy="12" rx="9.5" ry="4" transform="rotate(120 12 12)" />
    </svg>
  );
}

export function FileIcon({ name, className }: { name: string; className?: string }) {
  const lower = name.toLowerCase();
  const ext = lower.includes(".") ? (lower.split(".").pop() ?? "") : "";
  if (ext === "tsx" || ext === "jsx") {
    return (
      <span className={`file-icon file-icon-atom${className ? ` ${className}` : ""}`} aria-hidden="true">
        <Atom />
      </span>
    );
  }
  const kind = KINDS[ext] ?? NAMES[lower];
  if (!kind) {
    return (
      <span className={`file-icon file-icon-plain${className ? ` ${className}` : ""}`} aria-hidden="true">
        <IconDriveFile />
      </span>
    );
  }
  return (
    <span className={`file-icon${className ? ` ${className}` : ""}`} style={{ ["--glyph" as string]: kind.color }} aria-hidden="true">
      {kind.label}
    </span>
  );
}
