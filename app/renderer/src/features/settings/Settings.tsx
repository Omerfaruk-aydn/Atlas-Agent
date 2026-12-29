import { Tabs } from "radix-ui";
import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from "react";
import { t, type Key } from "../../lib/i18n";
import { canBind, chord, holderOf, keysOf, rebind, SHORTCUTS, type Shortcut } from "../../lib/shortcuts";
import {
  AtlasMark,
  IconBell,
  IconChat,
  IconClose,
  IconCommand,
  IconCopy,
  IconDevice,
  IconFolder,
  IconGear,
  IconGlobe,
  IconImport,
  IconInfo,
  IconJobs,
  IconKey,
  IconKey2,
  IconPlug,
  IconReset,
  IconSearch,
  IconServer,
  IconShield,
  IconSkill,
  IconSparkle,
  IconSun,
  IconTerminal,
  IconUsers,
} from "../../primitives/icons";
import { Kbd, Modal, Segmented, Switch, Tip } from "../../primitives/ui";
import { reloadKeepingChat, useApp, type SettingsTab } from "../../stores/app";
import { AccountPage } from "./pages/AccountPage";
import { AgentsPage } from "./pages/AgentsPage";
import { BrowserPage } from "./pages/BrowserPage";
import { CustomizationsPage } from "./pages/CustomizationsPage";
import { DeveloperPage } from "./pages/DeveloperPage";
import { EnvironmentsPage } from "./pages/EnvironmentsPage";
import { ImportPage } from "./pages/ImportPage";
import { ModelsPage } from "./pages/ModelsPage";
import { NotificationsPage } from "./pages/NotificationsPage";
import { PermissionsPage } from "./pages/PermissionsPage";
import { ProjectsPage } from "./pages/ProjectsPage";
import { RunningPage } from "./pages/RunningPage";
import { SagePage } from "./pages/SagePage";
import { SecurityPage } from "./pages/SecurityPage";
import { Card, ConfirmButton, Empty, Row, Section } from "./common";
import { RemoteControl } from "./RemoteControl";

type SectionIcon = typeof IconGear;

interface SectionDef {
  id: SettingsTab;
  label: Key;
  desc: Key;
  icon: SectionIcon;
  /** Extra words (both languages) the settings search can match this page by. */
  keywords: string;
}

interface SectionGroup {
  label: Key;
  items: SectionDef[];
}

const GROUPS: SectionGroup[] = [
  {
    label: "settings.groupPreferences",
    items: [
      { id: "general", label: "settings.general", desc: "settings.generalDesc", icon: IconGear, keywords: "language dil locale" },
      { id: "appearance", label: "settings.appearance", desc: "settings.appearanceDesc", icon: IconSun, keywords: "theme tema dark light koyu açık color renk motion hareket" },
      { id: "chat", label: "settings.chat", desc: "settings.chatDesc", icon: IconChat, keywords: "conversation sohbet thinking düşünme summary özet compact katla fold" },
      { id: "notifications", label: "settings.notifications", desc: "settings.notificationsDesc", icon: IconBell, keywords: "notification notify bildirim sound ses permission question izin soru" },
      { id: "shortcuts", label: "settings.shortcuts", desc: "settings.shortcutsDesc", icon: IconCommand, keywords: "keyboard klavye shortcut kısayol keys tuş" },
      { id: "import", label: "settings.import", desc: "settings.importDesc", icon: IconImport, keywords: "import içe aktar chat sohbet claude codex chatgpt gemini transfer aktarma" },
    ],
  },
  {
    label: "settings.groupAgent",
    items: [
      { id: "models", label: "settings.models", desc: "settings.modelsDesc", icon: IconSparkle, keywords: "model provider sağlayıcı account hesap api key usage kullanım token cost maliyet" },
      { id: "permissions", label: "settings.permissions", desc: "settings.permissionsDesc", icon: IconShield, keywords: "permission izin mode mod bypass auto approve onay computer bilgisayar" },
      { id: "security", label: "settings.security", desc: "settings.securityDesc", icon: IconKey2, keywords: "security güvenlik pentest playbook opplan audit kill switch scope tarama saldırı zinciri" },
      { id: "browser", label: "settings.browser", desc: "settings.browserDesc", icon: IconGlobe, keywords: "browser tarayıcı password şifre address adres history geçmiş extension eklenti" },
      { id: "agents", label: "settings.agents", desc: "settings.agentsDesc", icon: IconUsers, keywords: "agents ajan subagent access erişim role rol mode" },
      { id: "sage", label: "settings.sage", desc: "settings.sageDesc", icon: IconSkill, keywords: "sage expert deep thinking uzman derin düşünme akıl yürütme personas kişilikler" },
      { id: "customizations", label: "settings.customizations", desc: "settings.customizationsDesc", icon: IconPlug, keywords: "mcp lsp skill server sunucu tool araç plugin eklenti entegrasyon" },
      { id: "environments", label: "settings.environments", desc: "settings.environmentsDesc", icon: IconServer, keywords: "environment ortam toolchain araç zinciri runtime server" },
      { id: "remote", label: "settings.remote", desc: "settings.remoteDesc", icon: IconDevice, keywords: "remote phone telefon uzaktan pair qr" },
    ],
  },
  {
    label: "settings.groupSystem",
    items: [
      { id: "projects", label: "settings.projects", desc: "settings.projectsDesc", icon: IconFolder, keywords: "project proje workspace klasör git agent instructions talimat" },
      { id: "running", label: "settings.running", desc: "settings.runningDesc", icon: IconJobs, keywords: "running jobs işler background arka plan daemon queue kuyruk" },
      { id: "developer", label: "settings.developer", desc: "settings.developerDesc", icon: IconTerminal, keywords: "developer geliştirici debug diagnostics tanılama logs log version sürüm" },
      { id: "account", label: "settings.account", desc: "settings.accountDesc", icon: IconKey, keywords: "account hesap provider sağlayıcı key anahtar local yerel" },
      { id: "about", label: "settings.about", desc: "settings.aboutDesc", icon: IconInfo, keywords: "version sürüm electron core app" },
    ],
  },
];

