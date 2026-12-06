// Session swarm state: polling status, starting/stopping via the gateway, and
// inline API errors per session.

import { create } from "zustand";
import { http } from "../api/http";
import { getSwarmStatus, setSwarmTask } from "../api/swarm";
import type { Session, SwarmStatus } from "../api/types";
import { t } from "../lib/i18n";
import { useApp } from "./app";
import { usePanel } from "./panel";

interface SwarmState {
  status: Record<string, SwarmStatus>;
  loading: Record<string, boolean>;
  busy: Record<string, boolean>;
  error: Record<string, string>;

  refresh(sessionId?: string): Promise<SwarmStatus | null>;
  start(task: string, sessionId?: string): Promise<string | null>;
  stop(sessionId?: string): Promise<boolean>;
  clearError(sessionId?: string): void;
}

const errorMessage = (err: unknown): string => (err instanceof Error ? err.message : String(err));

const normalizeStatus = (raw: SwarmStatus): SwarmStatus => ({
  active: !!raw.active,
  task: raw.task,
  started_at: raw.started_at,
  members: raw.members ?? [],
  workers: raw.workers ?? [],
  messages: raw.messages ?? [],
  alerts: raw.alerts ?? [],
});

export const useSwarm = create<SwarmState>((set, get) => ({
  status: {},
  loading: {},
  busy: {},
  error: {},

  async refresh(into) {
    const app = useApp.getState();
    const workspaceId = app.workspace?.id ?? "";
    const sid = into ?? app.currentId ?? "";
    if (!workspaceId || !sid) return null;
    set((s) => ({ loading: { ...s.loading, [sid]: true } }));
    try {
      const next = normalizeStatus(await getSwarmStatus(workspaceId, sid));
      set((s) => ({
        status: { ...s.status, [sid]: next },
        loading: { ...s.loading, [sid]: false },
        error: { ...s.error, [sid]: "" },
      }));
      return next;
    } catch (err) {
      set((s) => ({
        loading: { ...s.loading, [sid]: false },
        error: { ...s.error, [sid]: errorMessage(err) },
      }));
      return null;
    }
  },

  async start(task, into) {
    const clean = task.trim();
    if (!clean) return null;
    const app = useApp.getState();
    const workspaceId = app.workspace?.id ?? "";
    let sid = into ?? app.currentId ?? "";
    if (!workspaceId) {
      const msg = t("swarm.noWorkspace");
      set((s) => ({ error: { ...s.error, [sid]: msg } }));
      throw new Error(msg);
    }
    set((s) => ({
      busy: { ...s.busy, [sid]: true },
      error: { ...s.error, [sid]: "" },
    }));
    try {
      if (!sid) {
        const session = await http.post<Session>(`/api/workspaces/${encodeURIComponent(workspaceId)}/sessions`, {});
        sid = session.id;
        useApp.setState((s) => ({
          currentId: session.id,
          messages: { ...s.messages, [session.id]: [] },
          sessions: [session, ...s.sessions.filter((x) => x.id !== session.id)],
        }));
        set((s) => ({
          busy: { ...s.busy, "": false, [sid]: true },
          error: { ...s.error, "": "", [sid]: "" },
        }));
      }
      await setSwarmTask(workspaceId, sid, clean);
      set((s) => ({
        busy: { ...s.busy, [sid]: false },
        error: { ...s.error, [sid]: "" },
        status: {
          ...s.status,
          [sid]: {
            ...(s.status[sid] ?? { members: [], workers: [], messages: [], alerts: [] }),
            active: true,
            task: clean,
          },
        },
      }));
      usePanel.getState().openTool("swarm");
      void get().refresh(sid);
      return sid;
    } catch (err) {
      const msg = errorMessage(err);
      set((s) => ({
        busy: { ...s.busy, "": false, [sid]: false },
        error: { ...s.error, [sid]: msg },
      }));
      throw err;
    }
  },

  async stop(into) {
    const app = useApp.getState();
    const workspaceId = app.workspace?.id ?? "";
    const sid = into ?? app.currentId ?? "";
    if (!workspaceId) {
      set((s) => ({ error: { ...s.error, [sid]: t("swarm.noWorkspace") } }));
      return false;
    }
    if (!sid) {
      set((s) => ({ error: { ...s.error, "": t("swarm.noSession") } }));
      return false;
    }
    set((s) => ({
      busy: { ...s.busy, [sid]: true },
      error: { ...s.error, [sid]: "" },
    }));
    try {
      await setSwarmTask(workspaceId, sid, "");
      set((s) => ({
        busy: { ...s.busy, [sid]: false },
        error: { ...s.error, [sid]: "" },
        status: s.status[sid] ? { ...s.status, [sid]: { ...s.status[sid], active: false } } : s.status,
      }));
      void get().refresh(sid);
      return true;
    } catch (err) {
      set((s) => ({
        busy: { ...s.busy, [sid]: false },
        error: { ...s.error, [sid]: errorMessage(err) },
      }));
      return false;
    }
  },

  clearError(into) {
    const sid = into ?? useApp.getState().currentId ?? "";
    set((s) => ({ error: { ...s.error, [sid]: "" } }));
  },
}));
