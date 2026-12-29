// Ctrl+K: one box for chats, actions, models and project files. Ctrl+Shift+F opens
// the same box limited to chats. Everything works from the keyboard.

import fuzzysort from "fuzzysort";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { http } from "../../api/http";
import { baseName, relative } from "../../lib/format";
import { exportSessionMarkdown, safeExportFilename } from "../../lib/export";
import { t, type Key } from "../../lib/i18n";
import { parsePaletteQuery } from "../../lib/palette-filter";
import { keysOf, SHORTCUTS } from "../../lib/shortcuts";
import { IconAlert, IconChat, IconChevron, IconDiff, IconDownload, IconFile, IconFolder, IconGear, IconGlobe, IconLayers, IconMoon, IconPanelRight, IconPlus, IconSearch, IconShield, IconSidebar, IconSparkle, IconSun, IconTerminal } from "../../primitives/icons";
import { Kbd, Modal, useDebounced } from "../../primitives/ui";
import { useApp } from "../../stores/app";
import { usePanel } from "../../stores/panel";

interface Item {
  id: string;
  group: Key;
  title: string;
  hint?: string;
  keys?: string;
  icon: ReactNode;
  run(): void;
}

type Hit = NonNullable<ReturnType<typeof fuzzysort.single>>;

const MAX_PER_GROUP = 7;
const GROUP_ORDER: Key[] = ["palette.chats", "palette.actions", "palette.files", "palette.models"];

function highlight(result: Hit | undefined, fallback: string): ReactNode {
  if (!result) return fallback;
  return result.highlight((m, i) => <b key={i}>{m}</b>);
}

