// Codex-style environment & workspace picker opened from `Bu bilgisayar ▾`
// in the composer footer: shows the current local folder, sibling Git
// worktrees, recent projects, folder picker, terminal, and File Explorer.

import { Popover } from "radix-ui";
import { useEffect, useMemo, useState } from "react";
import type { GitWorktreeInfo } from "../../api/types";
import { baseName } from "../../lib/format";
import { t } from "../../lib/i18n";
import { IconCheck, IconChevronDown, IconExternal, IconFolder, IconLaptop, IconTerminal } from "../../primitives/icons";
import { useApp } from "../../stores/app";
import { usePanel } from "../../stores/panel";

function normPath(p: string): string {
  return p.replaceAll("\\", "/").replace(/\/+$/, "").toLowerCase();
}

export function EnvironmentPicker({ project }: { project: string }) {
  const workspace = useApp((s) => s.workspace);
  const projects = useApp((s) => s.projects);
  const [open, setOpen] = useState(false);
  const [worktrees, setWorktrees] = useState<GitWorktreeInfo[]>([]);

  useEffect(() => {
    if (!open || !project || !window.atlas?.gitBranches) return;
    let cancelled = false;
    void window.atlas.gitBranches(project).then((res) => {
      if (!cancelled && res.ok) setWorktrees(res.worktrees.filter((wt) => !wt.current));
    }).catch(() => {
      if (!cancelled) setWorktrees([]);
    });
    return () => {
      cancelled = true;
    };
  }, [open, project]);

  const recent = useMemo(() => {
    const cur = normPath(project || workspace?.path || "");
    return projects.filter((p) => normPath(p.path) !== cur).slice(0, 5);
  }, [projects, project, workspace?.path]);

  const openFolder = async () => {
    setOpen(false);
    const folder = await window.atlas?.pickFolder();
    if (folder) await window.atlas?.openProject(folder);
  };

  const switchTo = async (target: string) => {
    setOpen(false);
    await window.atlas?.openProject(target);
  };

  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger asChild>
        <button type="button" className="composer-meta-project" title={t("env.title")} aria-label={`${t("env.title")}: ${t("compose.local")}`}>
          <IconLaptop />
          <span>{t("compose.local")}</span>
          <IconChevronDown />
        </button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content className="pop branch-pop" side="top" align="start" sideOffset={8} collisionPadding={8}>
          <div className="branch-list">
            <div className="branch-group">
              <div className="branch-group-label">{t("env.current")}</div>
              <button type="button" className="branch-row" data-current="" title={project} onClick={() => setOpen(false)}>
                <IconLaptop />
                <span className="branch-name">{workspace?.name || baseName(project) || t("compose.local")}</span>
                <IconCheck className="branch-check" />
              </button>
              {worktrees.map((wt) => (
                <button key={wt.path} type="button" className="branch-row" title={wt.path} onClick={() => void switchTo(wt.path)}>
                  <IconFolder />
                  <span className="branch-name">{wt.branch || baseName(wt.path)}</span>
                  <span className="branch-meta">{baseName(wt.path)}</span>
                </button>
              ))}
            </div>

            <div className="branch-group branch-create-group">
              <div className="branch-group-label">{t("env.projects")}</div>
              {recent.map((p) => (
                <button key={p.path} type="button" className="branch-row" title={p.path} onClick={() => void switchTo(p.path)}>
                  <IconFolder />
                  <span className="branch-name">{p.name}</span>
                </button>
              ))}
              <button type="button" className="branch-row" onClick={() => void openFolder()}>
                <IconFolder />
                <span className="branch-name">{t("env.openFolder")}</span>
              </button>
            </div>
          </div>

          <div className="branch-foot">
            <button
              type="button"
              className="branch-foot-btn"
              onClick={() => {
                setOpen(false);
                usePanel.getState().openTool("terminal", { fresh: true });
              }}
            >
              <IconTerminal />
              <span>{t("env.openTerminal")}</span>
            </button>
            <button
              type="button"
              className="branch-foot-btn"
              onClick={() => {
                setOpen(false);
                void window.atlas?.reveal(project);
              }}
            >
              <IconExternal />
              <span>{t("env.revealExplorer")}</span>
            </button>
          </div>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
