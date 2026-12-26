// Parallel session tabs strip (OpenCode / Codex style): keeps open chats one
// click or Ctrl+Tab away with live busy / waiting / unread indicators.

import { useEffect, useMemo } from "react";
import type { Session } from "../../api/types";
import { t } from "../../lib/i18n";
import { IconClose, IconPlus } from "../../primitives/icons";
import { useApp } from "../../stores/app";
import { useSessionTabs } from "../../stores/sessionTabs";

function SessionTab({
  session,
  active,
  onSelect,
  onClose,
}: {
  session: Session;
  active: boolean;
  onSelect(): void;
  onClose(): void;
}) {
  const busy = useApp((s) => !!s.busy[session.id]);
  const unread = useApp((s) => !!s.unread[session.id]);
  const waiting = useApp(
    (s) => s.permissions.some((p) => p.session_id === session.id) || s.questions.some((q) => q.session_id === session.id),
  );
  const title = session.title.trim() || t("sidebar.new");

  return (
    <div
      className="stab"
      data-active={active || undefined}
      title={title}
      onAuxClick={(e) => {
        if (e.button === 1) {
          e.preventDefault();
          onClose();
        }
      }}
    >
      <button type="button" className="stab-main" aria-current={active ? "page" : undefined} onClick={onSelect}>
        {busy ? (
          <span className="stab-spin" aria-hidden="true" />
        ) : waiting ? (
          <span className="stab-dot" data-state="waiting" aria-hidden="true" />
        ) : unread ? (
          <span className="stab-dot" data-state="unread" aria-hidden="true" />
        ) : null}
        <span className="stab-title">{title}</span>
      </button>
      <button
        type="button"
        className="stab-close"
        aria-label={t("tabs.close")}
        title={t("tabs.close")}
        onClick={(e) => {
          e.stopPropagation();
          onClose();
        }}
      >
        <IconClose />
      </button>
    </div>
  );
}

export function SessionTabs({ variant }: { variant?: "titlebar" } = {}) {
  const project = useApp((s) => s.project || s.workspace?.path || "default");
  const sessions = useApp((s) => s.sessions);
  const currentId = useApp((s) => s.currentId);
  const selectSession = useApp((s) => s.selectSession);
  const tabsByProject = useSessionTabs((s) => s.tabsByProject);
  const openTab = useSessionTabs((s) => s.open);
  const closeTab = useSessionTabs((s) => s.close);
  const syncTabs = useSessionTabs((s) => s.sync);

  const validIds = useMemo(() => new Set(sessions.map((s) => s.id)), [sessions]);
  const sessionMap = useMemo(() => new Map(sessions.map((s) => [s.id, s])), [sessions]);

  useEffect(() => {
    if (sessions.length > 0) syncTabs(project, validIds);
  }, [project, sessions.length, validIds, syncTabs]);

  useEffect(() => {
    if (currentId) openTab(project, currentId);
  }, [project, currentId, openTab]);

  const tabIds = tabsByProject[project] ?? useSessionTabs.getState().getTabs(project);
  const visible = useMemo(
    () => tabIds.map((id) => sessionMap.get(id)).filter((s): s is Session => !!s),
    [tabIds, sessionMap],
  );

  if (visible.length === 0) return null;

  const handleClose = (id: string) => {
    const next = closeTab(project, id);
    if (currentId === id) {
      void selectSession(next);
    }
  };

  return (
    <div className={variant === "titlebar" ? "stabs stabs-inline" : "stabs"} role="group" aria-label={t("tabs.label")}>
      <div className="stabs-scroll">
        {visible.map((session) => (
          <SessionTab
            key={session.id}
            session={session}
            active={session.id === currentId}
            onSelect={() => void selectSession(session.id)}
            onClose={() => handleClose(session.id)}
          />
        ))}
      </div>
      <button
        type="button"
        className="stabs-add"
        aria-label={t("sidebar.new")}
        title={t("sidebar.new")}
        onClick={() => void selectSession(null)}
      >
        <IconPlus />
      </button>
    </div>
  );
}
