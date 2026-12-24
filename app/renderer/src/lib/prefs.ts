// What the app remembers about how it is used. It lives in the main process,
// because the gateway's port, and with it this page's origin, changes on every
// start.

export interface UIPrefs {
  sidebarOpen: boolean;
  sidebarW: number;
  /** The side panel, by project (see lib/panel.ts). */
  panels: Record<string, unknown>;
  /** Sites opened in the panel browser, newest first. */
  recentSites: unknown[];
  pinned: string[];
  archived: string[];
  foldTurns: boolean;
  showThinking: boolean;
  notifyDone: boolean;
  notifyPermission: boolean;
  notifyQuestion: boolean;
  notifySound: boolean;
  /** Minimum run length, in seconds, before a finished background run notifies. */
  notifyDoneMinSeconds: number;
  lang: "system" | "tr" | "en";
  onboarded: boolean;
  /** Keys the person changed, by shortcut id. */
  shortcuts: Record<string, string[]>;
  recentModels: string[];
}

export const defaultUI: UIPrefs = {
  sidebarOpen: true,
  sidebarW: 264,
  panels: {},
  recentSites: [],
  pinned: [],
  archived: [],
  foldTurns: true,
  showThinking: true,
  notifyDone: true,
  notifyPermission: true,
  notifyQuestion: true,
  notifySound: true,
  notifyDoneMinSeconds: 30,
  lang: "system",
  onboarded: false,
  shortcuts: {},
  recentModels: [],
};

export function loadUI(): UIPrefs {
  type Saved = Partial<UIPrefs> & { notifyWait?: boolean };
  const saved = (window.__atlasBoot?.ui ?? {}) as Saved;
  const merged: UIPrefs = { ...defaultUI, ...saved };
  // Older builds kept a single "needs you" switch. Carry it forward when
  // neither granular switch has been saved yet.
  if (saved.notifyPermission === undefined && saved.notifyQuestion === undefined && typeof saved.notifyWait === "boolean") {
    merged.notifyPermission = saved.notifyWait;
    merged.notifyQuestion = saved.notifyWait;
  }
  if (!Number.isFinite(merged.notifyDoneMinSeconds) || merged.notifyDoneMinSeconds < 0) {
    merged.notifyDoneMinSeconds = defaultUI.notifyDoneMinSeconds;
  }
  delete (merged as Saved).notifyWait;
  return merged;
}