function useItems(chatsOnly: boolean, files: string[]) {
  const sessions = useApp((s) => s.sessions);
  const archived = useApp((s) => s.ui.archived);
  const pinned = useApp((s) => s.ui.pinned);
  const busy = useApp((s) => s.busy);
  const permissions = useApp((s) => s.permissions);
  const questions = useApp((s) => s.questions);
  const providers = useApp((s) => s.catalog?.providers);
  const overrides = useApp((s) => s.ui.shortcuts);

  return useMemo(() => {
    const app = useApp.getState;
    const waitingSet = new Set([
      ...permissions.map((p) => p.session_id),
      ...questions.map((q) => q.session_id),
    ]);
    const pinSet = new Set(pinned);
    const chats: Item[] = sessions
      .filter((s) => !archived.includes(s.id))
      .sort((a, b) => {
        const score = (id: string) => (waitingSet.has(id) ? 3 : busy[id] ? 2 : pinSet.has(id) ? 1 : 0);
        return score(b.id) - score(a.id) || b.updated_at - a.updated_at;
      })
      .map((s) => ({
        id: `chat:${s.id}`,
        group: "palette.chats",
        title: s.title,
        hint: waitingSet.has(s.id) ? t("tool.waiting") : relative(s.updated_at),
        icon: waitingSet.has(s.id) ? <IconAlert /> : <IconChevron />,
        run: () => void app().selectSession(s.id),
      }));
    if (chatsOnly) return chats;

    const keysFor = (id: string) => {
      const shortcut = SHORTCUTS.find((s) => s.id === id);
      return shortcut ? keysOf(shortcut, overrides)[0] : undefined;
    };
    const action = (id: string, title: Key, icon: ReactNode, run: () => void, hint?: string): Item => ({ id, group: "palette.actions", title: t(title), hint, keys: keysFor(id), icon, run });
    const firstWaiting = [...waitingSet][0];
    const actions: Item[] = [
      ...(firstWaiting
        ? [action("jumpWaiting", "palette.jumpWaiting", <IconAlert />, () => void app().selectSession(firstWaiting))]
        : []),
      action("new", "shortcut.new", <IconPlus />, () => void app().selectSession(null)),
      action("sidebar", "shortcut.sidebar", <IconSidebar />, () => app().toggleSidebar()),
      action("rail", "shortcut.rail", <IconPanelRight />, () => app().toggleRail()),
      action("rail1", "shortcut.railChanges", <IconDiff />, () => app().toggleRail("changes")),
      action("railBrowser", "shortcut.railBrowser", <IconGlobe />, () => usePanel.getState().addTab({ kind: "web" })),
      action("railTerminal", "shortcut.railTerminal", <IconTerminal />, () => app().toggleRail("terminal")),
      action("railSide", "shortcut.railSide", <IconChat />, () => app().toggleRail("side")),
      action("rail2", "shortcut.railFiles", <IconFolder />, () => app().toggleRail("files")),
      action("rail3", "shortcut.railJobs", <IconTerminal />, () => app().toggleRail("jobs")),
      action("context", "context.title", <IconLayers />, () => app().toggleRail("context")),
      action("swarm", "swarm.title", <IconSparkle />, () => app().toggleRail("swarm")),
      action("models", "shortcut.models", <IconSparkle />, () => app().openDialog("models")),
      action("mode", "shortcut.mode", <IconShield />, () => {
        const cur = app().settings?.permission_mode ?? "manual";
        const order = ["manual", "auto_accept_edits", "plan"] as const;
        const next = order[(order.indexOf(cur as (typeof order)[number]) + 1) % order.length]!;
        void app().setPermissionMode(next);
      }),
      action("clearUnread", "shortcut.clearUnread", <IconChat />, () => app().clearAllUnread()),
      action("exportMd", "thread.exportMd", <IconDownload />, () => {
        const curId = app().currentId;
        const session = app().sessions.find((s) => s.id === curId);
        if (!session) return;
        const md = exportSessionMarkdown(session, app().messages[session.id] ?? []);
        const filename = safeExportFilename(session.title);
        if (window.atlas?.saveText) {
          void window.atlas.saveText(filename, md).then((saved) => {
            if (saved) app().toast(`${t("thread.exported")} ${saved}`);
          });
        }
      }),
      action("settings", "shortcut.settings", <IconGear />, () => app().openSettings()),
      action("shortcuts", "shortcut.help", <IconGear />, () => app().openSettings("shortcuts")),
      action("compact", "context.compact", <IconSparkle />, () => void app().summarize()),
      action("toggleTheme", "palette.toggleTheme", <IconSun />, () => app().toggleTheme()),
      action("light", "palette.light", <IconSun />, () => app().setTheme("light")),
      action("dark", "palette.dark", <IconMoon />, () => app().setTheme("dark")),
      action("reveal", "env.revealExplorer", <IconFolder />, () => {
        const p = app().workspace?.path ?? app().project;
        if (p) void window.atlas?.reveal(p);
      }),
      action("folder", "sidebar.openFolder", <IconFolder />, () => {
        void window.atlas?.pickFolder().then((f) => {
          if (f) void window.atlas?.openProject(f);
        });
      }),
    ];
    const models: Item[] = (providers ?? []).flatMap((p) =>
      p.models.map((m) => ({ id: `model:${p.id}:${m.id}`, group: "palette.models" as Key, title: m.name, hint: p.name, icon: <IconSparkle />, run: () => void app().selectModel(p.id, m.id) })),
    );
    const fileItems: Item[] = files.map((f) => ({ id: `file:${f}`, group: "palette.files", title: baseName(f), hint: f, icon: <IconFile />, run: () => app().openFile(f) }));
    return [...chats, ...actions, ...fileItems, ...models];
  }, [sessions, archived, pinned, busy, permissions, questions, providers, files, chatsOnly, overrides]);
}

