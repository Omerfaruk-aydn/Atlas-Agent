// What the Review and Files panels are made of: the changed files of a chat
// turn, a project's changed paths and layout, and the diff drawn for one file.
// Pure, so the rules are tested on their own without a window.

import { diffArrays, diffWordsWithSpace } from "diff";
import type { Message } from "../api/types";
import { category, toolFile, toolMeta } from "./tools";
import { buildTurns, toolCalls } from "./turns";

export type ReviewSource = "turn" | "git";
export type ReviewStatus = "added" | "modified" | "deleted" | "renamed";

export interface ReviewFile {
  /** Path relative to the project root, with forward slashes. */
  path: string;
  status: ReviewStatus;
  origPath?: string;
  additions: number;
  removals: number;
  binary?: boolean;
}

export interface ReviewDiff {
  oldContent: string;
  newContent: string;
  binary?: boolean;
  tooLarge?: boolean;
  error?: string;
}

/** Turns a path from a tool call or the host into one relative to the project. */
export function toProjectPath(raw: string, root: string): string {
  const path = raw.replaceAll("\\", "/");
  const base = root.replaceAll("\\", "/").replace(/\/+$/, "");
  if (base && path.toLowerCase().startsWith(`${base.toLowerCase()}/`)) return path.slice(base.length + 1);
  if (base && path.toLowerCase() === base.toLowerCase()) return "";
  return path.replace(/^\.\//, "");
}

export function baseOf(path: string): string {
  const at = path.lastIndexOf("/");
  return at === -1 ? path : path.slice(at + 1);
}

/** "app/main/" for "app/main/index.cjs", or "" at the root. */
export function dirOf(path: string): string {
  const at = path.lastIndexOf("/");
  return at === -1 ? "" : `${path.slice(0, at)}/`;
}

/** The lines of a file as the diff sees them: no trailing newline as its own line. */
export function splitLines(text: string): string[] {
  if (text === "") return [];
  const lines = text.replace(/\r\n/g, "\n").split("\n");
  if (lines.length > 0 && lines[lines.length - 1] === "") lines.pop();
  return lines;
}

export function diffStats(oldContent: string, newContent: string): { additions: number; removals: number } {
  const parts = diffArrays(splitLines(oldContent), splitLines(newContent));
  let additions = 0;
  let removals = 0;
  for (const part of parts) {
    if (part.added) additions += part.value.length;
    else if (part.removed) removals += part.value.length;
  }
  return { additions, removals };
}

export interface TurnReview {
  files: ReviewFile[];
  diffs: Record<string, ReviewDiff>;
}

/**
 * The files a chat's edits changed, for the last turn or the whole session.
 * Each file keeps the content before its first edit and after its last one,
 * which is what the diff draws.
 */
export function reviewFromMessages(messages: Message[], root: string, lastTurnOnly = true): TurnReview {
  const turns = buildTurns(messages);
  const scope = lastTurnOnly ? turns.slice(-1) : turns;
  const byPath = new Map<string, { path: string; oldContent: string; newContent: string }>();
  for (const turn of scope) {
    for (const { call, result } of toolCalls(turn.steps)) {
      const cat = category(call.name);
      if ((cat !== "edit" && cat !== "write") || !result || result.is_error) continue;
      const raw = toolFile(call);
      if (!raw) continue;
      const path = toProjectPath(raw, root);
      if (!path) continue;
      const meta = toolMeta(result);
      let before = meta.old_content;
      let after = meta.new_content;
      if (before === undefined && after === undefined && cat === "write") {
        try {
          const input = JSON.parse(call.input) as Record<string, unknown>;
          if (typeof input.content === "string") {
            before = "";
            after = input.content;
          }
        } catch {
          // A call still streaming has no complete input yet.
        }
      }
      if (before === undefined && after === undefined) continue;
      before ??= "";
      after ??= "";
      const entry = byPath.get(path);
      if (!entry) byPath.set(path, { path, oldContent: before, newContent: after });
      else entry.newContent = after;
    }
  }
  const diffs: Record<string, ReviewDiff> = {};
  const files: ReviewFile[] = [];
  for (const entry of byPath.values()) {
    if (entry.oldContent === entry.newContent) continue;
    const stats = diffStats(entry.oldContent, entry.newContent);
    diffs[entry.path] = { oldContent: entry.oldContent, newContent: entry.newContent };
    files.push({
      path: entry.path,
      status: entry.oldContent === "" ? "added" : "modified",
      additions: stats.additions,
      removals: stats.removals,
    });
  }
  return { files, diffs };
}

/** Lightweight totals of lines edited across a session's edit/write tool results. */
export function sessionDiffStats(messages: Message[] | undefined): { files: number; additions: number; removals: number } {
  if (!messages || messages.length === 0) return { files: 0, additions: 0, removals: 0 };
  const calls = new Map<string, { name: string; input: string }>();
  const touched = new Set<string>();
  let additions = 0;
  let removals = 0;
  for (const m of messages) {
    for (const p of m.parts) {
      if (p.type === "tool_call") {
        calls.set(p.data.id, { name: p.data.name, input: p.data.input });
      }
    }
  }
  for (const m of messages) {
    for (const p of m.parts) {
      if (p.type !== "tool_result" || p.data.is_error) continue;
      const call = calls.get(p.data.tool_call_id);
      if (!call) continue;
      const cat = category(call.name);
      if (cat !== "edit" && cat !== "write") continue;
      const meta = toolMeta(p.data);
      const rawFile = toolFile({ id: p.data.tool_call_id, name: call.name, input: call.input });
      if (rawFile) touched.add(rawFile.replaceAll("\\", "/").toLowerCase());
      if (meta.additions || meta.removals) {
        additions += meta.additions ?? 0;
        removals += meta.removals ?? 0;
      } else if (meta.old_content !== undefined || meta.new_content !== undefined) {
        const stats = diffStats(meta.old_content ?? "", meta.new_content ?? "");
        additions += stats.additions;
        removals += stats.removals;
      }
    }
  }
  return { files: touched.size, additions, removals };
}

// ---- Change kinds and order -------------------------------------------------

export type ChangeKind = "add" | "del" | "mix";

/** Each changed file's kind, rolled up on its ancestor folders. */
export function kindsOf(files: readonly { path: string; status: ReviewStatus }[]): Record<string, ChangeKind> {
  const out: Record<string, ChangeKind> = {};
  for (const f of files) {
    const kind: ChangeKind = f.status === "added" ? "add" : f.status === "deleted" ? "del" : "mix";
    out[f.path] = kind;
    const parts = f.path.split("/");
    let dir = "";
    for (let i = 0; i < parts.length - 1; i++) {
      dir = dir === "" ? parts[i]! : `${dir}/${parts[i]}`;
      const was = out[dir];
      out[dir] = was == null || was === kind ? kind : "mix";
    }
  }
  return out;
}

/** Without `mix`: only added and deleted paths carry a letter. */
export function marksOf(kinds: Record<string, ChangeKind>): Record<string, ChangeKind> {
  const out: Record<string, ChangeKind> = {};
  for (const [path, kind] of Object.entries(kinds)) {
    if (kind !== "mix") out[path] = kind;
  }
  return out;
}

/** Depth first, folders before their sibling files, each by name. */
export function sortedPaths(paths: readonly string[]): string[] {
  interface Node {
    name: string;
    path: string;
    file: boolean;
  }
  const nodes = new Map<string, Node>();
  for (const p of paths) {
    const parts = p.split("/");
    let path = "";
    for (let i = 0; i < parts.length; i++) {
      const name = parts[i]!;
      path = path === "" ? name : `${path}/${name}`;
      if (!nodes.has(path)) nodes.set(path, { name, path, file: i === parts.length - 1 });
    }
  }
  const children = new Map<string, Node[]>();
  for (const node of nodes.values()) {
    const slash = node.path.lastIndexOf("/");
    const parent = slash !== -1 ? node.path.slice(0, slash) : "";
    let list = children.get(parent);
    if (!list) {
      list = [];
      children.set(parent, list);
    }
    list.push(node);
  }
  for (const list of children.values()) {
    list.sort((a, b) => {
      if (a.file !== b.file) return a.file ? 1 : -1;
      return a.name < b.name ? -1 : a.name > b.name ? 1 : 0;
    });
  }
  const out: string[] = [];
  const walk = (parent: string) => {
    const list = children.get(parent);
    if (!list) return;
    for (const node of list) {
      if (node.file) out.push(node.path);
      else walk(node.path);
    }
  };
  walk("");
  return out;
}

// ---- The workspace tree ------------------------------------------------------

export interface FileNode {
  name: string;
  path: string;
  dir: boolean;
  children?: FileNode[];
}

export function buildFileTree(paths: readonly string[]): FileNode[] {
  const root: FileNode = { name: "", path: "", dir: true, children: [] };
  const nodes = new Map<string, FileNode>([["", root]]);
  for (const p of paths) {
    const parts = p.split("/").filter(Boolean);
    let cur = root;
    let acc = "";
    for (let i = 0; i < parts.length; i++) {
      const name = parts[i]!;
      acc = acc ? `${acc}/${name}` : name;
      const isDir = i < parts.length - 1;
      let node = nodes.get(acc);
      if (!node) {
        node = { name, path: acc, dir: isDir, children: isDir ? [] : undefined };
        nodes.set(acc, node);
        cur.children!.push(node);
      } else if (isDir) {
        // A path can be both listed and the parent of another (a file and a
        // folder sharing a name); it becomes a folder for the tree's sake.
        node.dir = true;
        node.children ??= [];
      }
      cur = node;
      if (isDir) cur.children ??= [];
    }
  }
  const sort = (node: FileNode) => {
    if (!node.children) return;
    node.children.sort((a, b) => {
      if (a.dir !== b.dir) return a.dir ? -1 : 1;
      return a.name < b.name ? -1 : a.name > b.name ? 1 : 0;
    });
    node.children.forEach(sort);
  };
  sort(root);
  return root.children ?? [];
}

export function pathScore(file: string, query: string): number {
  const lower = file.toLowerCase();
  const base = baseOf(lower);
  const q = query.toLowerCase();
  if (base === q) return 1000;
  if (base.startsWith(q)) return 800 - base.length;
  if (base.includes(q)) return 600 - base.length;
  if (lower.includes(q)) return 400 - Math.floor(lower.length / 4);
  let at = 0;
  for (const ch of q) {
    const i = lower.indexOf(ch, at);
    if (i < 0) return 0;
    at = i + ch.length;
  }
  return Math.max(1, 200 - Math.floor(lower.length / 2));
}

/** Paths whose text holds the query, best match first. */
export function filterPaths(paths: readonly string[], query: string, limit = 80): string[] {
  const q = query.trim().toLowerCase();
  if (!q) return [];
  const hits: { path: string; score: number; at: number }[] = [];
  for (let i = 0; i < paths.length; i++) {
    const path = paths[i]!;
    const score = pathScore(path, q);
    if (score > 0) hits.push({ path, score, at: i });
  }
  hits.sort((a, b) => b.score - a.score || a.at - b.at);
  return hits.slice(0, limit).map((h) => h.path);
}

/** Keeps the end of a long path, starting with an ellipsis: "…/thread/ReviewPanel.tsx". */
export function shortenPath(path: string, max = 38): string {
  if (path.length <= max) return path;
  return `...${path.slice(-(max - 3))}`;
}

// ---- One file's diff ---------------------------------------------------------

export interface DiffSeg {
  text: string;
  mark: boolean;
}

export interface DiffRow {
  kind: "ctx" | "del" | "add" | "gap";
  key?: string;
  oldNo?: number;
  newNo?: number;
  text?: string;
  segs?: DiffSeg[];
  count?: number;
  hidden?: DiffRow[];
}

export interface SplitLine {
  no?: number;
  text: string;
  segs?: DiffSeg[];
  kind: "ctx" | "del" | "add";
}

export interface SplitRow {
  type: "ctx" | "change" | "gap";
  key?: string;
  row?: DiffRow;
  left?: SplitLine | null;
  right?: SplitLine | null;
}

export const DIFF_CONTEXT = 4;

/** Word-level marks for a changed line pair, or null when nothing is worth marking. */
export function intralineDiff(oldLine: string, newLine: string): { del: DiffSeg[]; add: DiffSeg[] } | null {
  if (oldLine === newLine) return null;
  if (oldLine === "" || newLine === "") return null;
  const parts = diffWordsWithSpace(oldLine, newLine);
  let common = 0;
  for (const part of parts) {
    if (!part.added && !part.removed) common += part.value.length;
  }
  const ratio = (2 * common) / (oldLine.length + newLine.length);
  if (ratio < 0.25) {
    return { del: [{ text: oldLine, mark: true }], add: [{ text: newLine, mark: true }] };
  }
  const del: DiffSeg[] = [];
  const add: DiffSeg[] = [];
  const push = (into: DiffSeg[], text: string, mark: boolean) => {
    if (!text) return;
    const last = into[into.length - 1];
    if (last && last.mark === mark) last.text += text;
    else into.push({ text, mark });
  };
  for (const part of parts) {
    if (part.removed) push(del, part.value, true);
    else if (part.added) push(add, part.value, true);
    else {
      push(del, part.value, false);
      push(add, part.value, false);
    }
  }
  return { del, add };
}

function makeGap(hidden: DiffRow[]): DiffRow {
  const first = hidden[0];
  const last = hidden[hidden.length - 1];
  return {
    kind: "gap",
    key: `g${first?.oldNo ?? 0}-${last?.oldNo ?? 0}-${hidden.length}`,
    count: hidden.length,
    hidden,
  };
}

function rawRows(oldLines: string[], newLines: string[]): DiffRow[] {
  const parts = diffArrays(oldLines, newLines);
  const rows: DiffRow[] = [];
  let oi = 0;
  let ni = 0;
  for (const part of parts) {
    if (!part.added && !part.removed) {
      for (const text of part.value) {
        rows.push({ kind: "ctx", oldNo: ++oi, newNo: ++ni, text });
      }
    } else if (part.removed) {
      for (const text of part.value) rows.push({ kind: "del", oldNo: ++oi, text });
    } else {
      for (const text of part.value) rows.push({ kind: "add", newNo: ++ni, text });
    }
  }
  // Pair the deleted and added lines of each change block to mark the words
  // that actually differ.
  let i = 0;
  while (i < rows.length) {
    const first = rows[i]!;
    if (first.kind === "ctx") {
      i++;
      continue;
    }
    let j = i;
    const dels: DiffRow[] = [];
    const adds: DiffRow[] = [];
    while (j < rows.length && (rows[j]!.kind === "del" || rows[j]!.kind === "add")) {
      if (rows[j]!.kind === "del") dels.push(rows[j]!);
      else adds.push(rows[j]!);
      j++;
    }
    const pairs = Math.min(dels.length, adds.length);
    for (let k = 0; k < pairs; k++) {
      const marks = intralineDiff(dels[k]!.text ?? "", adds[k]!.text ?? "");
      if (marks) {
        dels[k]!.segs = marks.del;
        adds[k]!.segs = marks.add;
      }
    }
    i = j;
  }
  return rows;
}

function collapseRows(rows: DiffRow[], context: number): DiffRow[] {
  if (!rows.some((r) => r.kind !== "ctx")) return rows;
  const out: DiffRow[] = [];
  let i = 0;
  while (i < rows.length) {
    const row = rows[i]!;
    if (row.kind !== "ctx") {
      out.push(row);
      i++;
      continue;
    }
    let j = i;
    while (j < rows.length && rows[j]!.kind === "ctx") j++;
    const run = rows.slice(i, j);
    const atStart = i === 0;
    const atEnd = j === rows.length;
    const keep = context * (atStart || atEnd ? 1 : 2);
    if (run.length <= keep || context <= 0) {
      out.push(...run);
    } else if (atStart) {
      out.push(makeGap(run.slice(0, run.length - context)));
      out.push(...run.slice(run.length - context));
    } else if (atEnd) {
      out.push(...run.slice(0, context));
      out.push(makeGap(run.slice(context)));
    } else {
      out.push(...run.slice(0, context));
      out.push(makeGap(run.slice(context, run.length - context)));
      out.push(...run.slice(run.length - context));
    }
    i = j;
  }
  return out;
}

/** The rows of a file's diff; `collapse` folds unchanged stretches beyond the context. */
export function buildDiff(oldContent: string, newContent: string, collapse: boolean, context = DIFF_CONTEXT): DiffRow[] {
  const rows = rawRows(splitLines(oldContent), splitLines(newContent));
  return collapse ? collapseRows(rows, context) : rows;
}

/** Replaces the gaps the person expanded with the lines they hide. */
export function flattenRows(rows: DiffRow[], revealed: ReadonlySet<string>): DiffRow[] {
  if (revealed.size === 0) return rows;
  const out: DiffRow[] = [];
  for (const row of rows) {
    if (row.kind === "gap" && row.key && revealed.has(row.key)) out.push(...(row.hidden ?? []));
    else out.push(row);
  }
  return out;
}

/** Side-by-side rows: context on both sides, a change block paired line by line. */
export function toSplitRows(rows: DiffRow[]): SplitRow[] {
  const out: SplitRow[] = [];
  let i = 0;
  while (i < rows.length) {
    const row = rows[i]!;
    if (row.kind === "gap") {
      out.push({ type: "gap", key: row.key, row });
      i++;
      continue;
    }
    if (row.kind === "ctx") {
      out.push({
        type: "ctx",
        left: { no: row.oldNo, text: row.text ?? "", kind: "ctx" },
        right: { no: row.newNo, text: row.text ?? "", kind: "ctx" },
      });
      i++;
      continue;
    }
    const dels: DiffRow[] = [];
    const adds: DiffRow[] = [];
    while (i < rows.length && (rows[i]!.kind === "del" || rows[i]!.kind === "add")) {
      if (rows[i]!.kind === "del") dels.push(rows[i]!);
      else adds.push(rows[i]!);
      i++;
    }
    const count = Math.max(dels.length, adds.length);
    for (let k = 0; k < count; k++) {
      const del = dels[k];
      const add = adds[k];
      out.push({
        type: "change",
        left: del ? { no: del.oldNo, text: del.text ?? "", segs: del.segs, kind: "del" } : null,
        right: add ? { no: add.newNo, text: add.text ?? "", segs: add.segs, kind: "add" } : null,
      });
    }
  }
  return out;
}

export interface DiffMarker {
  top: number;
  height: number;
  kind: "add" | "del";
}

/** Where the added and deleted runs sit in the file, as percentages for the overview rail. */
export function overviewMarkers(rows: readonly DiffRow[]): DiffMarker[] {
  const total = rows.length || 1;
  const marks: DiffMarker[] = [];
  let i = 0;
  while (i < rows.length) {
    const kind = rows[i]!.kind;
    if (kind !== "add" && kind !== "del") {
      i++;
      continue;
    }
    let j = i;
    while (j < rows.length && rows[j]!.kind === kind) j++;
    marks.push({ top: (i / total) * 100, height: Math.max((j - i) / total * 100, 2), kind });
    i = j;
  }
  return marks;
}
