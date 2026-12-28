// The panel's home: the tools it can open, in a single column like OpenCode's
// new-tab page. The first four are the ones OpenCode offers (Review, Browser,
// Terminal, Open file); the rest are Atlas's own panel tools in the same shape.
// Design and Swarm are not panel tools, so they are left out of this list.

import type { ComponentType, ReactNode, SVGProps } from "react";
import { t, type Key } from "../../lib/i18n";
import { useKeys } from "../../lib/shortcuts";
import { IconChatBubbles, IconJobs, IconLayers, IconReviewFile } from "../../primitives/icons";
import { Kbd, Menu } from "../../primitives/ui";
import { usePanel, type PanelTool } from "../../stores/panel";

type GlyphProps = SVGProps<SVGSVGElement>;

function Glyph({ children, ...p }: GlyphProps & { children: ReactNode }) {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" {...p}>
      {children}
    </svg>
  );
}

/** The launcher glyphs share Lucide's 24px grid and stroke, the same icon
 *  family OpenCode draws: globe, square-terminal, folder; the review, side
 *  chat, context and jobs marks come from the shared icon set. */
const IconPanelGlobe = (p: GlyphProps) => (
  <Glyph {...p}>
    <circle cx="12" cy="12" r="10" />
    <path d="M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20" />
    <path d="M2 12h20" />
  </Glyph>
);

const IconPanelTerminal = (p: GlyphProps) => (
  <Glyph {...p}>
    <path d="m7 11 2-2-2-2" />
    <path d="M11 13h4" />
    <rect width="18" height="18" x="3" y="3" rx="2" />
  </Glyph>
);

const IconPanelFolder = (p: GlyphProps) => (
  <Glyph {...p}>
    <path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z" />
  </Glyph>
);

const IconPanelPlus = (p: GlyphProps) => (
  <Glyph {...p}>
    <path d="M5 12h14M12 5v14" />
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
  { tool: "changes", label: "rv.title", shortcut: "rail1", icon: IconReviewFile },
  { tool: "browser", label: "panel.browser", shortcut: "railBrowser", icon: IconPanelGlobe },
  { tool: "terminal", label: "panel.terminal", shortcut: "railTerminal", icon: IconPanelTerminal },
  { tool: "files", label: "panel.file", shortcut: "rail2", icon: IconPanelFolder },
  { tool: "side", label: "panel.side", shortcut: "railSide", icon: IconChatBubbles },
  { tool: "context", label: "context.title", shortcut: "", icon: IconLayers },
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
