// Open parallel session tabs per project, persisted in localStorage so switching
// between concurrent agent chats keeps each one immediately reachable.

import { create } from "zustand";

interface SessionTabsState {
  tabsByProject: Record<string, string[]>;
  open(project: string, sessionId: string): void;
  close(project: string, sessionId: string): string | null;
  reorder(project: string, fromId: string, toId: string): void;
  closeOthers(project: string, keepId: string): void;
  closeRight(project: string, fromId: string): string | null;
  sync(project: string, validIds: Set<string>): void;
  /** Returns tabs for a project, hydrating from localStorage on first read. */
  getTabs(project: string): string[];
}

const MAX_SESSION_TABS = 24;

function storageKey(project: string): string {
  return `atlas:session-tabs:${(project || "default").toLowerCase()}`;
}

function readTabs(project: string): string[] {
  if (typeof localStorage === "undefined") return [];
  try {
    const raw = localStorage.getItem(storageKey(project));
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const seen = new Set<string>();
    const out: string[] = [];
    for (const id of parsed) {
      if (typeof id === "string" && id && !seen.has(id)) {
        seen.add(id);
        out.push(id);
      }
    }
    return out.slice(0, MAX_SESSION_TABS);
  } catch {
    return [];
  }
}

function writeTabs(project: string, tabs: string[]) {
  if (typeof localStorage === "undefined") return;
  try {
    if (tabs.length === 0) localStorage.removeItem(storageKey(project));
    else localStorage.setItem(storageKey(project), JSON.stringify(tabs));
  } catch {
    // Private window or quota keeps tabs in memory only.
  }
}

export const useSessionTabs = create<SessionTabsState>((set, get) => ({
  tabsByProject: {},

  getTabs(project) {
    const key = project || "default";
    const existing = get().tabsByProject[key];
    if (existing) return existing;
    return readTabs(key);
  },

  open(project, sessionId) {
    if (!sessionId) return;
    const key = project || "default";
    const current = get().tabsByProject[key] ?? readTabs(key);
    if (current.includes(sessionId)) {
      if (!get().tabsByProject[key]) {
        set((s) => ({ tabsByProject: { ...s.tabsByProject, [key]: current } }));
      }
      return;
    }
    const next = [...current, sessionId].slice(-MAX_SESSION_TABS);
    writeTabs(key, next);
    set((s) => ({ tabsByProject: { ...s.tabsByProject, [key]: next } }));
  },

  close(project, sessionId) {
    const key = project || "default";
    const current = get().tabsByProject[key] ?? readTabs(key);
    const index = current.indexOf(sessionId);
    if (index === -1) return current[current.length - 1] ?? null;
    const next = current.filter((id) => id !== sessionId);
    writeTabs(key, next);
    set((s) => ({ tabsByProject: { ...s.tabsByProject, [key]: next } }));
    if (next.length === 0) return null;
    return next[Math.min(index, next.length - 1)] ?? null;
  },

  reorder(project, fromId, toId) {
    if (!fromId || !toId || fromId === toId) return;
    const key = project || "default";
    const current = (get().tabsByProject[key] ?? readTabs(key)).slice();
    const from = current.indexOf(fromId);
    const to = current.indexOf(toId);
    if (from === -1 || to === -1) return;
    const [moved] = current.splice(from, 1);
    current.splice(to, 0, moved!);
    writeTabs(key, current);
    set((s) => ({ tabsByProject: { ...s.tabsByProject, [key]: current } }));
  },

  closeOthers(project, keepId) {
    const key = project || "default";
    const current = get().tabsByProject[key] ?? readTabs(key);
    const next = current.includes(keepId) ? [keepId] : current.slice(0, 1);
    writeTabs(key, next);
    set((s) => ({ tabsByProject: { ...s.tabsByProject, [key]: next } }));
  },

  closeRight(project, fromId) {
    const key = project || "default";
    const current = get().tabsByProject[key] ?? readTabs(key);
    const index = current.indexOf(fromId);
    if (index === -1) return current[current.length - 1] ?? null;
    const next = current.slice(0, index + 1);
    writeTabs(key, next);
    set((s) => ({ tabsByProject: { ...s.tabsByProject, [key]: next } }));
    return next[next.length - 1] ?? null;
  },

  sync(project, validIds) {
    const key = project || "default";
    const current = get().tabsByProject[key] ?? readTabs(key);
    const next = current.filter((id) => validIds.has(id));
    if (next.length === current.length && get().tabsByProject[key]) return;
    writeTabs(key, next);
    set((s) => ({ tabsByProject: { ...s.tabsByProject, [key]: next } }));
  },
}));