const SECTIONS: SectionDef[] = GROUPS.flatMap((g) => g.items);
const SECTION_BY_ID = Object.fromEntries(SECTIONS.map((section) => [section.id, section])) as Record<SettingsTab, SectionDef>;

interface SearchEntry {
  page: SettingsTab;
  label: Key;
  keywords: string;
}

// Every searchable setting, so typing a row name lands on the page that owns it.
const SEARCH_INDEX: SearchEntry[] = [
  { page: "general", label: "settings.interfaceLanguage", keywords: "language locale dil" },
  { page: "appearance", label: "settings.colorTheme", keywords: "theme dark light system tema koyu açık" },
  { page: "appearance", label: "settings.motion", keywords: "animation animate reduce azaltılmış" },
  { page: "chat", label: "settings.foldTurns", keywords: "collapse fold turns katla" },
  { page: "chat", label: "settings.showThinking", keywords: "reasoning thinking rows düşünme" },
  { page: "chat", label: "settings.autoCompact", keywords: "summarize summary compact özet" },
  { page: "chat", label: "settings.compactAt", keywords: "threshold percent compact eşik" },
  { page: "notifications", label: "settings.notifications", keywords: "notification notify bildirim sound ses" },
  { page: "notifications", label: "settings.notifyDone", keywords: "finished done bildirim notification" },
  { page: "notifications", label: "settings.notifyPermission", keywords: "permission izin notification bildirim" },
  { page: "notifications", label: "settings.notifyQuestion", keywords: "question soru notification bildirim" },
  { page: "notifications", label: "settings.notifyDoneMin", keywords: "minimum seconds duration süre saniye" },
  { page: "notifications", label: "settings.notifySound", keywords: "sound ses audio cue" },
  { page: "import", label: "settings.importChats", keywords: "import chat transfer içe aktar sohbet claude codex gemini chatgpt" },
  { page: "models", label: "settings.largeModel", keywords: "main model primary ana model" },
  { page: "models", label: "settings.smallModel", keywords: "small model quick küçük model" },
  { page: "models", label: "settings.providers", keywords: "provider account login api key sağlayıcı hesap" },
  { page: "models", label: "usage.section", keywords: "usage kullanım token cost maliyet" },
  { page: "permissions", label: "settings.sectionPermissionMode", keywords: "permission mode manual auto plan bypass izin mod" },
  { page: "permissions", label: "settings.sectionAuditMode", keywords: "audit mode denetim mod güvenlik security" },
  { page: "permissions", label: "settings.computerUse", keywords: "computer bilgisayar kontrol mouse klavye" },
  { page: "permissions", label: "settings.agentMode", keywords: "agent mode ajan mod" },
  { page: "security", label: "security.playbooksTitle", keywords: "security güvenlik playbook opplan roe pentest" },
  { page: "security", label: "security.chains", keywords: "security güvenlik chain saldırı zinciri finding bulgu" },
  { page: "security", label: "security.auditTitle", keywords: "security güvenlik audit log denetim" },
  { page: "security", label: "security.killSwitch", keywords: "security güvenlik kill switch emergency acil durdur" },
  { page: "browser", label: "bset.engine", keywords: "search engine arama motoru browser tarayıcı" },
  { page: "browser", label: "vault.title", keywords: "password şifre vault kasa" },
  { page: "browser", label: "addr.title", keywords: "address adres autofill" },
  { page: "browser", label: "web.history", keywords: "history geçmiş" },
  { page: "browser", label: "web.extensions", keywords: "extension eklenti" },
  { page: "agents", label: "settings.agentList", keywords: "agents subagents ajanlar" },
  { page: "agents", label: "settings.agentAccess", keywords: "access erişim read only salt okunur" },
  { page: "sage", label: "settings.sage", keywords: "sage expert deep thinking uzman derin düşünme persona kişilikler" },
  { page: "sage", label: "sage.evidenceGates", keywords: "sage evidence gates kanıt kanit quality" },
  { page: "sage", label: "sage.decisionRecord", keywords: "sage decision record karar kaydı" },
  { page: "sage", label: "sage.reasoningBoost", keywords: "sage reasoning effort akıl yürütme" },
  { page: "customizations", label: "settings.mcp", keywords: "mcp server server araç tool" },
  { page: "customizations", label: "settings.lsp", keywords: "lsp language server dil sunucusu diagnostics" },
  { page: "customizations", label: "settings.skills", keywords: "skill skills yetenek" },
  { page: "environments", label: "env.sectionTools", keywords: "environment ortam toolchain runtime" },
  { page: "projects", label: "projects.current", keywords: "project proje workspace git folder klasör" },
  { page: "projects", label: "projects.agent", keywords: "project agent proje ajanı model mode" },
  { page: "running", label: "running.sectionJobs", keywords: "jobs işler background arka plan" },
  { page: "running", label: "running.sectionDaemon", keywords: "daemon jobs mission control" },
  { page: "developer", label: "dev.sectionVersions", keywords: "version sürüm developer geliştirici" },
  { page: "developer", label: "dev.sectionDiagnostics", keywords: "diagnostics tanılama logs debug" },
  { page: "account", label: "account.sectionProviders", keywords: "account hesap provider sağlayıcı" },
  { page: "remote", label: "settings.remote", keywords: "remote control phone qr uzaktan telefon" },
  { page: "shortcuts", label: "settings.shortcuts", keywords: "keyboard shortcut keybinding klavye kısayol" },
  { page: "about", label: "settings.appVersion", keywords: "version sürüm" },
  { page: "about", label: "settings.coreVersion", keywords: "core version çekirdek sürüm" },
  { page: "about", label: "settings.project", keywords: "project workspace proje klasör" },
];

