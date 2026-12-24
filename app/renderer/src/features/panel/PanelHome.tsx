// The panel's home: the tools it can open, in a single column like OpenCode's
// new-tab page. The first four are the ones OpenCode offers (Review, Browser,
// Terminal, Open file); the rest are Atlas's own panel tools in the same shape.
// Design and Swarm are not panel tools, so they are left out of this list.

import type { ComponentType, ReactNode, SVGProps } from "react";
import { t, type Key } from "../../lib/i18n";
import { useKeys } from "../../lib/shortcuts";
import { IconChat, IconJobs, IconSummary } from "../../primitives/icons";
import { Kbd, Menu } from "../../primitives/ui";
import { usePanel, type PanelTool } from "../../stores/panel";

type GlyphProps = SVGProps<SVGSVGElement>;

function Glyph({ children, ...p }: GlyphProps & { children: ReactNode }) {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" {...p}>
      {children}
    </svg>
  );
}

/** The review mark on OpenCode's grid: a plus over a rule. */
const IconPanelReview = (p: GlyphProps) => (
  <Glyph {...p}>
    <path d="M8 3.5v6.5M4.25 6.75h7.5M4 12h8" />
  </Glyph>
);

const IconPanelGlobe = (p: GlyphProps) => (
  <Glyph {...p}>
    <circle cx="8" cy="8" r="5.6" />
    <ellipse cx="8" cy="8" rx="2.6" ry="5.6" />
    <path d="M2.4 8h11.2" />
  </Glyph>
);

const IconPanelTerminal = (p: GlyphProps) => (
  <Glyph {...p}>
    <rect x="2.75" y="2.75" width="10.5" height="10.5" rx="1" />
    <path d="m5.25 6 1.75 1.75L5.25 9.5M8.75 9.75h2" />
  </Glyph>
);

const IconPanelFolder = (p: GlyphProps) => (
  <Glyph {...p}>
    <path d="M2.5 4h3.2l1.5 1.75h6.3v6.75h-11z" />
  </Glyph>
);

const IconPanelPlus = (p: GlyphProps) => (
  <Glyph {...p}>
    <path d="M8 2.25v11.5M2.25 8h11.5" />
  </Glyph>
);

export type LaunchTool = PanelTool | "browser";

interface Launcher {
  tool: LaunchTool;
  label: Key;
  shortcut: string;
  icon: ComponentType<GlyphProps>;
}

const LAUNCHERS: Launcher[] = [
  { tool: "changes", label: "rv.title", shortcut: "rail1", icon: IconPanelReview },
  { tool: "browser", label: "panel.browser", shortcut: "railBrowser", icon: IconPanelGlobe },
  { tool: "terminal", label: "panel.terminal", shortcut: "railTerminal", icon: IconPanelTerminal },
  { tool: "files", label: "panel.file", shortcut: "rail2", icon: IconPanelFolder },
  { tool: "side", label: "panel.side", shortcut: "railSide", icon: IconChat },
  { tool: "context", label: "context.title", shortcut: "", icon: IconSummary },
  { tool: "jobs", label: "rail.jobs", shortcut: "rail3", icon: IconJobs },
];

export function launchTool(tool: LaunchTool): void {
  const panel = usePanel.getState();
  if (tool === "browser") {
    panel.addTab({ kind: "web" });
    return;
  }
  panel.openTool(tool, tool === "terminal" ? { fresh: true } : undefined);
}

function LaunchButton({ tool, label, shortcut, icon: Icon, index }: Launcher & { index: number }) {
  const keys = useKeys(shortcut);
  return (
    <div className="tool-cell" data-tool={tool} style={{ ["--vt-name" as string]: `tool-${tool}`, ["--i" as string]: index }}>
      <button type="button" className="launch-row" data-tool={tool} onClick={() => launchTool(tool)}>
        <Icon />
        <span className="launch-row-name">{t(label)}</span>
        {keys && <Kbd keys={keys} />}
      </button>
    </div>
  );
}

export function PanelHome() {
  return (
    <div className="newtab panel-home">
      <div className="newtab-body">
        <div className="launch-list">
          {LAUNCHERS.map((item, index) => (
            <LaunchButton key={item.tool} {...item} index={index} />
          ))}
        </div>
      </div>
    </div>
  );
}

/** The + button's menu: the same tools that the home page lists. */
export function PanelAddMenu() {
  const changes = useKeys("rail1");
  const browser = useKeys("railBrowser");
  const terminal = useKeys("railTerminal");
  const files = useKeys("rail2");
  const side = useKeys("railSide");
  const jobs = useKeys("rail3");
  const keys: Partial<Record<LaunchTool, string>> = { changes, browser, terminal, files, side, jobs };
  const items = LAUNCHERS.map(({ tool, label, icon: Icon }) => ({
    label: t(label),
    icon: <Icon />,
    keys: keys[tool],
    onSelect: () => launchTool(tool),
  }));
  return (
    <Menu
      side="bottom"
      align="start"
      className="panel-add-menu"
      trigger={
        <button type="button" className="icon-button ptab-add" aria-label={t("panel.newTab")}>
          <IconPanelPlus />
        </button>
      }
      items={items}
    />
  );
}
