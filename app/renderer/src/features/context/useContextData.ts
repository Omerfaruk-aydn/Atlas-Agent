// Shared context-window data for the composer meter, the Context tab and the
// tab label's ring. The snapshot is derived from the loaded messages and the
// provider-reported session total.

import { useEffect, useRef, useState } from "react";
import { http } from "../../api/http";
import type { Message } from "../../api/types";
import { buildContextSnapshot, emptyContextSnapshot, type ContextSnapshot, type ContextWirePayload } from "../../lib/context";
import { useApp } from "../../stores/app";

const NO_MESSAGES: Message[] = [];

interface WireMemo {
  key: string;
  wire: ContextWirePayload | null;
}

const wireCache = new Map<string, WireMemo>();

function hasWireContent(payload: ContextWirePayload | null | undefined): payload is ContextWirePayload {
  return !!payload && ((payload.system?.length ?? 0) > 0 || (payload.tools?.length ?? 0) > 0);
}

/** Raw system and tool content captured from the session's last request. */
function useWirePayload(sessionId: string | null, key: string): ContextWirePayload | null {
  const wid = useApp((s) => s.workspace?.id ?? "");
  const [state, setState] = useState<{ sid: string; key: string; wire: ContextWirePayload | null }>(() => ({
    sid: sessionId ?? "",
    key,
    wire: sessionId ? (wireCache.get(sessionId)?.wire ?? null) : null,
  }));

  useEffect(() => {
    if (!sessionId || !wid) return;
    const cached = wireCache.get(sessionId);
    if (cached && cached.key === key) {
      setState((prev) => (prev.sid === sessionId && prev.key === key && prev.wire === cached.wire ? prev : { sid: sessionId, key, wire: cached.wire }));
      return;
    }
    let cancelled = false;
    http
      .get<ContextWirePayload>(`/api/workspaces/${encodeURIComponent(wid)}/sessions/${encodeURIComponent(sessionId)}/context`)
      .then((payload) => {
        const wire = hasWireContent(payload) ? payload : null;
        wireCache.set(sessionId, { key, wire });
        if (!cancelled) setState({ sid: sessionId, key, wire });
      })
      .catch(() => {
        if (!cancelled) setState({ sid: sessionId, key, wire: cached?.wire ?? null });
      });
    return () => {
      cancelled = true;
    };
  }, [sessionId, wid, key]);

  if (state.sid !== sessionId || state.key !== key) return wireCache.get(sessionId ?? "")?.wire ?? null;
  return state.wire;
}

// Streaming updates arrive every frame; pricing the whole conversation on
// each one is wasted work. The snapshot refreshes at a calm pace and the ring
// and Context page still read as live.
const SNAPSHOT_INTERVAL_MS = 150;

interface SnapshotMemo {
  messages: Message[];
  used: number;
  limit: number;
  wire: ContextWirePayload | null;
  snapshot: ContextSnapshot;
}

const snapshotCache = new Map<string, SnapshotMemo>();

/** One snapshot per session and input, shared by the header ring and the tab. */
function snapshotFor(sid: string, messages: Message[], used: number, limit: number, wire: ContextWirePayload | null): ContextSnapshot {
  const hit = snapshotCache.get(sid);
  if (hit && hit.messages === messages && hit.used === used && hit.limit === limit && hit.wire === wire) return hit.snapshot;
  const snapshot = sid ? buildContextSnapshot({ sid, messages, used, limit, wire }) : emptyContextSnapshot("", limit);
  snapshotCache.delete(sid);
  snapshotCache.set(sid, { messages, used, limit, wire, snapshot });
  if (snapshotCache.size > 32) {
    const oldest = snapshotCache.keys().next().value;
    if (oldest !== undefined) snapshotCache.delete(oldest);
  }
  return snapshot;
}

function useSnapshot(sessionId: string | null, messages: Message[], used: number, limit: number, wire: ContextWirePayload | null): ContextSnapshot {
  const sid = sessionId ?? "";
  const latest = useRef({ sid, messages, used, limit, wire });
  latest.current = { sid, messages, used, limit, wire };
  const [state, setState] = useState(() => ({ sid, snapshot: snapshotFor(sid, messages, used, limit, wire) }));
  const lastAt = useRef(0);
  const timer = useRef(0);
  const activeSid = useRef(sid);

  useEffect(() => {
    const now = performance.now();
    const switched = activeSid.current !== sid;
    if (switched) {
      activeSid.current = sid;
      if (timer.current) {
        window.clearTimeout(timer.current);
        timer.current = 0;
      }
      lastAt.current = 0;
    }
    const run = () => {
      timer.current = 0;
      lastAt.current = performance.now();
      const next = latest.current;
      const snapshot = snapshotFor(next.sid, next.messages, next.used, next.limit, next.wire);
      setState((prev) => (prev.sid === next.sid && prev.snapshot === snapshot ? prev : { sid: next.sid, snapshot }));
    };
    const wait = Math.max(0, SNAPSHOT_INTERVAL_MS - (now - lastAt.current));
    if (wait === 0) run();
    else if (!timer.current) timer.current = window.setTimeout(run, wait);
  }, [sid, messages, used, limit, wire]);

  useEffect(
    () => () => {
      if (timer.current) window.clearTimeout(timer.current);
    },
    [],
  );

  // A new session must not paint its first frame with the previous one's numbers.
  return state.sid === sid ? state.snapshot : snapshotFor(sid, messages, used, limit, wire);
}

function currentWindowSize(state: ReturnType<typeof useApp.getState>): number {
  const current = state.catalog?.active ?? state.catalog?.selected?.large;
  return state.catalog?.providers?.find((p) => p.id === current?.provider)?.models.find((m) => m.id === current?.model)?.context_window ?? 0;
}

export function useContextData() {
  const sessionId = useApp((s) => s.currentId);
  const session = useApp((s) => (s.currentId ? (s.sessions.find((x) => x.id === s.currentId) ?? s.sideChats.find((x) => x.id === s.currentId) ?? null) : null));
  const messages = useApp((s) => (s.currentId ? s.messages[s.currentId] : undefined)) ?? NO_MESSAGES;
  const limit = useApp(currentWindowSize);
  const used = session ? session.prompt_tokens + session.completion_tokens : 0;
  const wire = useWirePayload(sessionId, String(used));
  const snapshot = useSnapshot(sessionId, messages, used, limit, wire);
  return { sessionId, session, messages, loaded: messages !== NO_MESSAGES, snapshot, used, limit };
}

export function useContextUsageFor(sessionId: string | null) {
  const session = useApp((s) => (sessionId ? (s.sessions.find((x) => x.id === sessionId) ?? s.sideChats.find((x) => x.id === sessionId) ?? null) : null));
  const messages = useApp((s) => (sessionId ? (s.messages[sessionId] ?? NO_MESSAGES) : NO_MESSAGES));
  const windowSize = useApp(currentWindowSize);
  const used = session ? session.prompt_tokens + session.completion_tokens : 0;
  const wire = useWirePayload(sessionId, String(used));
  const snapshot = useSnapshot(sessionId, messages, used, windowSize, wire);
  return { session, messages, windowSize, used, snapshot };
}
