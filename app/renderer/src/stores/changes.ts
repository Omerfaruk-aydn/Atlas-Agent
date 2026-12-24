// The Review and Files panels' state: which changes a person is looking at,
// the project's uncommitted changes and file tree, and the shared sidebar
// preference (open state and width) both panels use.

import { create } from "zustand";
import { ApiError, http } from "../api/http";
import type { GitReviewFile } from "../api/types";
import type { ReviewDiff, ReviewFile, ReviewSource } from "../lib/changes";
import { useApp } from "./app";

export interface GitState {
  phase: "idle" | "loading" | "ready" | "no-repo" | "error";
  files: ReviewFile[];
  branch?: string;
  error?: string;
  /** Bumped whenever the file list is read again, so an open diff reloads. */
  version: number;
}

export interface SidebarPref {
  open: boolean;
  width: number;
}

export const SIDEBAR_DEFAULT = 240;
export const SIDEBAR_MIN = 200;
export const SIDEBAR_MAX = 480;

interface ChangesState {
  source: ReviewSource;
  sidebar: SidebarPref;
  git: GitState;
  tree: { phase: "idle" | "loading" | "ready" | "error"; files: string[]; error?: string };
  /** How many files the open Review tab shows, for the tab's title. */
  count: number;
  /** Git file contents by path, kept while the file list stays the same. */
  diffs: Record<string, ReviewDiff | "loading">;
  hydrate(): void;
  setSource(source: ReviewSource): void;
  setSidebar(patch: Partial<SidebarPref>): void;
  toggleSidebar(): void;
  resetSidebarWidth(): void;
  setCount(count: number): void;
  loadGit(force?: boolean): Promise<void>;
  initGit(): Promise<void>;
  loadTree(force?: boolean): Promise<void>;
  loadGitDiff(file: ReviewFile): Promise<ReviewDiff>;
  forgetDiff(path: string): void;
}

const SIDEBAR_STORAGE = "atlas:work-sidebar";

function workspacePath(): string {
  return useApp.getState().workspace?.path ?? "";
}

function sourceStorageKey(): string {
  return `atlas:review-source:${workspacePath().toLowerCase()}`;
}

function clampSidebarWidth(width: number): number {
  return Math.round(Math.min(SIDEBAR_MAX, Math.max(SIDEBAR_MIN, width)));
}

function readSidebar(): SidebarPref {
  try {
    const raw = localStorage.getItem(SIDEBAR_STORAGE);
    if (raw) {
      const data = JSON.parse(raw) as { open?: unknown; width?: unknown };
      return {
        open: data.open !== false,
        width: typeof data.width === "number" && Number.isFinite(data.width) ? clampSidebarWidth(data.width) : SIDEBAR_DEFAULT,
      };
    }
  } catch {
    // A private window keeps the default.
  }
  return { open: true, width: SIDEBAR_DEFAULT };
}

function writeSidebar(value: SidebarPref) {
  try {
    localStorage.setItem(SIDEBAR_STORAGE, JSON.stringify(value));
  } catch {
    // The preference stays for this session only.
  }
}

function readSource(): ReviewSource {
  try {
    const raw = localStorage.getItem(sourceStorageKey());
    if (raw === "git" || raw === "turn") return raw;
  } catch {
    // Falls back to the last turn.
  }
  return "turn";
}

function writeSource(source: ReviewSource) {
  try {
    localStorage.setItem(sourceStorageKey(), source);
  } catch {
    // The choice stays for this session only.
  }
}

function normalizeGitFile(file: GitReviewFile): ReviewFile {
  return {
    path: file.path.replaceAll("\\", "/"),
    status: file.status,
    origPath: file.origPath,
    additions: file.additions,
    removals: file.removals,
    binary: file.binary,
  };
}

const api = (suffix: string) => `/api/workspaces/${encodeURIComponent(useApp.getState().workspace?.id ?? "")}${suffix}`;

let lastGitAt = 0;
let gitInFlight: Promise<void> | null = null;
let lastTreeAt = 0;
let treeInFlight: Promise<void> | null = null;
let sideLoaded = false;

