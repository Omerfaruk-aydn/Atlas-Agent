import { relative } from "../../lib/format";
import { t, type Key } from "../../lib/i18n";
import { IconChat, IconChevron, IconChevronDown, IconDiff, IconFolder } from "../../primitives/icons";
import { Kbd, Menu } from "../../primitives/ui";
import { useApp } from "../../stores/app";
import { Composer } from "../composer/Composer";
import { Wordmark } from "./Wordmark";

const PROMPTS: { label: Key; prompt: Key }[] = [
  { label: "home.plan", prompt: "home.plan.prompt" },
  { label: "home.review", prompt: "home.review.prompt" },
  { label: "home.tests", prompt: "home.tests.prompt" },
];

function ContextLine() {
  const workspace = useApp((s) => s.workspace);
  const projects = useApp((s) => s.projects);
  const pick = async () => {
    const folder = await window.atlas?.pickFolder();
    if (folder) await window.atlas?.openProject(folder);
  };
  return (
    <div className="home-context">
      <Menu
        side="bottom"
        trigger={
          <button type="button" className="chip-button">
            <IconFolder />
            <span>{workspace?.name}</span>
            <IconChevronDown width={12} height={12} />
          </button>
        }
        items={[
          { label: t("sidebar.openFolder"), onSelect: () => void pick() },
          ...projects.slice(0, 6).map((p) => ({ label: p.name, hint: p.path, onSelect: () => void window.atlas?.openProject(p.path) })),
        ]}
      />
    </div>
  );
}

/** The new-chat screen. */
export function Home() {
  const configured = useApp((s) => (s.catalog?.providers?.length ?? 0) > 0);
  const hasCatalog = useApp((s) => s.catalog !== null);
  const notice = useApp((s) => s.notice);
  const git = useApp((s) => s.git);
  const insert = useApp((s) => s.insertInComposer);
  const openSettings = useApp((s) => s.openSettings);
  const openDialog = useApp((s) => s.openDialog);
  const sessions = useApp((s) => s.sessions);
  const archived = useApp((s) => s.ui.archived);
  const busy = useApp((s) => s.busy);
  const permissions = useApp((s) => s.permissions);
  const questions = useApp((s) => s.questions);
  const select = useApp((s) => s.selectSession);
  const toggleRail = useApp((s) => s.toggleRail);

  const recent = sessions.filter((s) => !archived.includes(s.id)).slice(0, 3);
  const dirtyCount = git?.dirty ?? 0;

  return (
    <div className="home">
      <div className="home-center">
        <div className="home-mark">
          <Wordmark />
        </div>
        <div className="composer-wrap">
          <ContextLine />
          <Composer sessionId={null} autoFocus />
          <div className="home-pills">
            {dirtyCount > 0 && (
              <button type="button" className="pill" data-context="" onClick={() => toggleRail("changes")}>
                <IconDiff />
                {t("home.dirty").replace("{count}", String(dirtyCount))}
              </button>
            )}
            {PROMPTS.map((p) => (
              <button key={p.label} type="button" className="pill" onClick={() => insert(t(p.prompt))}>
                {t(p.label)}
              </button>
            ))}
            {dirtyCount > 0 && (
              <button type="button" className="pill" onClick={() => insert(t("home.commitPrompt"))}>
                {t("home.commit")}
              </button>
            )}
          </div>
          <div className="home-hints">
            <span className="home-hint-item"><Kbd keys="Ctrl+K" /> {t("palette.open")}</span>
            <span className="home-hint-item"><Kbd keys="Shift+Escape" /> {t("shortcut.clearUnread")}</span>
            <span className="home-hint-item"><Kbd keys="/" /> {t("suggest.commands")}</span>
            <span className="home-hint-item"><Kbd keys="@" /> {t("rail.files")}</span>
          </div>
        </div>
        {notice && <div className="notice">{notice}</div>}
        {hasCatalog && !configured ? (
          <button type="button" className="link-button home-link" onClick={() => openSettings("models")}>
            {t("home.connect")}
            <IconChevron />
          </button>
        ) : (
          recent.length > 0 && (
            <div className="home-recent">
              <div className="home-recent-head">
                <span className="home-recent-label">{t("home.recentChats")}</span>
                <button type="button" className="home-recent-all" onClick={() => openDialog("palette")}>
                  <Kbd keys="Ctrl+K" />
                </button>
              </div>
              <div className="home-recent-list">
                {recent.map((s) => {
                  const isWaiting = permissions.some((p) => p.session_id === s.id) || questions.some((q) => q.session_id === s.id);
                  const isBusy = !!busy[s.id];
                  return (
                    <button key={s.id} type="button" className="home-recent-row" onClick={() => void select(s.id)}>
                      {isWaiting ? (
                        <span className="dot" data-state="waiting" aria-hidden="true" />
                      ) : isBusy ? (
                        <span className="session-spin" aria-hidden="true" />
                      ) : (
                        <IconChat className="home-recent-icon" aria-hidden="true" />
                      )}
                      <span className="home-recent-title">{s.title}</span>
                      <span className="home-recent-time">{relative(s.updated_at)}</span>
                    </button>
                  );
                })}
              </div>
            </div>
          )
        )}
      </div>
    </div>
  );
}

/** Shown when the app was opened without a project. */
export function PickProject() {
  const projects = useApp((s) => s.projects);
  const open = async () => {
    const folder = await window.atlas?.pickFolder();
    if (folder) await window.atlas?.openProject(folder);
  };
  return (
    <div className="pick">
      <div className="pick-card">
        <h1>{t("home.pick.title")}</h1>
        <p>{t("home.pick.body")}</p>
        <button type="button" className="button" data-variant="primary" onClick={() => void open()}>
          <IconFolder />
          {t("home.pick.open")}
        </button>
        {projects.length > 0 && (
          <div className="recent">
            <div className="group-label">{t("home.recent")}</div>
            {projects.slice(0, 8).map((p) => (
              <button key={p.path} type="button" className="recent-row" title={p.path} onClick={() => void window.atlas?.openProject(p.path)}>
                <span className="recent-name">{p.name}</span>
                <span className="recent-path">{p.path}</span>
              </button>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

export function Failed() {
  const error = useApp((s) => s.error);
  const init = useApp((s) => s.init);
  return (
    <div className="pick">
      <div className="pick-card">
        <h1>{t("app.failed")}</h1>
        <p>{error}</p>
        <button type="button" className="button" onClick={() => void init()}>
          {t("app.retry")}
        </button>
      </div>
    </div>
  );
}
