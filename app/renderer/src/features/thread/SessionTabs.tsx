// Parallel session tabs strip (OpenCode / Codex style): keeps open chats one
// click or Ctrl+Tab away with live busy / waiting / unread indicators.

import { useEffect, useMemo, useState } from "react";
import type { Session } from "../../api/types";
import { t } from "../../lib/i18n";
import { IconClose, IconPin, IconPlus } from "../../primitives/icons";
import { RightClick } from "../../primitives/ui";
import { useApp } from "../../stores/app";
import { useSessionTabs } from "../../stores/sessionTabs";

function SessionTab({
  session,
  active,
  canCloseOthers,
  canCloseRight,
  dragging,
  dragOver,
  onSelect,
  onClose,
  onCloseOthers,
  onCloseRight,
  onDragStart,
  onDragOver,
  onDrop,
  onDragEnd,
}: {
  session: Session;
  active: boolean;
  canCloseOthers: boolean;
  canCloseRight: boolean;
  dragging: boolean;
  dragOver: boolean;
  onSelect(): void;
  onClose(): void;
  onCloseOthers(): void;
  onCloseRight(): void;
  onDragStart(): void;
  onDragOver(): void;
  onDrop(): void;
  onDragEnd(): void;
}) {
  const busy = useApp((s) => !!s.busy[session.id]);
  const unread = useApp((s) => !!s.unread[session.id]);
  const pinned = useApp((s) => s.ui.pinned.includes(session.id));
  const togglePin = useApp((s) => s.togglePin);
  const waiting = useApp(
    (s) => s.permissions.some((p) => p.session_id === session.id) || s.questions.some((q) => q.session_id === session.id),
  );
  const title = session.title.trim() || t("sidebar.new");

  const menuItems = [
    { label: t(pinned ? "sidebar.unpin" : "sidebar.pin"), icon: <IconPin />, onSelect: () => togglePin(session.id) },
    { label: t("tabs.close"), icon: <IconClose />, onSelect: onClose },
    ...(canCloseOthers ? [{ label: t("tabs.closeOthers"), onSelect: onCloseOthers }] : []),
    ...(canCloseRight ? [{ label: t("tabs.closeRight"), onSelect: onCloseRight }] : []),
  ];

  return (
    <RightClick items={menuItems}>
      <div
        className="stab"
        data-active={active || undefined}
        data-dragging={dragging || undefined}
        data-drag-over={dragOver || undefined}
        draggable
        title={title}
        onDragStart={(e) => {
          e.dataTransfer.effectAllowed = "move";
          e.dataTransfer.setData("text/plain", session.id);
          onDragStart();
        }}
        onDragOver={(e) => {
          e.preventDefault();
          e.dataTransfer.dropEffect = "move";
          onDragOver();
        }}
        onDrop={(e) => {
          e.preventDefault();
          onDrop();
        }}
        onDragEnd={onDragEnd}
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
    </RightClick>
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
  const closeOthers = useSessionTabs((s) => s.closeOthers);
  const closeRight = useSessionTabs((s) => s.closeRight);
  const reorder = useSessionTabs((s) => s.reorder);
  const syncTabs = useSessionTabs((s) => s.sync);
  const [dragFrom, setDragFrom] = useState<string | null>(null);
  const [dragOver, setDragOver] = useState<string | null>(null);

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

  const handleCloseOthers = (id: string) => {
    closeOthers(project, id);
    if (currentId !== id) void selectSession(id);
  };

  const handleCloseRight = (id: string) => {
    const idx = visible.findIndex((s) => s.id === id);
    const curIdx = currentId ? visible.findIndex((s) => s.id === currentId) : -1;
    const next = closeRight(project, id);
    if (curIdx > idx) void selectSession(next);
  };

  return (
    <div className={variant === "titlebar" ? "stabs stabs-inline" : "stabs"} role="group" aria-label={t("tabs.label")}>
      <div className="stabs-scroll">
        {visible.map((session, i) => (
          <SessionTab
            key={session.id}
            session={session}
            active={session.id === currentId}
            canCloseOthers={visible.length > 1}
            canCloseRight={i < visible.length - 1}
            dragging={dragFrom === session.id}
            dragOver={dragOver === session.id && dragFrom !== session.id}
            onSelect={() => void selectSession(session.id)}
            onClose={() => handleClose(session.id)}
            onCloseOthers={() => handleCloseOthers(session.id)}
            onCloseRight={() => handleCloseRight(session.id)}
            onDragStart={() => setDragFrom(session.id)}
            onDragOver={() => setDragOver(session.id)}
            onDrop={() => {
              if (dragFrom && dragFrom !== session.id) reorder(project, dragFrom, session.id);
              setDragFrom(null);
              setDragOver(null);
            }}
            onDragEnd={() => {
              setDragFrom(null);
              setDragOver(null);
            }}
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