function fold(value: string): string {
  return value.trim().toLocaleLowerCase().replace(/i\u0307/g, "i");
}

function General() {
  const ui = useApp((s) => s.ui);
  const setUI = useApp((s) => s.setUI);
  return (
    <Section title={t("settings.sectionLanguage")}>
      <Card>
        <Row title={t("settings.interfaceLanguage")} hint={t("settings.languageHint")}>
          <Segmented
            label={t("settings.interfaceLanguage")}
            value={ui.lang}
            options={[
              { value: "system", label: t("common.system") },
              { value: "tr", label: "Türkçe" },
              { value: "en", label: "English" },
            ]}
            onChange={(v) => {
              if (v === ui.lang) return;
              setUI("lang", v);
              void (async () => {
                try {
                  await window.atlas?.setUI("lang", v);
                } catch {
                  // Reload anyway so the in-memory preference applies.
                }
                reloadKeepingChat();
              })();
            }}
          />
        </Row>
      </Card>
    </Section>
  );
}

function Appearance() {
  const theme = useApp((s) => s.theme);
  const motion = useApp((s) => s.motion);
  const setTheme = useApp((s) => s.setTheme);
  const setMotion = useApp((s) => s.setMotion);
  return (
    <>
      <Section title={t("settings.sectionTheme")}>
        <Card>
          <Row title={t("settings.colorTheme")}>
            <Segmented
              label={t("settings.colorTheme")}
              value={theme}
              options={[
                { value: "system", label: t("common.system") },
                { value: "light", label: t("settings.light") },
                { value: "dark", label: t("settings.dark") },
              ]}
              onChange={setTheme}
            />
          </Row>
        </Card>
      </Section>
      <Section title={t("settings.sectionMotion")}>
        <Card>
          <Row title={t("settings.motion")} hint={t("settings.motionHint")}>
            <Segmented
              label={t("settings.motion")}
              value={motion}
              options={[
                { value: "system", label: t("common.system") },
                { value: "full", label: t("settings.motionFull") },
                { value: "reduce", label: t("settings.motionReduce") },
              ]}
              onChange={setMotion}
            />
          </Row>
        </Card>
      </Section>
    </>
  );
}

