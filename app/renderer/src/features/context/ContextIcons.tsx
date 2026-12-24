// Category glyphs for the Context panel, drawn on the app's 16px grid.

import type { CSSProperties, ReactNode, SVGProps } from "react";
import type { ContextCategory } from "../../lib/context";

type Props = SVGProps<SVGSVGElement> & { size?: number };

function Glyph({ children, size = 13, ...props }: Props & { children: ReactNode }) {
  return (
    <svg width={size} height={size} viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" {...props}>
      {children}
    </svg>
  );
}

export const CATEGORY_PATHS: Record<ContextCategory, ReactNode> = {
  shell: (
    <>
      <rect x="2" y="2.75" width="12" height="10.5" rx="2" />
      <path d="m5 6.5 2 1.5-2 1.5M8.5 10h3" />
    </>
  ),
  agents: (
    <>
      <circle cx="4" cy="4" r="1.5" />
      <circle cx="4" cy="12" r="1.5" />
      <circle cx="12" cy="8" r="1.5" />
      <path d="M5.5 4h2.25A4.25 4.25 0 0 1 12 8.25M5.5 12h2.25A4.25 4.25 0 0 0 12 7.75" />
    </>
  ),
  codemode: (
    <>
      <path d="m5.5 4.5-3 3.5 3 3.5M10.5 4.5l3 3.5-3 3.5M9.25 3l-2.5 10" />
    </>
  ),
  files: (
    <>
      <path d="M4 2.25h5l3 3v8.5H4z" />
      <path d="M9 2.25v3h3M6.25 8h3.5M6.25 10.5h2.5" />
    </>
  ),
  media: (
    <>
      <rect x="2" y="3" width="12" height="10" rx="1.75" />
      <circle cx="5.5" cy="6.25" r="1" />
      <path d="m2.75 11.25 3.25-3 2.25 2 1.75-1.5 3.25 2.5" />
    </>
  ),
  chat: (
    <>
      <path d="M8 2.5a5.5 5.5 0 0 0-4.7 8.35L2.75 13.5l2.9-.7A5.5 5.5 0 1 0 8 2.5Z" />
      <path d="M5.75 7.25h4.5M5.75 9.25h2.75" />
    </>
  ),
  reasoning: (
    <>
      <path d="M6.25 3.25A2.25 2.25 0 0 0 4 5.5v.5a2.25 2.25 0 0 0-1.25 4.1A2.25 2.25 0 0 0 5.5 12.75h.75V3.25Z" />
      <path d="M9.75 3.25A2.25 2.25 0 0 1 12 5.5v.5a2.25 2.25 0 0 1 1.25 4.1 2.25 2.25 0 0 1-2.75 2.65h-.75V3.25Z" />
      <path d="M6.25 6.5h1M8.75 6.5h1M6.25 9.25h1M8.75 9.25h1" />
    </>
  ),
  skills: (
    <>
      <path d="m8 2.5 5.75 2.75L8 8 2.25 5.25 8 2.5Z" />
      <path d="M4 7v3.25c0 1 1.8 1.75 4 1.75s4-.75 4-1.75V7M13.75 5.25v4.25" />
    </>
  ),
  cm_catalog: (
    <>
      <path d="M6 4h7.25M6 8h7.25M6 12h7.25" />
      <circle cx="3" cy="4" r=".7" fill="currentColor" stroke="none" />
      <circle cx="3" cy="8" r=".7" fill="currentColor" stroke="none" />
      <circle cx="3" cy="12" r=".7" fill="currentColor" stroke="none" />
    </>
  ),
  mcp: (
    <>
      <path d="M5.5 2.5v3M10.5 2.5v3" />
      <path d="M3.5 5.5h9v2.25a4.5 4.5 0 0 1-4.5 4.5 4.5 4.5 0 0 1-4.5-4.5Z" />
      <path d="M8 12.25v1.5" />
    </>
  ),
  agents_local: (
    <>
      <path d="M2 4.25a1 1 0 0 1 1-1h3l1.5 1.5H13a1 1 0 0 1 1 1v6a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1Z" />
      <path d="M2 6.25h12" />
    </>
  ),
  agents_global: (
    <>
      <circle cx="8" cy="8" r="5.5" />
      <path d="M2.5 8h11M8 2.5c1.5 1.5 2.25 3.3 2.25 5.5S9.5 12 8 13.5C6.5 12 5.75 10.3 5.75 8S6.5 4 8 2.5Z" />
    </>
  ),
  baseline: (
    <>
      <path d="M2.5 4.5h6M11.5 4.5h2M2.5 8h2M7.5 8h6M2.5 11.5h4.5M10 11.5h3.5" />
      <circle cx="10" cy="4.5" r="1.5" />
      <circle cx="6" cy="8" r="1.5" />
      <circle cx="8.5" cy="11.5" r="1.5" />
    </>
  ),
  compaction: (
    <>
      <rect x="2.25" y="2.75" width="11.5" height="3" rx="1" />
      <path d="M3.5 5.75v6.25a1 1 0 0 0 1 1h7a1 1 0 0 0 1-1V5.75M6.5 8.75h3" />
    </>
  ),
  notices: (
    <>
      <circle cx="8" cy="8" r="5.5" />
      <path d="M8 7.25v3M8 5.25h.01" />
    </>
  ),
  unattributed: (
    <>
      <circle cx="4" cy="4" r="1" fill="currentColor" stroke="none" />
      <circle cx="8" cy="4" r="1" fill="currentColor" stroke="none" />
      <circle cx="12" cy="4" r="1" fill="currentColor" stroke="none" />
      <circle cx="4" cy="8" r="1" fill="currentColor" stroke="none" />
      <circle cx="8" cy="8" r="1" fill="currentColor" stroke="none" />
      <circle cx="12" cy="8" r="1" fill="currentColor" stroke="none" />
      <circle cx="4" cy="12" r="1" fill="currentColor" stroke="none" />
      <circle cx="8" cy="12" r="1" fill="currentColor" stroke="none" />
      <circle cx="12" cy="12" r="1" fill="currentColor" stroke="none" />
    </>
  ),
};

export function CategoryIcon({ id, size = 13, style, ...props }: Props & { id: ContextCategory; style?: CSSProperties }) {
  return (
    <Glyph size={size} style={style} {...props}>
      {CATEGORY_PATHS[id]}
    </Glyph>
  );
}

export function GlyphIcon({ name, size = 13, ...props }: Props & { name: "chevron" | "dots" }) {
  return <Glyph size={size} {...props}>{name === "chevron" ? <path d="m6 4 4 4-4 4" /> : null}</Glyph>;
}
