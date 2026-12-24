// The small glyphs of the Review and Files panels, drawn on a 16px grid to
// match the host's chrome: the review mark, the panel toggle, the file arrows,
// the line folding and layout controls, and the coloured Open-in folder.

import type { ReactNode, SVGProps } from "react";

type Props = SVGProps<SVGSVGElement>;

function Stroke({ children, ...props }: Props & { children: ReactNode }) {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" {...props}>
      {children}
    </svg>
  );
}

/** The review mark: a bracket with two change blocks; also the panel toggle. */
export const IconReview = (p: Props) => (
  <Stroke {...p}>
    <path d="M5.25 3.5h-1a1 1 0 0 0-1 1v7a1 1 0 0 0 1 1h1" />
    <rect x="6.75" y="3.5" width="5.75" height="3.25" rx="0.6" />
    <rect x="6.75" y="9.25" width="5.75" height="3.25" rx="0.6" />
  </Stroke>
);

export const IconReviewLines = (p: Props) => (
  <Stroke {...p}>
    <path d="M3 4.25h10M3 8h7.25M3 11.75h10" />
  </Stroke>
);

export const IconArrowThinLeft = (p: Props) => (
  <Stroke {...p}>
    <path d="M12.5 8h-9M7 3.5 2.5 8 7 12.5" />
  </Stroke>
);

export const IconArrowThinRight = (p: Props) => (
  <Stroke {...p}>
    <path d="M3.5 8h9M9 3.5 13.5 8 9 12.5" />
  </Stroke>
);

/** Show all lines: arrows outward from a rule. */
export const IconExpandLines = (p: Props) => (
  <Stroke {...p}>
    <path d="M5.5 4.5 8 2l2.5 2.5M5.5 11.5 8 14l2.5-2.5M2.75 8h10.5" />
  </Stroke>
);

/** Hide unchanged lines: arrows inward toward a rule. */
export const IconCollapseLines = (p: Props) => (
  <Stroke {...p}>
    <path d="M5.5 2 8 4.5 10.5 2M5.5 14 8 11.5 10.5 14M2.75 8h10.5" />
  </Stroke>
);

/** Unified diff: one column with two lines. */
export const IconUnified = (p: Props) => (
  <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinejoin="round" aria-hidden="true" {...p}>
    <rect x="2.5" y="3" width="11" height="10" rx="1" />
    <path d="M5 6.5h6M5 9.5h6" strokeWidth="2.1" />
  </svg>
);

/** Split diff: two columns side by side. */
export const IconSplit = (p: Props) => (
  <Stroke {...p}>
    <rect x="2.5" y="3" width="11" height="10" rx="1" />
    <path d="M8 3v10" />
  </Stroke>
);

export const IconChevronSmall = (p: Props) => (
  <Stroke {...p}>
    <path d="m4.5 6.25 3.5 3.5 3.5-3.5" />
  </Stroke>
);

export const IconChevronRightSmall = (p: Props) => (
  <Stroke {...p}>
    <path d="m6.25 4.5 3.5 3.5-3.5 3.5" />
  </Stroke>
);

export const IconChevronUpSmall = (p: Props) => (
  <Stroke {...p}>
    <path d="m4.5 9.75 3.5-3.5 3.5 3.5" />
  </Stroke>
);

/** The coloured folder of the Open-in split button. */
export const IconFolderColor = (p: Props) => (
  <svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true" {...p}>
    <path d="M1.6 4.3c0-.5.4-.9.9-.9h3.2c.3 0 .5.1.7.3l1 1.1h6.1c.5 0 .9.4.9.9v6.9c0 .5-.4.9-.9.9H2.5a.9.9 0 0 1-.9-.9V4.3Z" fill="#f3c542" />
    <path d="M1.6 4.3c0-.5.4-.9.9-.9h3.2c.3 0 .5.1.7.3l.8.9H1.6V4.3Z" fill="#ffd866" />
    <rect x="3.8" y="9.2" width="6.4" height="2.7" rx="0.5" fill="#2f7df6" />
    <path d="M4.9 9.6h4.2" stroke="#8bb8ff" strokeWidth="0.8" strokeLinecap="round" />
  </svg>
);

export const IconCopyStroke = (p: Props) => (
  <Stroke {...p}>
    <rect x="5.5" y="5.5" width="8" height="8" rx="1.4" />
    <path d="M10.75 3.75V3.5a1.25 1.25 0 0 0-1.25-1.25H4A1.25 1.25 0 0 0 2.75 3.5v5.5A1.25 1.25 0 0 0 4 10.25h.25" />
  </Stroke>
);

export const IconEllipsis = (p: Props) => (
  <svg width="16" height="16" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true" {...p}>
    <circle cx="3.25" cy="8" r="1.1" />
    <circle cx="8" cy="8" r="1.1" />
    <circle cx="12.75" cy="8" r="1.1" />
  </svg>
);

export const IconFolderOutline = (p: Props) => (
  <svg width="20" height="20" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" {...p}>
    <path d="M2.5 5.25c0-.69.56-1.25 1.25-1.25h4.1l1.65 1.75h6.75c.69 0 1.25.56 1.25 1.25v7.75c0 .69-.56 1.25-1.25 1.25H3.75c-.69 0-1.25-.56-1.25-1.25V5.25Z" />
  </svg>
);

export const IconGitignore = (p: Props) => (
  <svg width="20" height="20" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" {...p}>
    <path d="M3.5 5.25h13c.69 0 1.25.56 1.25 1.25v7c0 .69-.56 1.25-1.25 1.25h-13c-.69 0-1.25-.56-1.25-1.25V6.5c0-.69.56-1.25 1.25-1.25Z" />
    <path d="M6 7.75v4.5M6 7.75h2.25M6 10h1.75M6 12.25h2.25M10.75 8.5h3.5" />
  </svg>
);

export const IconCheckSmall = (p: Props) => (
  <Stroke {...p}>
    <path d="m3.25 8.25 3 3 6.5-6.75" />
  </Stroke>
);

export const IconOpenExternal = (p: Props) => (
  <Stroke {...p}>
    <path d="M9.25 2.75h4V6.75M13.25 2.75 7.25 8.75M11.5 9.25v2.5a1.25 1.25 0 0 1-1.25 1.25H4a1.25 1.25 0 0 1-1.25-1.25V5.5A1.25 1.25 0 0 1 4 4.25h2.5" />
  </Stroke>
);

export const IconSearchSmall = (p: Props) => (
  <Stroke {...p}>
    <circle cx="7" cy="7" r="4.25" />
    <path d="m10.25 10.25 3 3" />
  </Stroke>
);