function Chat() {
  const ui = useApp((s) => s.ui);
  const setUI = useApp((s) => s.setUI);
  const settings = useApp((s) => s.settings);
  const setCompaction = useApp((s) => s.setCompaction);
  const [percent, setPercent] = useState(String(settings?.auto_compact_at || ""));
  useEffect(() => setPercent(String(settings?.auto_compact_at || "")), [settings?.auto_compact_at]);
  return (
    <>
      <Section title={t("settings.sectionConversation")}>
        <Card>
          <Row title={t("settings.foldTurns")} hint={t("settings.foldTurnsHint")}>
            <Switch label={t("settings.foldTurns")} checked={ui.foldTurns} onChange={(v) => setUI("foldTurns", v)} />
          </Row>
          <Row title={t("settings.showThinking")}>
            <Switch label={t("settings.showThinking")} checked={ui.showThinking} onChange={(v) => setUI("showThinking", v)} />
          </Row>
        </Card>
      </Section>
      <Section title={t("settings.sectionContext")}>
        <Card>
          <Row title={t("settings.autoCompact")} hint={t("settings.autoCompactHint")}>
            <Switch label={t("settings.autoCompact")} checked={settings?.auto_compact ?? true} onChange={(enabled) => void setCompaction({ enabled })} />
          </Row>
          <Row title={t("settings.compactAt")} hint={t("settings.compactAtHint")}>
            <input
              className="number-input"
              type="number"
              min={0}
              max={99}
              step={1}
              disabled={!(settings?.auto_compact ?? true)}
              value={percent}
              placeholder={t("common.auto")}
              aria-label={t("settings.compactAt")}
              onChange={(e) => setPercent(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  (e.currentTarget as HTMLInputElement).blur();
                }
              }}
              onBlur={() => {
                const raw = percent.trim();
                const current = settings?.auto_compact_at ?? 0;
                if (raw === "") {
                  if (current !== 0) void setCompaction({ percent: 0 });
                  return;
                }
                const parsed = Number(raw);
                if (!Number.isInteger(parsed) || parsed < 1 || parsed > 99) {
                  setPercent(current ? String(current) : "");
                  return;
                }
                if (parsed !== current) void setCompaction({ percent: parsed });
              }}
            />
          </Row>
        </Card>
      </Section>
    </>
  );
}

