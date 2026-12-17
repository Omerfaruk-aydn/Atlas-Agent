// Section pages reached from the sidebar. Each page owns its layout; data
// that already exists in the workspace store is shown for real, and pages
// whose backing feature has not shipped yet show an honest empty state.

import { useMemo, type ReactNode } from "react";
import { t, type Key } from "../../lib/i18n";
import { useApp } from "../../stores/app";
import { useNav } from "../../stores/nav";

function PageShell({ title, hint, children }: { title: string; hint?: string; children?: ReactNode }) {
  return (
    <div className="page">
      <header className="page-head">
        <h1 className="page-title">{title}</h1>
        {hint && <p className="page-hint">{hint}</p>}
      </header>
      <div className="page-body">{children}</div>
    </div>
  );
}

function EmptyState({ title, body }: { title: string; body: string }) {
  return (
    <div className="page-empty" role="status">
      <strong>{title}</strong>
      <p>{body}</p>
    </div>
  );
}

/** Projects: the workspace's project list plus the chats in the current one. */
export function ProjectsPage() {
  const projects = useApp((s) => s.projects);
  const workspace = useApp((s) => s.workspace);
  const sessions = useApp((s) => s.sessions);
  const openProject = (path: string) => void window.atlas?.openProject(path);
  const pick = async () => {
    const folder = await window.atlas?.pickFolder();
    if (folder) await window.atlas?.openProject(folder);
  };
  return (
    <PageShell title={t("nav.projects")} hint={workspace?.path}>
      <div className="page-actions">
        <button type="button" className="button" data-variant="primary" onClick={() => void pick()}>
          {t("home.pick.open")}
        </button>
      </div>
      {projects.length === 0 ? (
        <EmptyState title={t("home.recent")} body={t("home.pick.body")} />
      ) : (
        <ul className="page-list">
          {projects.map((p) => (
            <li key={p.path}>
              <button type="button" className="page-row" data-current={p.path === workspace?.path || undefined} onClick={() => openProject(p.path)}>
                <span className="page-row-name">{p.name}</span>
                <span className="page-row-path">{p.path}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      {sessions.length > 0 && (
        <div className="page-group">
          <div className="group-label">{t("nav.chats")}</div>
          <ul className="page-list">
            {sessions.slice(0, 12).map((s) => (
              <li key={s.id} className="page-row" data-static="">
                <span className="page-row-name">{s.title}</span>
                <span className="page-row-path">{s.message_count} {t("sidebar.messages")}</span>
              </li>
            ))}
          </ul>
        </div>
      )}
    </PageShell>
  );
}

function SimplePage({ title, emptyTitle, emptyBody }: { title: string; emptyTitle: Key; emptyBody: Key }) {
  return (
    <PageShell title={title}>
      <EmptyState title={t(emptyTitle)} body={t(emptyBody)} />
    </PageShell>
  );
}

/** Renders the page for the current nav id. Chat stays in app.tsx. */
export function SectionPage({ page }: { page: string }) {
  const pages = useMemo(
    () => ({
      library: () => <SimplePage title={t("nav.library")} emptyTitle="nav.library" emptyBody="sidebar.empty" />,
      projects: () => <ProjectsPage />,
      scheduled: () => <SimplePage title={t("nav.scheduled")} emptyTitle="nav.scheduled" emptyBody="sidebar.empty" />,
      automations: () => <SimplePage title={t("nav.automations")} emptyTitle="nav.automations" emptyBody="sidebar.empty" />,
      skills: () => <SimplePage title={t("nav.skills")} emptyTitle="nav.skills" emptyBody="sidebar.empty" />,
      memories: () => <SimplePage title={t("nav.memories")} emptyTitle="nav.memories" emptyBody="sidebar.empty" />,
      sites: () => <SimplePage title={t("nav.sites")} emptyTitle="nav.sites" emptyBody="sidebar.empty" />,
      "pull-requests": () => <SimplePage title={t("nav.pullRequests")} emptyTitle="nav.pullRequests" emptyBody="sidebar.empty" />,
      activity: () => <SimplePage title={t("nav.activity")} emptyTitle="nav.activity" emptyBody="sidebar.empty" />,
      plugins: () => <SimplePage title={t("nav.plugins")} emptyTitle="nav.plugins" emptyBody="sidebar.empty" />,
      pilot: () => <SimplePage title={t("nav.pilot")} emptyTitle="nav.pilot" emptyBody="sidebar.empty" />,
    }),
    [],
  );
  const render = pages[page as keyof typeof pages];
  return render ? render() : null;
}

/** Keep the active page readable if a deep link points at an unknown id. */
export function normalizePage(page: string): string {
  if (page === "chat") return page;
  const known = ["library", "projects", "scheduled", "automations", "skills", "memories", "sites", "pull-requests", "activity", "plugins", "pilot"];
  return known.includes(page) ? page : "chat";
}

export { useNav };
