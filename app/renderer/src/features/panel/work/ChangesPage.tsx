// The Review tab: the changes of the last turn or the project's uncommitted
// git changes. A resizable sidebar holds the source picker, totals, filter and
// change tree; the main pane holds the toolbar (file arrows, Open in, line
// folding, unified/split) and the picked file's diff.

import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import type { Message } from "../../../api/types";
import { buildFileTree, filterPaths, reviewFromMessages, sortedPaths, type FileNode, type ReviewFile } from "../../../lib/changes";
import { t } from "../../../lib/i18n";
import { useApp } from "../../../stores/app";
import { useChanges } from "../../../stores/changes";
import { ConfirmButton } from "../../settings/common";
import { formatDiffCommentsPrompt, useDiffComments } from "../../../stores/diffComments";
import { usePanel } from "../../../stores/panel";
import { DiffView, type DiffMode } from "./DiffView";
import { FileTree } from "./Tree";
import { WorkFrame, useWorkLayout } from "./WorkFrame";
import { FileCounts, FilterField, IconSegments, OpenInButton, ReviewMessage, SidebarMessage, SourcePicker, WorkTip } from "./WorkParts";
import {
  IconArrowThinLeft,
  IconArrowThinRight,
  IconCollapseLines,
  IconExpandLines,
  IconGitignore,
  IconReview,
  IconSplit,
  IconUnified,
} from "./icons";

const NO_MESSAGES: Message[] = [];
const STYLE_KEY = "atlas:diff-style";
const EXPAND_KEY = "atlas:diff-expand";

function readStyle(): DiffMode {
  try {
    return localStorage.getItem(STYLE_KEY) === "unified" ? "unified" : "split";
  } catch {
    return "split";
  }
}