export const useChanges = create<ChangesState>((set, get) => ({
  source: "turn",
  sidebar: readSidebar(),
  git: { phase: "idle", files: [], version: 0 },
  tree: { phase: "idle", files: [] },
  count: 0,
  diffs: {},

  hydrate() {
    const source = readSource();
    if (!sideLoaded || get().source !== source) {
      sideLoaded = true;
      set({ source });
    }
  },

  setSource(source) {
    if (get().source === source) return;
    writeSource(source);
    set({ source });
  },

  setSidebar(patch) {
    const next = { ...get().sidebar, ...patch };
    if (patch.width !== undefined) next.width = clampSidebarWidth(patch.width);
    if (next.open === get().sidebar.open && next.width === get().sidebar.width) return;
    writeSidebar(next);
    set({ sidebar: next });
  },

  toggleSidebar() {
    get().setSidebar({ open: !get().sidebar.open });
  },

  resetSidebarWidth() {
    get().setSidebar({ width: SIDEBAR_DEFAULT });
  },

  setCount(count) {
    if (get().count !== count) set({ count });
  },

  async loadGit(force = false) {
    const project = workspacePath();
    if (!project) return;
    if (!force && get().git.phase === "ready" && Date.now() - lastGitAt < 1500) return;
    if (gitInFlight) return gitInFlight;
    set((s) => ({ git: { ...s.git, phase: s.git.files.length > 0 ? s.git.phase : "loading", error: undefined } }));
    gitInFlight = (async () => {
      try {
        const bridge = window.atlas?.gitReview;
        if (!bridge) throw new Error("This Atlas window cannot read git changes.");
        const result = await bridge(project, "git");
        lastGitAt = Date.now();
        if (!result || !result.ok) {
          const noRepo = result && "noRepo" in result && result.noRepo === true;
          set((s) => ({
            git: { phase: noRepo ? "no-repo" : "error", files: [], error: noRepo ? undefined : (result && "error" in result ? result.error : undefined) ?? "Git changes could not be read.", version: s.git.version + 1 },
            diffs: {},
          }));
          return;
        }
        const files = result.files.map(normalizeGitFile);
        set((s) => ({
          git: { phase: "ready", files, branch: result.branch, version: s.git.version + 1 },
          diffs: {},
        }));
      } catch (err) {
        set((s) => ({
          git: { phase: "error", files: [], error: err instanceof Error ? err.message : String(err), version: s.git.version + 1 },
          diffs: {},
        }));
      } finally {
        gitInFlight = null;
      }
    })();
    return gitInFlight;
  },

  async initGit() {
    const project = workspacePath();
    if (!project || !window.atlas?.gitInit) return;
    await window.atlas.gitInit(project).catch(() => undefined);
    lastGitAt = 0;
    await get().loadGit(true);
    void get().loadTree(true);
  },

  async loadTree(force = false) {
    if (!useApp.getState().workspace?.id) return;
    const phase = get().tree.phase;
    if (!force && phase === "ready" && Date.now() - lastTreeAt < 8000) return;
    if (treeInFlight) return treeInFlight;
    set((s) => ({ tree: { ...s.tree, phase: s.tree.files.length > 0 ? s.tree.phase : "loading", error: undefined } }));
    treeInFlight = (async () => {
      try {
        let files: string[];
        try {
          const result = await http.get<{ files: string[] | null }>(api("/files/tree"));
          files = result.files ?? [];
        } catch (err) {
          // A core older than the tree route still searches the project.
          if (!(err instanceof ApiError) || err.status !== 404) throw err;
          const result = await http.get<{ files: string[] | null }>(api("/files/search?limit=200&q="));
          files = result.files ?? [];
        }
        lastTreeAt = Date.now();
        set({ tree: { phase: "ready", files: files.map((f) => f.replaceAll("\\", "/")).filter(Boolean) } });
      } catch (err) {
        set({ tree: { phase: "error", files: get().tree.files, error: err instanceof Error ? err.message : String(err) } });
      } finally {
        treeInFlight = null;
      }
    })();
    return treeInFlight;
  },

  async loadGitDiff(file) {
    const cached = get().diffs[file.path];
    if (cached && cached !== "loading") return cached;
    const project = workspacePath();
    if (!project) return { oldContent: "", newContent: "", error: "No project is open." };
    set((s) => ({ diffs: { ...s.diffs, [file.path]: "loading" } }));
    const version = get().git.version;
    try {
      const bridge = window.atlas?.gitFile;
      if (!bridge) throw new Error("This Atlas window cannot read git files.");
      const result = await bridge(project, "git", file.path, file.status);
      const diff: ReviewDiff = !result || !result.ok
        ? { oldContent: "", newContent: "", error: result?.error ?? "The file could not be read." }
        : { oldContent: result.oldContent ?? "", newContent: result.newContent ?? "", binary: result.binary, tooLarge: result.tooLarge };
      if (get().git.version === version) set((s) => ({ diffs: { ...s.diffs, [file.path]: diff } }));
      return diff;
    } catch (err) {
      const diff: ReviewDiff = { oldContent: "", newContent: "", error: err instanceof Error ? err.message : String(err) };
      if (get().git.version === version) set((s) => ({ diffs: { ...s.diffs, [file.path]: diff } }));
      return diff;
    }
  },

  forgetDiff(path) {
    set((s) => {
      const diffs = { ...s.diffs };
      delete diffs[path];
      return { diffs };
    });
  },
}));
