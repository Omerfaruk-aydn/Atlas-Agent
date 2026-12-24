// The Files tab: the project's tree with its changed files' letters in a
// resizable sidebar, and the picked file in a code view. Opening a file keeps
// it here when the person switches tabs, and names the tab after it.

import { useEffect, useMemo, useRef, useState } from "react";
import type { Message } from "../../../api/types";
import { baseOf, buildFileTree, filterPaths, kindsOf, toProjectPath, type FileNode } from "../../../lib/changes";
import { t } from "../../../lib/i18n";
import { useApp } from "../../../stores/app";
import { useChanges } from "../../../stores/changes";
import { usePanel } from "../../../stores/panel";
import { CodeView } from "./CodeView";
import { FileTree } from "./Tree";
import { WorkFrame, useWorkLayout } from "./WorkFrame";
import { FilterField, OpenInButton, ReviewMessage, SidebarMessage } from "./WorkParts";
import { IconFolderOutline } from "./icons";

const NO_MESSAGES: Message[] = [];
const openByTab = new Map<string, string>();

function openKey(root: string, tabId: string): string {
  return `atlas:files-open:${root.toLowerCase()}:${tabId}`;
}

function storedOpen(root: string, tabId: string): string {
  const memory = openByTab.get(tabId);
  if (memory !== undefined) return memory;
  try {
    return localStorage.getItem(openKey(root, tabId)) ?? "";
  } catch {
    return "";
  }
}

function rememberOpen(root: string, tabId: string, path: string) {
  if (path) openByTab.set(tabId, path);
  else openByTab.delete(tabId);
  try {
    if (path) localStorage.setItem(openKey(root, tabId), path);
    else localStorage.removeItem(openKey(root, tabId));
  } catch {
    // The open file stays for this session only.
  }
}

function ancestorsOf(path: string): string[] {
  const parts = path.split("/");
  const out: string[] = [];
  let acc = "";
  for (let i = 0; i < parts.length - 1; i++) {
    acc = acc === "" ? parts[i]! : `${acc}/${parts[i]}`;
    out.push(acc);
  }
  return out;
}

export function Files({ tabId }: { tabId: string }) {
  const workspace = useApp((s) => s.workspace);
  const root = workspace?.path ?? "";
  const messages = useApp((s) => (s.currentId ? (s.messages[s.currentId] ?? NO_MESSAGES) : NO_MESSAGES));
  const target = usePanel((s) => s.fileTarget);
  const setTabTitle = usePanel((s) => s.setTabTitle);
  const sidebarOpen = useChanges((s) => s.sidebar.open);
  const tree = useChanges((s) => s.tree);
  const git = useChanges((s) => s.git);
  const loadTree = useChanges((s) => s.loadTree);
  const loadGit = useChanges((s) => s.loadGit);

  const [open, setOpen] = useState(() => storedOpen(useApp.getState().workspace?.path ?? "", tabId));
  const [query, setQuery] = useState("");
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set(ancestorsOf(storedOpen(useApp.getState().workspace?.path ?? "", tabId))));
  const mainRef = useRef<HTMLDivElement>(null);
  const layout = useWorkLayout();

  useEffect(() => {
    useChanges.getState().hydrate();
    void loadTree();
    void loadGit();
    const onFocus = () => {
      void loadTree();
      void loadGit();
    };
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, [loadTree, loadGit]);

  const messageToken = `${messages.length}:${messages[messages.length - 1]?.updated_at ?? ""}`;
  useEffect(() => {
    const timer = window.setTimeout(() => {
      void useChanges.getState().loadTree(true);
      void useChanges.getState().loadGit(true);
    }, 500);
    return () => window.clearTimeout(timer);
  }, [messageToken]);

  // A file asked for from elsewhere (the summary popover, the Review panel).
  useEffect(() => {
    if (!target) return;
    const next = toProjectPath(target, root);
    if (next) {
      setOpen(next);
      rememberOpen(root, tabId, next);
      setExpanded((prev) => {
        const added = ancestorsOf(next);
        if (added.every((path) => prev.has(path))) return prev;
        const copy = new Set(prev);
        added.forEach((path) => copy.add(path));
        return copy;
      });
    }
    usePanel.setState({ fileTarget: "" });
  }, [target, root, tabId]);

  useEffect(() => {
    if (open) {
      openByTab.set(tabId, open);
      setExpanded((prev) => {
        const added = ancestorsOf(open);
        if (added.every((path) => prev.has(path))) return prev;
        const copy = new Set(prev);
        added.forEach((path) => copy.add(path));
        return copy;
      });
    }
    rememberOpen(root, tabId, open);
    setTabTitle(tabId, open ? baseOf(open) : "");
  }, [open, root, tabId, setTabTitle]);

  const paths = useMemo(() => {
    const raw = tree.files.filter((path) => !path.includes(":") && !path.startsWith("/"));
    // The tree endpoint lists folders as well; keep only the files so a filter
    // matches a file and never a folder.
    const dirs = new Set<string>();
    for (const path of raw) {
      let at = path.indexOf("/");
      while (at !== -1) {
        dirs.add(path.slice(0, at));
        at = path.indexOf("/", at + 1);
      }
    }
    return raw.filter((path) => !dirs.has(path));
  }, [tree.files]);
  const fsTree: FileNode[] = useMemo(() => buildFileTree(paths), [paths]);
  const flat = useMemo(() => (query.trim() ? filterPaths(paths, query, 80) : null), [paths, query]);
  const kinds = useMemo(() => kindsOf(git.files), [git.files]);

  const toggleFolder = (path: string) => {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (!next.delete(path)) next.add(path);
      return next;
    });
  };

  const pick = (path: string) => {
    setOpen(path);
    if (layout.compact) useChanges.getState().setSidebar({ open: false });
  };

  const projectName = workspace?.name || (workspace?.path ? baseOf(workspace.path.replaceAll("\\", "/")) : "") || t("rv.workspace");

  const sidebar = (
    <>
      <div className="rw-side-head" data-files="">
        <span className="rw-folder-title" title={workspace?.path}>
          {projectName}
        </span>
        <span className="rw-side-head-end">{open && <OpenInButton path={open} />}</span>
      </div>
      <FilterField value={query} onChange={setQuery} placeholder={t("rv.filterFiles")} onSubmit={() => flat && flat[0] && pick(flat[0])} />
      {tree.phase === "error" && paths.length === 0 ? (
        <SidebarMessage text={t("rv.filesFailed")} status />
      ) : tree.phase === "loading" && paths.length === 0 ? (
        <SidebarMessage text={t("rv.loadingSidebar")} />
      ) : (
        <FileTree
          variant="files"
          tree={fsTree}
          flat={flat}
          query={query}
          expanded={expanded}
          onToggle={toggleFolder}
          selected={open}
          onSelect={pick}
          kinds={kinds}
        />
      )}
    </>
  );

  const shutBar = !sidebarOpen && (
    <div className="rw-files-bar">
      <span className="rw-folder-title" title={workspace?.path}>
        {projectName}
      </span>
      <span className="rw-spacer" />
      <OpenInButton path={open || undefined} />
    </div>
  );

  return (
    <WorkFrame
      sidebar={sidebar}
      main={
        <div className="rw-files" ref={mainRef}>
          {shutBar}
          {open ? (
            <CodeView path={open} />
          ) : (
            <ReviewMessage icon={<IconFolderOutline className="rw-empty-icon" />} title={t("work.openFile")} description={t("rv.openFileHint")} top />
          )}
        </div>
      }
    />
  );
}
