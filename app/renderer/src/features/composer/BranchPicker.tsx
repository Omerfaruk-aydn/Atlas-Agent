// Git branch and worktree picker opened from the composer footer (`main ▾`).
// Lists local branches and worktrees, supports fast filtering, branch
// switching, creating a new branch, and spinning up an isolated worktree.

import { Popover } from "radix-ui";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { GitBranchInfo, GitWorktreeInfo } from "../../api/types";
import { baseName } from "../../lib/format";
import { t } from "../../lib/i18n";
import { IconBranch, IconCheck, IconChevronDown, IconDiff, IconFolder, IconPlus, IconSearch } from "../../primitives/icons";
import { useApp } from "../../stores/app";
import { useChanges } from "../../stores/changes";

export function BranchPicker({ branch, project }: { branch: string; project: string }) {
  const [open, setOpen] = useState(false);
  const [loading, setLoading] = useState(false);
  const [busyAction, setBusyAction] = useState(false);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [branches, setBranches] = useState<GitBranchInfo[]>([]);
  const [worktrees, setWorktrees] = useState<GitWorktreeInfo[]>([]);
  const inputRef = useRef<HTMLInputElement>(null);

  const load = useCallback(async () => {
    if (!project || !window.atlas?.gitBranches) return;
    setLoading(true);
    setError("");
    try {
      const res = await window.atlas.gitBranches(project);
      if (res.ok) {
        setBranches(res.branches);
        setWorktrees(res.worktrees);
      } else {
        setError(res.error || t("branch.loadError"));
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, [project]);

  useEffect(() => {
    if (!open) return;
    setQuery("");
    void load();
    const timer = window.setTimeout(() => inputRef.current?.focus(), 20);
    return () => window.clearTimeout(timer);
  }, [open, load]);

  const trimmed = query.trim();
  const q = trimmed.toLowerCase();

  const filteredWorktrees = useMemo(
    () => (q ? worktrees.filter((wt) => wt.branch.toLowerCase().includes(q) || wt.path.toLowerCase().includes(q)) : worktrees),
    [worktrees, q],
  );
  const filteredBranches = useMemo(
    () => (q ? branches.filter((b) => b.name.toLowerCase().includes(q)) : branches),
    [branches, q],
  );
  const exactExists = useMemo(
    () => !!trimmed && branches.some((b) => b.name.toLowerCase() === q),
    [branches, trimmed, q],
  );
  const canCreate = !!trimmed && !trimmed.startsWith("-") && !/\s/.test(trimmed) && !exactExists;

  const checkout = async (name: string, create = false) => {
    if (!window.atlas?.gitCheckout || busyAction) return;
    setBusyAction(true);
    setError("");
    try {
      const res = await window.atlas.gitCheckout(project, name, create);
      if (!res.ok) {
        const msg = res.error || t("branch.switchError");
        setError(msg);
        useApp.getState().toast(msg, "danger");
        return;
      }
      await Promise.all([useApp.getState().refreshGit(), useChanges.getState().loadGit(true)]);
      useApp.getState().toast(t(create ? "branch.created" : "branch.switched").replace("{0}", res.branch));
      setOpen(false);
    } finally {
      setBusyAction(false);
    }
  };

  const createWorktree = async (name: string) => {
    if (!window.atlas?.gitCreateWorktree || busyAction) return;
    setBusyAction(true);
    setError("");
    try {
      const res = await window.atlas.gitCreateWorktree(project, name);
      if (!res.ok) {
        const msg = res.error || t("branch.worktreeError");
        setError(msg);
        useApp.getState().toast(msg, "danger");
        return;
      }
      useApp.getState().toast(t("branch.worktreeCreated").replace("{0}", res.branch));
      setOpen(false);
      await window.atlas.openProject(res.path);
    } finally {
      setBusyAction(false);
    }
  };

  const openWorktree = async (wt: GitWorktreeInfo) => {
    if (wt.current) {
      setOpen(false);
      return;
    }
    setOpen(false);
    await window.atlas?.openProject(wt.path);
  };

  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger asChild>
        <button type="button" className="composer-meta-project" title={t("branch.title")} aria-label={`${t("branch.title")}: ${branch}`}>
          <IconBranch />
          <span>{branch}</span>
          <IconChevronDown />
        </button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content className="pop branch-pop" side="top" align="start" sideOffset={8} collisionPadding={8}>
          <div className="branch-search">
            <IconSearch />
            <input
              ref={inputRef}
              value={query}
              placeholder={t("branch.search")}
              aria-label={t("branch.search")}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  if (canCreate) void checkout(trimmed, true);
                  else if (filteredBranches.length === 1 && !filteredBranches[0]!.current) {
                    void checkout(filteredBranches[0]!.name, false);
                  }
                }
              }}
            />
          </div>

          {error && <div className="branch-error" role="alert">{error}</div>}

          <div className="branch-list">
            {loading && branches.length === 0 && worktrees.length === 0 ? (
              <div className="branch-empty">{t("branch.loading")}</div>
            ) : (
              <>
                {filteredWorktrees.length > 0 && (
                  <div className="branch-group">
                    <div className="branch-group-label">{t("branch.worktrees")}</div>
                    {filteredWorktrees.map((wt) => (
                      <button
                        key={wt.path}
                        type="button"
                        className="branch-row"
                        data-current={wt.current || undefined}
                        title={wt.path}
                        onClick={() => void openWorktree(wt)}
                      >
                        <IconFolder />
                        <span className="branch-name">{wt.branch || baseName(wt.path)}</span>
                        <span className="branch-meta">{baseName(wt.path)}</span>
                        {wt.current && <IconCheck className="branch-check" />}
                      </button>
                    ))}
                  </div>
                )}

                <div className="branch-group">
                  <div className="branch-group-label">{t("branch.branches")}</div>
                  {filteredBranches.length === 0 ? (
                    <div className="branch-empty">{t("branch.empty")}</div>
                  ) : (
                    filteredBranches.map((b) => (
                      <button
                        key={b.name}
                        type="button"
                        className="branch-row"
                        data-current={b.current || undefined}
                        disabled={busyAction}
                        onClick={() => {
                          if (b.current) setOpen(false);
                          else void checkout(b.name, false);
                        }}
                      >
                        <IconBranch />
                        <span className="branch-name">{b.name}</span>
                        <span className="branch-meta">{b.commit}</span>
                        {b.current && <IconCheck className="branch-check" />}
                      </button>
                    ))
                  )}
                </div>

                {canCreate && (
                  <div className="branch-group branch-create-group">
                    <button
                      type="button"
                      className="branch-row branch-create"
                      disabled={busyAction}
                      onClick={() => void checkout(trimmed, true)}
                    >
                      <IconPlus />
                      <span className="branch-name">{t("branch.create").replace("{0}", trimmed)}</span>
                    </button>
                    <button
                      type="button"
                      className="branch-row branch-create"
                      disabled={busyAction}
                      onClick={() => void createWorktree(trimmed)}
                    >
                      <IconPlus />
                      <span className="branch-name">{t("branch.createWorktree").replace("{0}", trimmed)}</span>
                    </button>
                  </div>
                )}
              </>
            )}
          </div>

          <div className="branch-foot">
            <button
              type="button"
              className="branch-foot-btn"
              onClick={() => {
                setOpen(false);
                useApp.getState().toggleRail("changes");
              }}
            >
              <IconDiff />
              <span>{t("branch.reviewChanges")}</span>
            </button>
          </div>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
