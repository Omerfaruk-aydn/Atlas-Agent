// The terminals of the panel. An xterm instance outlives the tab being on
// screen: switching tabs must not lose what a shell printed, so instances live
// here, apart from React, until their tab closes. A terminal that stays
// hidden for a while is hibernated: its scrollback is saved as plain text and
// the xterm instance is disposed (the shell keeps running in the main
// process, and its output is buffered until the tab is shown again).

import { FitAddon } from "@xterm/addon-fit";
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { isAppChord } from "../../lib/shortcuts";
import { useApp } from "../../stores/app";

export type TermStatus = "starting" | "running" | "exited" | "failed";

export interface TermEntry {
  id: string;
  term: Terminal | null;
  fit: FitAddon | null;
  status: TermStatus;
  detail: string;
  subscribers: Set<() => void>;
  opened: boolean;
  started: boolean;
  /** Plain-text scrollback saved when the xterm instance was hibernated. */
  restore: string;
  /** Output that arrived while hibernated. */
  pending: string;
  hideTimer: ReturnType<typeof setTimeout> | undefined;
}

export type LiveTermEntry = TermEntry & { term: Terminal; fit: FitAddon };

const entries = new Map<string, TermEntry>();
let wired = false;
const SCROLLBACK = 1000;
const HIDDEN_DISPOSE_MS = 60_000;
const MAX_HIDDEN_BUFFER = 64 * 1024;

const css = (name: string) => getComputedStyle(document.documentElement).getPropertyValue(name).trim();

const DARK = { black: "#1f1f22", red: "#ff6b63", green: "#3dd68c", yellow: "#f5b83d", blue: "#7ea2ff", magenta: "#b4a0ed", cyan: "#5fd0d6", white: "#d6d6da", brightBlack: "#6b6b73", brightRed: "#ff8a83", brightGreen: "#6fe3a9", brightYellow: "#f8cb6b", brightBlue: "#a1bcff", brightMagenta: "#cbbcf3", brightCyan: "#8fe0e4", brightWhite: "#ffffff" };
const LIGHT = { black: "#1a1917", red: "#c9362f", green: "#17804f", yellow: "#9a6400", blue: "#2f5bd3", magenta: "#7154b5", cyan: "#0e7c86", white: "#a9a59d", brightBlack: "#736f68", brightRed: "#d9534c", brightGreen: "#2a9a66", brightYellow: "#b07a10", brightBlue: "#4a74e8", brightMagenta: "#8a6fd0", brightCyan: "#1d96a2", brightWhite: "#d8d5ce" };

export function termTheme() {
  const dark = document.documentElement.dataset.colorScheme === "dark";
  return { ...(dark ? DARK : LIGHT), background: css("--atlas-surface"), foreground: css("--atlas-ink"), cursor: css("--atlas-ink"), cursorAccent: css("--atlas-surface"), selectionBackground: dark ? "rgba(126,162,255,0.30)" : "rgba(47,91,211,0.22)" };
}

function notify(entry: TermEntry) {
  for (const fn of entry.subscribers) fn();
}

function makeTerminal(id: string): LiveTermEntry {
  const term = new Terminal({
    fontFamily: css("--atlas-font-mono") || "monospace",
    fontSize: 12.5,
    lineHeight: 1.25,
    cursorBlink: true,
    scrollback: SCROLLBACK,
    allowProposedApi: false,
    theme: termTheme(),
  });
  const fit = new FitAddon();
  term.loadAddon(fit);
  term.onData((data) => void window.atlas?.terminal.write(id, data));
  term.onResize(({ cols, rows }) => void window.atlas?.terminal.resize(id, cols, rows));
  term.attachCustomKeyEventHandler((e) => {
    if (e.type !== "keydown") return true;
    if (isAppChord(e)) return false;
    if ((e.ctrlKey && e.key.toLowerCase() === "c" && term.hasSelection()) || (e.ctrlKey && e.shiftKey && e.key.toLowerCase() === "c")) {
      void navigator.clipboard.writeText(term.getSelection());
      return false;
    }
    return true;
  });
  const base = entries.get(id) ?? newEntry(id);
  const entry = { ...base, term, fit, opened: false } as LiveTermEntry;
  entries.set(id, entry);
  return entry;
}

