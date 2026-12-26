// Line-level review comments attached to diffs, persisted per workspace in
// sessionStorage so a reviewer can collect notes across several files and send
// them into the active chat as one structured instruction.

import { create } from "zustand";

export interface DiffComment {
  id: string;
  path: string;
  side: "old" | "new";
  line: number;
  text: string;
  code: string;
  createdAt: number;
}

export interface NewDiffComment {
  path: string;
  side: "old" | "new";
  line: number;
  text: string;
  code: string;
}

interface DiffCommentsState {
  workspace: string;
  comments: DiffComment[];
  hydrate(workspace: string): void;
  add(comment: NewDiffComment): DiffComment;
  update(id: string, text: string): void;
  remove(id: string): void;
  clear(path?: string): void;
}

function storageKey(workspace: string): string {
  return `atlas:diff-comments:${(workspace || "default").toLowerCase()}`;
}

function readComments(workspace: string): DiffComment[] {
  if (typeof sessionStorage === "undefined") return [];
  try {
    const raw = sessionStorage.getItem(storageKey(workspace));
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter(
      (item): item is DiffComment =>
        !!item &&
        typeof item === "object" &&
        typeof item.id === "string" &&
        typeof item.path === "string" &&
        (item.side === "old" || item.side === "new") &&
        typeof item.line === "number" &&
        typeof item.text === "string" &&
        typeof item.code === "string" &&
        typeof item.createdAt === "number",
    );
  } catch {
    return [];
  }
}

function writeComments(workspace: string, comments: DiffComment[]) {
  if (typeof sessionStorage === "undefined") return;
  try {
    if (comments.length === 0) sessionStorage.removeItem(storageKey(workspace));
    else sessionStorage.setItem(storageKey(workspace), JSON.stringify(comments));
  } catch {
    // Storage quota or private mode keeps comments in memory only.
  }
}

let commentSeq = 0;

function makeId(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  return `dc-${Date.now()}-${++commentSeq}`;
}

export const useDiffComments = create<DiffCommentsState>((set, get) => ({
  workspace: "",
  comments: [],

  hydrate(workspace) {
    if (get().workspace === workspace) return;
    set({ workspace, comments: readComments(workspace) });
  },

  add(input) {
    const comment: DiffComment = {
      id: makeId(),
      path: input.path,
      side: input.side,
      line: input.line,
      text: input.text.trim(),
      code: input.code,
      createdAt: Date.now(),
    };
    const next = [...get().comments, comment];
    writeComments(get().workspace, next);
    set({ comments: next });
    return comment;
  },

  update(id, text) {
    const trimmed = text.trim();
    if (!trimmed) {
      get().remove(id);
      return;
    }
    const next = get().comments.map((c) => (c.id === id ? { ...c, text: trimmed } : c));
    writeComments(get().workspace, next);
    set({ comments: next });
  },

  remove(id) {
    const next = get().comments.filter((c) => c.id !== id);
    writeComments(get().workspace, next);
    set({ comments: next });
  },

  clear(path) {
    const next = path ? get().comments.filter((c) => c.path !== path) : [];
    writeComments(get().workspace, next);
    set({ comments: next });
  },
}));

/** Formats diff review comments into a single prompt grouped by file path. */
export function formatDiffCommentsPrompt(comments: DiffComment[]): string {
  if (comments.length === 0) return "";
  const grouped = new Map<string, DiffComment[]>();
  for (const comment of comments) {
    const list = grouped.get(comment.path);
    if (list) list.push(comment);
    else grouped.set(comment.path, [comment]);
  }
  const sections: string[] = [
    comments.length === 1
      ? "Please address this diff review comment:"
      : `Please address these ${comments.length} diff review comments:`,
  ];
  for (const [path, list] of grouped) {
    const ordered = [...list].sort((a, b) => a.line - b.line || (a.side === b.side ? 0 : a.side === "old" ? -1 : 1));
    sections.push(`### \`${path}\``);
    for (const c of ordered) {
      const sideLabel = c.side === "old" ? " (old line)" : "";
      const lines: string[] = [`**\`${path}:${c.line}\`**${sideLabel}`];
      const snippet = c.code.replace(/\r?\n$/, "");
      if (snippet.length > 0) {
        lines.push("```", snippet, "```");
      }
      lines.push(c.text.trim());
      sections.push(lines.join("\n"));
    }
  }
  return sections.join("\n\n");
}