export function Palette() {
  const dialog = useApp((s) => s.dialog);
  const close = useApp((s) => s.openDialog);
  const workspaceId = useApp((s) => s.workspace?.id ?? "");
  const open = dialog === "palette" || dialog === "sessions";
  const chatsOnly = dialog === "sessions";
  const [query, setQuery] = useState("");
  const [files, setFiles] = useState<string[]>([]);
  const [selected, setSelected] = useState(0);
  const list = useRef<HTMLDivElement>(null);
  const items = useItems(chatsOnly, files);

  useEffect(() => {
    if (open) {
      setQuery("");
      setFiles([]);
      setSelected(0);
    }
  }, [open]);

  const parsed = useMemo(() => (chatsOnly ? { scope: "all" as const, query: query.trim() } : parsePaletteQuery(query)), [chatsOnly, query]);

  useDebounced(open && !chatsOnly ? parsed.query : "", 120, (q) => {
    const minLen = parsed.scope === "files" ? 1 : 2;
    if (q.length < minLen || !workspaceId) {
      setFiles([]);
      return;
    }
    http
      .get<{ files: string[] }>(`/api/workspaces/${encodeURIComponent(workspaceId)}/files/search?limit=${MAX_PER_GROUP}&q=${encodeURIComponent(q)}`)
      .then((r) => setFiles(r.files ?? []))
      .catch(() => setFiles([]));
  });

  const shown = useMemo(() => {
    const { scope, query: q } = parsed;
    const entries: { item: Item; result?: Hit }[] = [];
    const allowed: Key[] =
      scope === "actions"
        ? ["palette.actions"]
        : scope === "files"
          ? ["palette.files"]
          : scope === "models"
            ? ["palette.models"]
            : GROUP_ORDER;
    const limit = scope === "all" ? MAX_PER_GROUP : 24;
    const take = (group: Key, list: Item[]) => {
      if (group === "palette.files") {
        for (const item of list.slice(0, limit)) entries.push({ item });
        return;
      }
      if (!q) {
        // With nothing typed and unscoped, models stay out of the way.
        if (scope === "all" && group === "palette.models") return;
        for (const item of list.slice(0, limit)) entries.push({ item });
        return;
      }
      for (const hit of fuzzysort.go(q, list, { keys: ["title", "hint"], limit, threshold: 0.25 })) {
        entries.push({ item: hit.obj, result: hit[0] ?? undefined });
      }
    };
    for (const group of allowed) take(group, items.filter((i) => i.group === group));
    return entries;
  }, [items, parsed]);

  useEffect(() => setSelected(0), [query]);
  useEffect(() => {
    list.current?.querySelector('[data-selected="true"]')?.scrollIntoView({ block: "nearest" });
  }, [selected]);

  const run = (item: Item | undefined) => {
    if (!item) return;
    close(null);
    item.run();
  };

  let lastGroup: Key | null = null;

  return (
    <Modal open={open} onClose={() => close(null)} title={t(chatsOnly ? "shortcut.sessions" : "shortcut.palette")} hideTitle className="palette" >
      <label className="palette-input">
        <IconSearch />
        <input
          autoFocus
          value={query}
          placeholder={t(chatsOnly ? "palette.searchChats" : "palette.search")}
          aria-label={t("palette.search")}
          role="combobox"
          aria-expanded="true"
          aria-controls="palette-list"
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "ArrowDown" || e.key === "ArrowUp") {
              e.preventDefault();
              const step = e.key === "ArrowDown" ? 1 : -1;
              if (shown.length) setSelected((selected + step + shown.length) % shown.length);
            } else if (e.key === "Enter") {
              e.preventDefault();
              run(shown[selected]?.item);
            }
          }}
        />
      </label>
      <div className="palette-list" id="palette-list" role="listbox" ref={list}>
        {shown.map(({ item, result }, i) => {
          const heading = item.group !== lastGroup ? item.group : null;
          lastGroup = item.group;
          return (
            <div key={item.id}>
              {heading && <div className="palette-group">{t(heading)}</div>}
              <button
                type="button"
                role="option"
                aria-selected={i === selected}
                data-selected={i === selected}
                className="palette-row"
                onMouseMove={() => setSelected(i)}
                onClick={() => run(item)}
              >
                {item.icon}
                <span className="palette-title">{highlight(result, item.title)}</span>
                {item.hint && <span className="palette-hint">{item.hint}</span>}
                {item.keys && <Kbd keys={item.keys} />}
              </button>
            </div>
          );
        })}
        {shown.length === 0 && <div className="palette-empty">{t("palette.empty")}</div>}
      </div>
    </Modal>
  );
}