function newEntry(id: string): TermEntry {
  return {
    id,
    term: null,
    fit: null,
    status: "starting",
    detail: "",
    subscribers: new Set(),
    opened: false,
    started: false,
    restore: "",
    pending: "",
    hideTimer: undefined,
  };
}

function appendPending(entry: TermEntry, data: string) {
  entry.pending += data;
  if (entry.pending.length > MAX_HIDDEN_BUFFER) entry.pending = entry.pending.slice(entry.pending.length - MAX_HIDDEN_BUFFER);
}

function serialize(term: Terminal): string {
  const buffer = term.buffer.active;
  const from = Math.max(0, buffer.length - SCROLLBACK);
  const lines: string[] = [];
  for (let i = from; i < buffer.length; i++) lines.push(buffer.getLine(i)?.translateToString(true) ?? "");
  while (lines.length > 0 && lines[lines.length - 1] === "") lines.pop();
  return lines.length > 0 ? `${lines.join("\r\n")}\r\n` : "";
}

/** Frees the xterm instance of a terminal that has been hidden for a while. */
function hibernate(entry: TermEntry) {
  entry.hideTimer = undefined;
  const term = entry.term;
  if (!term) return;
  const snapshot = serialize(term);
  entry.restore = snapshot + entry.pending;
  if (entry.restore.length > MAX_HIDDEN_BUFFER * 2) entry.restore = entry.restore.slice(entry.restore.length - MAX_HIDDEN_BUFFER * 2);
  entry.pending = "";
  entry.term = null;
  entry.fit = null;
  entry.opened = false;
  term.dispose();
}

function wire() {
  if (wired || !window.atlas) return;
  wired = true;
  window.atlas.terminal.onData(({ id, data }) => {
    const entry = entries.get(id);
    if (!entry) return;
    if (entry.term) entry.term.write(data);
    else appendPending(entry, data);
  });
  window.atlas.terminal.onExit(({ id, code }) => {
    const entry = entries.get(id);
    if (!entry) return;
    entry.status = "exited";
    entry.detail = String(code);
    notify(entry);
  });
}

/** Starts (or restarts) the shell behind an entry in the project folder. */
export async function startShell(entry: TermEntry) {
  const live = entry.term ? (entry as LiveTermEntry) : makeTerminal(entry.id);
  const cwd = useApp.getState().workspace?.path ?? useApp.getState().project;
  entry.status = "starting";
  notify(entry);
  const result = await window.atlas?.terminal.create({ id: entry.id, cwd, cols: live.term.cols, rows: live.term.rows });
  if (result?.ok) {
    entry.status = "running";
    entry.detail = result.shell;
  } else {
    entry.status = "failed";
    entry.detail = result?.error ?? "";
  }
  notify(entry);
}

export function terminalFor(id: string): LiveTermEntry {
  wire();
  let entry = entries.get(id);
  if (!entry) {
    entry = newEntry(id);
    entries.set(id, entry);
  }
  if (entry.hideTimer !== undefined) {
    clearTimeout(entry.hideTimer);
    entry.hideTimer = undefined;
  }
  if (!entry.term) return makeTerminal(id);
  return entry as LiveTermEntry;
}

/** Called when a terminal tab leaves the screen: dispose its xterm after a grace period. */
export function hideTerminal(id: string) {
  const entry = entries.get(id);
  if (!entry || !entry.term || entry.hideTimer !== undefined) return;
  entry.hideTimer = setTimeout(() => hibernate(entry), HIDDEN_DISPOSE_MS);
}

/** Writes the saved scrollback after the xterm instance is opened. */
export function flushRestore(entry: TermEntry) {
  if (!entry.term || !entry.restore) return;
  const text = entry.restore;
  entry.restore = "";
  entry.term.write(text);
}

export function disposeTerminal(id: string) {
  const entry = entries.get(id);
  if (!entry) return;
  if (entry.hideTimer !== undefined) clearTimeout(entry.hideTimer);
  entries.delete(id);
  entry.term?.dispose();
  entry.term = null;
}