function ShortcutRow({ shortcut }: { shortcut: Shortcut }) {
  const overrides = useApp((s) => s.ui.shortcuts);
  const setUI = useApp((s) => s.setUI);
  const [recording, setRecording] = useState(false);
  const [clash, setClash] = useState<{ keys: string; holder: Shortcut } | null>(null);
  const keys = keysOf(shortcut, overrides);
  const changed = shortcut.id in overrides;

  useEffect(() => {
    if (!recording) return;
    // Ahead of everything else, so the keys only land here: Esc must not
    // close the dialog and a chord in use must not run its shortcut.
    const onKey = (e: KeyboardEvent) => {
      if (e.isComposing) return;
      e.preventDefault();
      e.stopPropagation();
      if (e.key === "Escape") {
        setRecording(false);
        return;
      }
      if ((e.key === "Backspace" || e.key === "Delete") && !e.ctrlKey && !e.metaKey && !e.altKey) {
        setUI("shortcuts", rebind(shortcut.id, "", overrides));
        setClash(null);
        setRecording(false);
        return;
      }
      if (!canBind(e)) return;
      const next = chord(e);
      if (!next) return;
      const holder = holderOf(next, overrides, shortcut.id);
      setRecording(false);
      if (holder) setClash({ keys: next, holder });
      else setUI("shortcuts", rebind(shortcut.id, next, overrides));
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [recording, overrides, shortcut.id, setUI]);

  const reset = () => {
    const { [shortcut.id]: _, ...rest } = overrides;
    setUI("shortcuts", rest);
    setClash(null);
  };

  return (
    <div className="shortcut-row" data-recording={recording || undefined}>
      <div className="shortcut-main">
        <span className="shortcut-name">{t(shortcut.label)}</span>
        {changed && (
          <Tip label={t("shortcuts.reset")}>
            <button type="button" className="icon-button" data-size="xs" aria-label={t("shortcuts.reset")} onClick={reset}>
              <IconReset />
            </button>
          </Tip>
        )}
        <button
          type="button"
          className="shortcut-keys"
          aria-label={`${t(shortcut.label)}: ${keys.join(", ") || t("shortcuts.none")}`}
          onClick={() => {
            setClash(null);
            setRecording(!recording);
          }}
          onBlur={() => setRecording(false)}
        >
          {recording ? <span className="shortcut-prompt">{t("shortcuts.record")}</span> : keys.length > 0 ? keys.map((k) => <Kbd key={k} keys={k} />) : <span className="shortcut-prompt">{t("shortcuts.none")}</span>}
        </button>
      </div>
      {clash && (
        <div className="shortcut-clash">
          <Kbd keys={clash.keys} />
          <span>
            {t("shortcuts.taken")} {t(clash.holder.label)}
          </span>
          {!clash.holder.info && (
            <button
              type="button"
              className="link-button"
              onClick={() => {
                setUI("shortcuts", rebind(shortcut.id, clash.keys, overrides));
                setClash(null);
              }}
            >
              {t("shortcuts.replace")}
            </button>
          )}
          <button type="button" className="link-button" onClick={() => setClash(null)}>
            {t("common.cancel")}
          </button>
        </div>
      )}
    </div>
  );
}

function Shortcuts() {
  const overrides = useApp((s) => s.ui.shortcuts);
  const setUI = useApp((s) => s.setUI);
  const [query, setQuery] = useState("");
  const q = fold(query);
  const matches = (s: Shortcut) => !q || fold(t(s.label)).includes(q) || keysOf(s, overrides).some((k) => fold(k).includes(q));
  const shown = SHORTCUTS.filter((s) => !s.info && matches(s));
  const fixed = SHORTCUTS.filter((s) => s.info && matches(s));
  return (
    <div className="settings-stack">
      <p className="settings-note settings-note-first">{t("shortcuts.hint")}</p>
      <div className="shortcut-tools">
        <label className="search search-boxed">
          <IconSearch />
          <input value={query} placeholder={t("shortcuts.search")} aria-label={t("shortcuts.search")} onChange={(e) => setQuery(e.target.value)} />
        </label>
        <ConfirmButton
          label={t("shortcuts.resetAll")}
          confirmLabel={t("shortcuts.resetAll")}
          disabled={Object.keys(overrides).length === 0}
          onConfirm={() => setUI("shortcuts", {})}
        />
      </div>
      {shown.length > 0 ? (
        <Card className="shortcut-list">
          {shown.map((s) => (
            <ShortcutRow key={s.id} shortcut={s} />
          ))}
        </Card>
      ) : fixed.length === 0 ? (
        <Empty>{t("settings.noMatch").replace("{query}", query.trim())}</Empty>
      ) : null}
      {fixed.length > 0 && (
        <>
          <h3 className="settings-heading">{t("shortcuts.fixed")}</h3>
          <Card className="shortcut-list">
            {fixed.map((s) => (
              <div className="shortcut-row" key={s.id}>
                <div className="shortcut-main">
                  <span className="shortcut-name">{t(s.label)}</span>
                  <span className="shortcut-fixed">
                    {s.keys.map((k) => (
                      <Kbd key={k} keys={k} />
                    ))}
                  </span>
                </div>
              </div>
            ))}
          </Card>
        </>
      )}
    </div>
  );
}

function About() {
  const [info, setInfo] = useState<{ version: string; core: string; electron: string; packaged: boolean } | null>(null);
  const project = useApp((s) => s.workspace?.path ?? "");
  const toast = useApp((s) => s.toast);
  useEffect(() => {
    let cancelled = false;
    void window.atlas
      ?.appInfo()
      .then((next) => {
        if (!cancelled) setInfo(next);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, []);
  const copyInfo = () => {
    const text = `Atlas ${info?.version ?? "—"}\nCore ${info?.core ?? "—"}\nElectron ${info?.electron ?? "—"}\nProject ${project || "—"}`;
    void navigator.clipboard
      .writeText(text)
      .then(() => toast(t("settings.copied")))
      .catch(() => {});
  };
  return (
    <Section
      title={t("settings.sectionAbout")}
      action={
        <button type="button" className="button" onClick={copyInfo}>
          <IconCopy />
          <span>{t("common.copy")}</span>
        </button>
      }
    >
      <Card>
        <Row title={t("settings.appVersion")}>{info?.version ?? "—"}</Row>
        <Row title={t("settings.coreVersion")}>{info?.core ?? "—"}</Row>
        <Row title="Electron">{info?.electron ?? "—"}</Row>
        <Row title={t("settings.project")}>
          <button
            type="button"
            className="link-button project-path"
            title={project || undefined}
            disabled={!project}
            onClick={() => {
              if (project) void window.atlas?.reveal(project);
            }}
          >
            {project || "—"}
          </button>
        </Row>
      </Card>
    </Section>
  );
}

const PAGES: Record<SettingsTab, () => ReactNode> = {
  general: General,
  appearance: Appearance,
  chat: Chat,
  notifications: NotificationsPage,
  shortcuts: Shortcuts,
  import: ImportPage,
  models: ModelsPage,
  permissions: PermissionsPage,
  security: SecurityPage,
  browser: BrowserPage,
  agents: AgentsPage,
  sage: SagePage,
  customizations: CustomizationsPage,
  environments: EnvironmentsPage,
  remote: RemoteControl,
  projects: ProjectsPage,
  running: RunningPage,
  developer: DeveloperPage,
  account: AccountPage,
  about: About,
};

export function SettingsDialog() {
  const open = useApp((s) => s.dialog === "settings");
  const close = useApp((s) => s.openDialog);
  const tab = useApp((s) => s.settingsTab);
  const openSettings = useApp((s) => s.openSettings);
  const [query, setQuery] = useState("");
  const [activeResult, setActiveResult] = useState(0);
  const [version, setVersion] = useState("");
  const searchRef = useRef<HTMLInputElement>(null);
  const mainRef = useRef<HTMLDivElement>(null);
  const resultsId = useId();

  const selectTab = (next: SettingsTab) => openSettings(next);

  useEffect(() => {
    if (!open) {
      setQuery("");
      setActiveResult(0);
      return;
    }
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "f") {
        e.preventDefault();
        searchRef.current?.focus();
        searchRef.current?.select();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open]);

  useEffect(() => {
    let cancelled = false;
    void window.atlas
      ?.appInfo()
      .then((info) => {
        if (!cancelled) setVersion(info?.version ?? "");
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, []);

  const foldedQuery = fold(query);
  const results = useMemo(() => {
    if (!foldedQuery) return [];
    return SEARCH_INDEX.map((entry, order) => {
      const section = SECTION_BY_ID[entry.page];
      const label = fold(t(entry.label));
      const haystack = fold(`${t(entry.label)} ${t(section.label)} ${t(section.desc)} ${section.keywords} ${entry.keywords}`);
      if (!haystack.includes(foldedQuery)) return null;
      const score = label.startsWith(foldedQuery) ? 0 : label.includes(foldedQuery) ? 1 : 2;
      return { entry, order, score };
    })
      .filter((item): item is { entry: SearchEntry; order: number; score: number } => item !== null)
      .sort((a, b) => a.score - b.score || a.order - b.order)
      .map((item) => item.entry);
  }, [foldedQuery]);

  useEffect(() => {
    setActiveResult(0);
  }, [query]);

  useEffect(() => {
    if (!foldedQuery || results.length === 0) return;
    document.getElementById(`${resultsId}-${activeResult}`)?.scrollIntoView({ block: "nearest" });
  }, [activeResult, foldedQuery, results.length, resultsId]);

  const chooseResult = (entry: SearchEntry) => {
    selectTab(entry.page);
    setQuery("");
    setActiveResult(0);
    requestAnimationFrame(() => {
      mainRef.current?.querySelector<HTMLElement>('.settings-page[data-state="active"]')?.focus({ preventScroll: true });
    });
  };

  const onSearchKeyDown = (e: ReactKeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Escape" && query) {
      e.preventDefault();
      e.stopPropagation();
      setQuery("");
      return;
    }
    if (results.length === 0) return;
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setActiveResult((i) => (i + 1) % results.length);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActiveResult((i) => (i - 1 + results.length) % results.length);
    } else if (e.key === "Enter") {
      e.preventDefault();
      const chosen = results[activeResult];
      if (chosen) chooseResult(chosen);
    }
  };

  const clearSearch = () => {
    setQuery("");
    searchRef.current?.focus();
  };

  return (
    <Modal open={open} onClose={() => close(null)} title={t("sidebar.settings")} hideTitle className="settings">
      <Tabs.Root className="settings-body" orientation="vertical" value={tab} onValueChange={(value) => selectTab(value as SettingsTab)}>
        <aside className="settings-sidebar">
          <div className="settings-search">
            <IconSearch />
            <input
              ref={searchRef}
              type="text"
              role="combobox"
              aria-label={t("settings.search")}
              aria-autocomplete="list"
              aria-expanded={foldedQuery.length > 0}
              aria-controls={foldedQuery && results.length > 0 ? resultsId : undefined}
              aria-activedescendant={foldedQuery && results.length > 0 ? `${resultsId}-${activeResult}` : undefined}
              placeholder={t("settings.search")}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={onSearchKeyDown}
            />
            {query && (
              <button type="button" className="settings-search-clear" aria-label={t("settings.clearSearch")} onClick={clearSearch}>
                <IconClose />
              </button>
            )}
          </div>
          {foldedQuery ? (
            <div className="settings-results">
              {results.length > 0 && <div className="settings-results-count">{t("settings.results").replace("{count}", String(results.length))}</div>}
              {results.length === 0 ? (
                <p className="settings-search-empty">{t("settings.noMatch").replace("{query}", query.trim())}</p>
              ) : (
                <div id={resultsId} role="listbox" aria-label={t("settings.searchResults")} className="settings-result-list">
                  {results.map((entry, index) => {
                    const section = SECTION_BY_ID[entry.page];
                    return (
                      <button
                        key={`${entry.page}:${entry.label}`}
                        id={`${resultsId}-${index}`}
                        type="button"
                        role="option"
                        aria-selected={index === activeResult}
                        className="settings-result"
                        data-active={index === activeResult || undefined}
                        onMouseEnter={() => setActiveResult(index)}
                        onMouseDown={(e) => e.preventDefault()}
                        onClick={() => chooseResult(entry)}
                      >
                        <span className="settings-result-label">{t(entry.label)}</span>
                        <span className="settings-result-page">{t(section.label)}</span>
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          ) : (
            <Tabs.List className="settings-nav" aria-label={t("sidebar.settings")}>
              {GROUPS.map((group) => (
                <div className="settings-nav-group" key={group.label}>
                  <div className="settings-nav-heading">{t(group.label)}</div>
                  <div className="settings-nav-items">
                    {group.items.map((item) => {
                      const Icon = item.icon;
                      return (
                        <Tabs.Trigger key={item.id} value={item.id} className="settings-tab" data-page={item.id}>
                          <Icon />
                          <span>{t(item.label)}</span>
                        </Tabs.Trigger>
                      );
                    })}
                  </div>
                </div>
              ))}
            </Tabs.List>
          )}
          <div className="settings-sidebar-foot">
            <span>{t("settings.autoSave")}</span>
            <span className="settings-foot-brand">
              <AtlasMark width={13} height={13} />
              <span>Atlas{version ? ` ${version}` : ""}</span>
            </span>
          </div>
        </aside>
        <div className="settings-main" ref={mainRef}>
          <button type="button" className="settings-close" aria-label={t("common.close")} onClick={() => close(null)}>
            <IconClose />
          </button>
          {SECTIONS.map((item) => {
            const Page = PAGES[item.id];
            return (
              <Tabs.Content key={item.id} value={item.id} tabIndex={-1} className="settings-page">
                <div className="settings-page-inner">
                  <header className="settings-page-head">
                    <h2>{t(item.label)}</h2>
                    <p>{t(item.desc)}</p>
                  </header>
                  <div className="settings-page-sections">
                    <Page />
                  </div>
                </div>
              </Tabs.Content>
            );
          })}
        </div>
      </Tabs.Root>
    </Modal>
  );
}