function readExpand(): boolean {
  try {
    return localStorage.getItem(EXPAND_KEY) === "expand";
  } catch {
    return false;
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

export function Changes() {
  const workspace = useApp((s) => s.workspace);
  const root = workspace?.path ?? "";
  const messages = useApp((s) => (s.currentId ? (s.messages[s.currentId] ?? NO_MESSAGES) : NO_MESSAGES));
  const source = useChanges((s) => s.source);
  const setSource = useChanges((s) => s.setSource);
  const git = useChanges((s) => s.git);
  const diffs = useChanges((s) => s.diffs);
  const sidebarOpen = useChanges((s) => s.sidebar.open);
  const loadGit = useChanges((s) => s.loadGit);
  const loadGitDiff = useChanges((s) => s.loadGitDiff);
  const forgetDiff = useChanges((s) => s.forgetDiff);
  const initGit = useChanges((s) => s.initGit);
  const setCount = useChanges((s) => s.setCount);
  const comments = useDiffComments((s) => s.comments);
  const hydrateComments = useDiffComments((s) => s.hydrate);
  const removeComment = useDiffComments((s) => s.remove);
  const clearComments = useDiffComments((s) => s.clear);

  useEffect(() => {
    hydrateComments(root);
  }, [root, hydrateComments]);

  const sendPrompt = (prompt: string, sentIds: string[]) => {
    if (!prompt.trim()) return;
    const app = useApp.getState();
    const target = usePanel.getState().activeThread();
    if (target && app.busy[target]) {
      app.enqueue(target, prompt);
    } else {
      void app.send(prompt, undefined, target);
    }
    for (const id of sentIds) removeComment(id);
    app.toast(t("rv.comment.sent"));
  };

  const sendAllComments = () => {
    if (comments.length === 0) return;
    const ids = comments.map((c) => c.id);
    sendPrompt(formatDiffCommentsPrompt(comments), ids);
  };

  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState("");
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  const [style, setStyleState] = useState<DiffMode>(readStyle);
  const [expand, setExpandState] = useState<boolean>(readExpand);
  const [initializing, setInitializing] = useState(false);
  const [reverting, setReverting] = useState(false);
  const [commitMsg, setCommitMsg] = useState("");
  const [committing, setCommitting] = useState(false);
  const mainRef = useRef<HTMLDivElement>(null);
  const [mainWidth, setMainWidth] = useState(0);
  const layout = useWorkLayout();

  const turn = useMemo(() => reviewFromMessages(messages, root, true), [messages, root]);

  useEffect(() => {
    useChanges.getState().hydrate();
    void loadGit();
    const onFocus = () => void loadGit(true);
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, [loadGit]);

  // A turn that just finished (or is editing now) refreshes the git view too.
  const messageToken = `${messages.length}:${messages[messages.length - 1]?.updated_at ?? ""}`;
  useEffect(() => {
    const timer = window.setTimeout(() => {
      void useChanges.getState().loadGit(true);
    }, 400);
    return () => window.clearTimeout(timer);
  }, [messageToken]);

  useEffect(() => {
    if (source !== "git") return;
    void loadGit();
  }, [source, loadGit]);

  useEffect(() => {
    const el = mainRef.current;
    if (!el) return;
    const apply = () => setMainWidth(el.clientWidth);
    apply();
    const observer = new ResizeObserver(apply);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  const files: ReviewFile[] = useMemo(() => {
    const list = source === "turn" ? turn.files : git.files;
    const map = new Map(list.map((f) => [f.path, f]));
    return sortedPaths(list.map((f) => f.path))
      .map((path) => map.get(path))
      .filter((f): f is ReviewFile => !!f);
  }, [source, turn.files, git.files]);

  const order = useMemo(() => files.map((f) => f.path), [files]);
  const byPath = useMemo(() => new Map(files.map((f) => [f.path, f])), [files]);
  const tree: FileNode[] = useMemo(() => buildFileTree(order), [order]);
  const counts = useMemo(() => {
    const out: Record<string, { additions: number; removals: number }> = {};
    for (const file of files) out[file.path] = { additions: file.additions, removals: file.removals };
    return out;
  }, [files]);

  const totals = useMemo(() => {
    let additions = 0;
    let removals = 0;
    for (const file of files) {
      additions += file.additions;
      removals += file.removals;
    }
    return { additions, removals, files: files.length };
  }, [files]);

  const flat = useMemo(() => (query.trim() ? filterPaths(order, query, 80) : null), [order, query]);

  const activePath = selected && byPath.has(selected) ? selected : (order[0] ?? "");
  const active = activePath ? byPath.get(activePath) : undefined;
  const index = order.indexOf(activePath);

  useEffect(() => {
    setCount(order.length);
  }, [order.length, setCount]);

  useEffect(() => {
    setSelected("");
    setExpanded(new Set());
  }, [source]);

  useEffect(() => {
    if (!activePath) return;
    const needed = ancestorsOf(activePath);
    if (needed.length === 0) return;
    setExpanded((prev) => {
      if (needed.every((path) => prev.has(path))) return prev;
      const next = new Set(prev);
      needed.forEach((path) => next.add(path));
      return next;
    });
  }, [activePath, order]);

  const toggleFolder = (path: string) => {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (!next.delete(path)) next.add(path);
      return next;
    });
  };

  const setStyle = (next: DiffMode) => {
    setStyleState(next);
    try {
      localStorage.setItem(STYLE_KEY, next);
    } catch {
      // The choice stays for this session only.
    }
  };

  const setExpand = (next: boolean) => {
    setExpandState(next);
    try {
      localStorage.setItem(EXPAND_KEY, next ? "expand" : "collapse");
    } catch {
      // The choice stays for this session only.
    }
  };

  // Diffs come from the turn's own metadata or, for git changes, one read per file.
  const gitDiff = activePath ? diffs[activePath] : undefined;
  useEffect(() => {
    if (source !== "git" || !activePath) return;
    const file = byPath.get(activePath);
    if (!file) return;
    if (gitDiff === undefined) void loadGitDiff(file);
  }, [source, activePath, git.version, byPath, gitDiff, loadGitDiff]);

  const diff = source === "turn" ? (turn.diffs[activePath] ?? null) : gitDiff && gitDiff !== "loading" ? gitDiff : null;
  const diffLoading = source === "git" && (gitDiff === undefined || gitDiff === "loading");

  const step = (by: number) => {
    if (order.length === 0) return;
    let next: string;
    if (index === -1) next = order[by > 0 ? 0 : order.length - 1]!;
    else next = order[(((index + by) % order.length) + order.length) % order.length]!;
    setSelected(next);
  };

  const openFile = (path: string) => {
    usePanel.getState().openFile(path);
  };

  const pick = (path: string) => {
    setSelected(path);
    if (layout.compact) useChanges.getState().setSidebar({ open: false });
  };

  const loadLimit = (sidebarOpen ? 20 : 58) + 16 + 72 + (active ? 232 : 172) + (sidebarOpen ? 0 : 220);
  const stacked = mainWidth > 0 && mainWidth < loadLimit;

  const countsNode = <FileCounts additions={totals.additions} removals={totals.removals} />;
  const metaRow = !sidebarOpen ? (
    <div className="rw-meta" data-stacked={stacked || undefined}>
      <SourcePicker value={source} onChange={setSource} />
      {totals.additions + totals.removals > 0 && <FileCounts additions={totals.additions} removals={totals.removals} />}
      {order.length > 0 && (
        <span className="rw-index">
          {index === -1 ? 1 : index + 1}/{order.length}
        </span>
      )}
    </div>
  ) : null;

  const stepHunk = (dir: 1 | -1) => {
    const rootEl = mainRef.current;
    if (!rootEl) return;
    const hunks = Array.from(rootEl.querySelectorAll<HTMLElement>(".rw-hunk, .rw-gap"));
    if (hunks.length === 0) return;
    const scroller = rootEl.querySelector<HTMLElement>(".rw-diff-scroll") ?? rootEl;
    const top = scroller.getBoundingClientRect().top + 12;
    const currentIdx = hunks.findIndex((el) => el.getBoundingClientRect().top >= top);
    const baseIdx = currentIdx < 0 ? hunks.length - 1 : currentIdx;
    const nextIdx = (baseIdx + dir + hunks.length) % hunks.length;
    hunks[nextIdx]?.scrollIntoView({ block: "start", behavior: "smooth" });
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (target?.closest("input, textarea, select, [contenteditable]")) return;
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      const rootEl = mainRef.current;
      if (!rootEl || !rootEl.offsetParent) return;
      if (e.key === "ArrowLeft" && order.length > 0) {
        e.preventDefault();
        step(-1);
      } else if (e.key === "ArrowRight" && order.length > 0) {
        e.preventDefault();
        step(1);
      } else if (e.key === "[") {
        e.preventDefault();
        stepHunk(-1);
      } else if (e.key === "]") {
        e.preventDefault();
        stepHunk(1);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  const arrows = (
    <>
      <WorkTip label={`${t("rv.prevFile")} ←`}>
        <button type="button" className="rw-arrow" aria-label={`${t("rv.prevFile")} ←`} disabled={order.length === 0} onClick={() => step(-1)}>
          <IconArrowThinLeft />
        </button>
      </WorkTip>
      <WorkTip label={`${t("rv.nextFile")} →`}>
        <button type="button" className="rw-arrow" aria-label={`${t("rv.nextFile")} →`} disabled={order.length === 0} onClick={() => step(1)}>
          <IconArrowThinRight />
        </button>
      </WorkTip>
      <WorkTip label={`${t("rv.prevHunk")} [`}>
        <button type="button" className="rw-arrow rw-hunk-btn" aria-label={`${t("rv.prevHunk")} [`} disabled={!active} onClick={() => stepHunk(-1)}>
          ↑
        </button>
      </WorkTip>
      <WorkTip label={`${t("rv.nextHunk")} ]`}>
        <button type="button" className="rw-arrow rw-hunk-btn" aria-label={`${t("rv.nextHunk")} ]`} disabled={!active} onClick={() => stepHunk(1)}>
          ↓
        </button>
      </WorkTip>
    </>
  );

  const handleRevert = async (path: string) => {
    if (!root || !window.atlas?.gitRevertFile || reverting) return;
    setReverting(true);
    try {
      const res = await window.atlas.gitRevertFile(root, path);
      if (!res.ok) {
        useApp.getState().toast(res.error || "Revert failed", "danger");
        return;
      }
      forgetDiff(path);
      await Promise.allSettled([loadGit(true), useApp.getState().refreshGit()]);
      useApp.getState().toast(`${t("rv.reverted")}: ${path}`);
    } finally {
      setReverting(false);
    }
  };

  const handleCommit = async () => {
    const msg = commitMsg.trim();
    if (!root || !msg || !window.atlas?.gitCommit || committing) return;
    setCommitting(true);
    try {
      const res = await window.atlas.gitCommit(root, msg);
      if (!res.ok) {
        useApp.getState().toast(res.error || "Commit failed", "danger");
        return;
      }
      setCommitMsg("");
      await Promise.allSettled([loadGit(true), useApp.getState().refreshGit()]);
      useApp.getState().toast(`${t("rv.committed")}${res.hash ? ` (${res.hash})` : ""}`);
    } finally {
      setCommitting(false);
    }
  };

  const segments = (
    <>
      {source === "git" && active && window.atlas?.gitRevertFile && (
        <ConfirmButton
          label={t("rv.revert")}
          confirmLabel={t("rv.revertConfirm")}
          size="xs"
          variant="ghost"
          disabled={reverting}
          onConfirm={() => handleRevert(active.path)}
        />
      )}
      {active && <OpenInButton path={active.path} />}
      <IconSegments
        value={expand ? "expand" : "collapse"}
        onChange={(value) => setExpand(value === "expand")}
        options={[
          { id: "expand", label: t("rv.showAllLines"), icon: <IconExpandLines /> },
          { id: "collapse", label: t("rv.hideUnchanged"), icon: <IconCollapseLines /> },
        ]}
      />
      <IconSegments
        value={style}
        onChange={(value) => setStyle(value)}
        options={[
          { id: "unified", label: t("rv.unifiedDiff"), icon: <IconUnified /> },
          { id: "split", label: t("rv.splitDiff"), icon: <IconSplit /> },
        ]}
      />
    </>
  );

  const startNodes = (
    <>
      {metaRow}
      {arrows}
    </>
  );

  const toolbar = (
    <div className="rw-toolbar-wrap" data-stacked={stacked || undefined}>
      {stacked ? (
        <>
          <div className="rw-toolbar" data-row="meta">
            {metaRow ?? <div className="rw-toolbar-start">{arrows}</div>}
          </div>
          <div className="rw-toolbar-actions">
            {metaRow && <div className="rw-toolbar-start">{arrows}</div>}
            <div className="rw-toolbar-segments">{segments}</div>
          </div>
        </>
      ) : (
        <div className="rw-toolbar">
          <div className="rw-toolbar-start">{startNodes}</div>
          <span className="rw-spacer" />
          <div className="rw-toolbar-segments">{segments}</div>
        </div>
      )}
      <div className="rw-rule" />
    </div>
  );

  const showToolbar = files.length > 0 || !sidebarOpen;
  const gitLoading = source === "git" && (git.phase === "loading" || git.phase === "idle");
  const gitError = source === "git" && git.phase === "error";
  const noRepo = source === "git" && git.phase === "no-repo";

  let body: ReactNode;
  if (files.length === 0) {
    if (gitLoading) {
      body = <div className="rw-loading-text">{t("rv.loadingChanges")}</div>;
    } else if (gitError) {
      body = (
        <ReviewMessage icon={<IconReview className="rw-empty-icon" />} title={t("rv.loadFailed")} description={git.error} wide>
          <button type="button" className="rw-button" onClick={() => void loadGit(true)}>
            {t("rv.retry")}
          </button>
        </ReviewMessage>
      );
    } else if (noRepo) {
      body = (
        <ReviewMessage icon={<IconGitignore className="rw-empty-icon" />} title={t("rv.noGit.title")} description={t("rv.noGit.desc")} wide>
          <button
            type="button"
            className="rw-button"
            disabled={initializing}
            onClick={() => {
              setInitializing(true);
              void initGit().finally(() => setInitializing(false));
            }}
          >
            {initializing ? t("rv.noGit.creating") : t("rv.noGit.create")}
          </button>
        </ReviewMessage>
      );
    } else {
      body = (
        <ReviewMessage
          icon={<IconReview className="rw-empty-icon" />}
          title={source === "git" ? t("rv.emptyGit") : t("rv.emptyTitle")}
          description={t("rv.emptyDesc")}
        />
      );
    }
  } else if (active) {
    body = (
      <DiffView
        file={active}
        diff={diff}
        loading={diffLoading}
        mode={style}
        expand={expand}
        onOpenFile={openFile}
        onRetry={() => {
          forgetDiff(active.path);
          void loadGitDiff(active);
        }}
        onSendCommentPrompt={sendPrompt}
      />
    );
  }

  let sideStatus = "";
  if (files.length === 0) {
    if (gitLoading) sideStatus = t("rv.loadingSidebar");
    else if (gitError) sideStatus = t("rv.loadFailed");
    else sideStatus = t("rv.sideEmpty");
  }

  const sidebar = (
    <>
      <div className="rw-side-head">
        <SourcePicker value={source} onChange={setSource} />
        <span className="rw-side-head-end">{totals.files > 0 ? countsNode : <OpenInButton />}</span>
      </div>
      <FilterField
        value={query}
        onChange={setQuery}
        placeholder={t("rv.filterFiles")}
        onSubmit={() => {
          if (flat && flat[0]) pick(flat[0]);
        }}
      />
      {files.length === 0 ? (
        <SidebarMessage text={sideStatus} status={!gitLoading && !gitError} />
      ) : (
        <FileTree
          variant="review"
          tree={tree}
          flat={flat}
          query={query}
          expanded={expanded}
          onToggle={toggleFolder}
          selected={activePath}
          onSelect={pick}
          counts={counts}
        />
      )}
      {source === "git" && files.length > 0 && window.atlas?.gitCommit && (
        <div className="rw-commit-box">
          <input
            type="text"
            className="rw-commit-input"
            value={commitMsg}
            placeholder={t("rv.commitPlaceholder")}
            aria-label={t("rv.commitPlaceholder")}
            disabled={committing}
            onChange={(e) => setCommitMsg(e.target.value)}
            onKeyDown={(e) => {
              if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
                e.preventDefault();
                void handleCommit();
              }
            }}
          />
          <div className="rw-commit-actions">
            <button
              type="button"
              className="rw-comment-btn-secondary"
              disabled={committing}
              onClick={() => useApp.getState().insertInComposer(t("home.commitPrompt"))}
            >
              {t("rv.commitDraft")}
            </button>
            <button
              type="button"
              className="rw-comment-btn-primary"
              disabled={committing || !commitMsg.trim()}
              onClick={() => void handleCommit()}
            >
              {t("rv.commitBtn")}
            </button>
          </div>
        </div>
      )}
    </>
  );

  return (
    <WorkFrame
      sidebar={sidebar}
      main={
        <div
          className="rw-review"
          ref={mainRef}
          onKeyDown={(e) => {
            if ((e.ctrlKey || e.metaKey) && e.key === "Enter" && comments.length > 0 && !(e.target instanceof HTMLTextAreaElement)) {
              e.preventDefault();
              sendAllComments();
            }
          }}
        >
          {showToolbar && toolbar}
          {body}
          {comments.length > 0 && (
            <div className="rw-comments-bar" role="region" aria-label={t("rv.comment.barLabel")}>
              <span className="rw-comments-count">
                {t(comments.length === 1 ? "rv.comment.countOne" : "rv.comment.count").replace("{0}", String(comments.length))}
              </span>
              <span className="rw-spacer" />
              <button type="button" className="rw-comment-btn-secondary" onClick={() => clearComments()}>
                {t("rv.comment.clear")}
              </button>
              <button type="button" className="rw-comment-btn-primary" onClick={sendAllComments}>
                {t("rv.comment.sendAll")}
              </button>
            </div>
          )}
        </div>
      }
    />
  );
}
