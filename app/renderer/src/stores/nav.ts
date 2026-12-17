// Page navigation for the desktop app. The workspace pages (chat, library,
// projects, scheduled, ...) are addressed by a small URL-history-backed page
// id so the sidebar, keyboard shortcuts and deep links share one source of
// truth. The chat page keeps the existing session model: it is the default
// page and renders either Home or the current conversation.

import { create } from "zustand";

export type PageId =
  | "chat"
  | "library"
  | "projects"
  | "scheduled"
  | "automations"
  | "skills"
  | "memories"
  | "sites"
  | "pull-requests"
  | "activity"
  | "plugins"
  | "pilot"
  | "settings";

export interface NavState {
  page: PageId;
  /** Sub-tab inside a page, e.g. library's "favorites". */
  tab: string;
  go(page: PageId, tab?: string): void;
  setTab(tab: string): void;
}

const PAGES: PageId[] = [
  "chat",
  "library",
  "projects",
  "scheduled",
  "automations",
  "skills",
  "memories",
  "sites",
  "pull-requests",
  "activity",
  "plugins",
  "pilot",
  "settings",
];

function pageFromLocation(): { page: PageId; tab: string } {
  if (typeof window === "undefined") return { page: "chat", tab: "" };
  const path = window.location.pathname.replace(/^\/+/, "").split("/")[0] || "chat";
  const page = (PAGES as string[]).includes(path) ? (path as PageId) : "chat";
  const tab = new URLSearchParams(window.location.search).get("tab") ?? "";
  return { page, tab };
}

function syncLocation(page: PageId, tab: string) {
  if (typeof window === "undefined" || !window.history) return;
  const path = page === "chat" ? "/" : `/${page}`;
  const query = tab ? `?tab=${encodeURIComponent(tab)}` : "";
  const next = path + query;
  if (window.location.pathname + window.location.search !== next) {
    window.history.replaceState(null, "", next);
  }
}

const initial = pageFromLocation();

export const useNav = create<NavState>((set, get) => {
  if (typeof window !== "undefined") {
    window.addEventListener("popstate", () => {
      const { page, tab } = pageFromLocation();
      set({ page, tab });
    });
  }
  return {
    page: initial.page,
    tab: initial.tab,
    go(page, tab) {
      const nextTab = tab ?? "";
      if (get().page === page && get().tab === nextTab) return;
      syncLocation(page, nextTab);
      set({ page, tab: nextTab });
    },
    setTab(tab) {
      if (get().tab === tab) return;
      syncLocation(get().page, tab);
      set({ tab });
    },
  };
});
