// The row above a thread: the chat's title (double-click to rename), search,
// export, actions, the summary toggle, and a panel toggle that opens the side
// panel when it is closed.

import { useEffect, useRef, useState } from "react";
import { exportSessionMarkdown, safeExportFilename } from "../../lib/export";
import { t } from "../../lib/i18n";
import { resolveBranchLineage } from "../../lib/palette-filter";
import { useKeys } from "../../lib/shortcuts";
import { emitThread } from "../../lib/thread-bus";
import { AtlasMark, IconArchive, IconDownload, IconMore, IconPanelRight, IconPencil, IconPin, IconSearch, IconTrash } from "../../primitives/icons";
import { Menu, Modal, Tip } from "../../primitives/ui";
import { useApp } from "../../stores/app";
import { usePanel, usePanelState } from "../../stores/panel";
import { ContextMeter } from "../composer/ContextMeter";
import { SummaryButton } from "../panel/Summary";

export function ThreadHeader() {
  const workspace = useApp((s) => s.workspace);
  const sessions = useApp((s) => s.sessions);
  const session = useApp((s) => s.sessions.find((x) => x.id === s.currentId));
  const selectSession = useApp((s) => s.selectSession);
  const pinned = useApp((s) => !!s.currentId && s.ui.pinned.includes(s.currentId));
  const togglePin = useApp((s) => s.togglePin);
  const toggleArchive = useApp((s) => s.toggleArchive);
  const deleteSession = useApp((s) => s.deleteSession);
  const renameSession = useApp((s) => s.renameSession);
  const panelOpen = usePanelState().open;
  const setOpen = usePanel((s) => s.setOpen);
  const railKeys = useKeys("rail");
  const findKeys = useKeys("find");
  const [confirm, setConfirm] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const [draftTitle, setDraftTitle] = useState("");
  const renameInput = useRef<HTMLInputElement>(null);

  useEffect(() => {
    setRenaming(false);
  }, [session?.id]);

  useEffect(() => {
    if (renaming) {
      renameInput.current?.focus();
      renameInput.current?.select();
    }
  }, [renaming]);

  if (!session) return null;

  const startRename = () => {
    setDraftTitle(session.title);
    setRenaming(true);
  };

  const commitRename = () => {
    const trimmed = draftTitle.trim();
    setRenaming(false);
    if (trimmed && trimmed !== session.title) {
      void renameSession(session.id, trimmed);
    }
  };

  const exportMarkdown = async () => {
    const messages = useApp.getState().messages[session.id] ?? [];
    const md = exportSessionMarkdown(session, messages);
    const filename = safeExportFilename(session.title);
    if (window.atlas?.saveText) {
      const saved = await window.atlas.saveText(filename, md);
      if (saved) useApp.getState().toast(`${t("thread.exported")} ${saved}`);
      return;
    }
    const blob = new Blob([md], { type: "text/markdown;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = filename;
    a.click();
    URL.revokeObjectURL(url);
    useApp.getState().toast(`${t("thread.exported")} ${filename}`);
  };

  return (
    <div className="thread-head">
      <AtlasMark className="thread-head-mark" />
      {workspace?.name && (
        <>
          <span className="thread-head-project" title={workspace.name}>
            {workspace.name}
          </span>
          <span className="thread-head-sep" aria-hidden="true">/</span>
        </>
      )}
      {renaming ? (
        <input
          ref={renameInput}
          className="thread-head-rename"
          value={draftTitle}
          aria-label={t("sidebar.rename")}
          onChange={(e) => setDraftTitle(e.target.value)}
          onBlur={commitRename}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              commitRename();
            } else if (e.key === "Escape") {
              e.preventDefault();
              e.stopPropagation();
              setRenaming(false);
            }
          }}
        />
      ) : (
        <h1 className="thread-head-title" title={session.title} onDoubleClick={startRename}>
          {session.title}
        </h1>
      )}
      {(() => {
        const lineage = resolveBranchLineage(sessions, session);
        if (!lineage.parent && lineage.siblings.length <= 1) return null;
        const prev = lineage.index > 0 ? lineage.siblings[lineage.index - 1] : undefined;
        const next = lineage.index < lineage.siblings.length - 1 ? lineage.siblings[lineage.index + 1] : undefined;
        return (
          <div className="branch-lineage">
            {lineage.parent && (
              <button type="button" className="branch-lineage-btn" title={lineage.parent.title} onClick={() => void selectSession(lineage.parent!.id)}>
                ← {t("branch.parent")}
              </button>
            )}
            {lineage.siblings.length > 1 && (
              <span className="branch-sibling-nav">
                <button type="button" className="branch-lineage-arrow" disabled={!prev} aria-label={t("rv.prevFile")} onClick={() => prev && void selectSession(prev.id)}>
                  ‹
                </button>
                <span className="branch-sibling-count">
                  {lineage.index + 1} / {lineage.siblings.length}
                </span>
                <button type="button" className="branch-lineage-arrow" disabled={!next} aria-label={t("rv.nextFile")} onClick={() => next && void selectSession(next.id)}>
                  ›
                </button>
              </span>
            )}
          </div>
        );
      })()}
      <ContextMeter sessionId={session.id} />
      <Tip label={t("find.label")} keys={findKeys}>
        <button type="button" className="icon-button" aria-label={t("find.label")} onClick={() => emitThread("find")}>
          <IconSearch />
        </button>
      </Tip>
      <Menu
        side="bottom"
        align="end"
        trigger={
          <button type="button" className="icon-button" aria-label={t("thread.actions")}>
            <IconMore />
          </button>
        }
        items={[
          { label: t("sidebar.rename"), icon: <IconPencil />, onSelect: startRename },
          { label: t("thread.exportMd"), icon: <IconDownload />, onSelect: () => void exportMarkdown() },
          { label: t(pinned ? "thread.unpin" : "thread.pin"), icon: <IconPin />, onSelect: () => togglePin(session.id) },
          { label: t("thread.archive"), icon: <IconArchive />, onSelect: () => toggleArchive(session.id) },
          { label: t("thread.delete"), icon: <IconTrash />, danger: true, onSelect: () => setConfirm(true) },
        ]}
      />
      <SummaryButton />
      {!panelOpen && (
        <Tip label={t("panel.open")} keys={railKeys}>
          <button type="button" className="icon-button panel-toggle" aria-label={t("panel.open")} onClick={() => setOpen(true)}>
            <IconPanelRight />
          </button>
        </Tip>
      )}
      <Modal open={confirm} onClose={() => setConfirm(false)} title={t("thread.deleteTitle")} description={t("thread.deleteBody")} className="modal-sm">
        <div className="modal-actions">
          <button type="button" className="button" onClick={() => setConfirm(false)}>
            {t("common.cancel")}
          </button>
          <button
            type="button"
            className="button"
            data-variant="primary"
            onClick={() => {
              setConfirm(false);
              void deleteSession(session.id);
            }}
          >
            {t("thread.delete")}
          </button>
        </div>
      </Modal>
    </div>
  );
}
