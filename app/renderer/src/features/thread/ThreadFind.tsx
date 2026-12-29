// Floating in-thread find bar (Ctrl+F) using the CSS Custom Highlight API
// so React-managed DOM nodes are never mutated during streaming or updates.

import { useEffect, useRef } from "react";
import { t } from "../../lib/i18n";
import { reducedMotion } from "../../lib/motion";
import { IconChevronDown, IconChevronUp, IconClose, IconSearch } from "../../primitives/icons";

interface ThreadFindProps {
  query: string;
  caseSensitive: boolean;
  total: number;
  activeIndex: number;
  containerRef: React.RefObject<HTMLDivElement | null>;
  onQueryChange(query: string): void;
  onToggleCase(): void;
  onPrev(): void;
  onNext(): void;
  onClose(): void;
}

const HIGHLIGHT_ALL = "atlas-find";
const HIGHLIGHT_ACTIVE = "atlas-find-active";

function hasCssHighlights(): boolean {
  return typeof CSS !== "undefined" && "highlights" in CSS && typeof Highlight !== "undefined";
}

function clearHighlights() {
  if (!hasCssHighlights()) return;
  const registry = (CSS as unknown as { highlights: Map<string, unknown> }).highlights;
  registry.delete(HIGHLIGHT_ALL);
  registry.delete(HIGHLIGHT_ACTIVE);
}

/** Collects DOM Ranges matching `query` inside `root` without modifying nodes. */
function collectRanges(root: HTMLElement, query: string, caseSensitive: boolean, max = 400): Range[] {
  if (!query) return [];
  const needle = caseSensitive ? query : query.toLowerCase();
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode(node) {
      const parent = node.parentElement;
      if (!parent) return NodeFilter.FILTER_REJECT;
      if (parent.closest(".thread-find, .selection-bar, script, style")) return NodeFilter.FILTER_REJECT;
      return NodeFilter.FILTER_ACCEPT;
    },
  });
  const ranges: Range[] = [];
  let current = walker.nextNode();
  while (current && ranges.length < max) {
    const value = current.nodeValue ?? "";
    const hay = caseSensitive ? value : value.toLowerCase();
    let from = 0;
    while (from <= hay.length - needle.length && ranges.length < max) {
      const at = hay.indexOf(needle, from);
      if (at === -1) break;
      const range = document.createRange();
      range.setStart(current, at);
      range.setEnd(current, at + needle.length);
      ranges.push(range);
      from = at + Math.max(1, needle.length);
    }
    current = walker.nextNode();
  }
  return ranges;
}

export function ThreadFind({
  query,
  caseSensitive,
  total,
  activeIndex,
  containerRef,
  onQueryChange,
  onToggleCase,
  onPrev,
  onNext,
  onClose,
}: ThreadFindProps) {
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    inputRef.current?.focus();
    inputRef.current?.select();
    return () => clearHighlights();
  }, []);

  useEffect(() => {
    const root = containerRef.current;
    if (!root || !query.trim() || !hasCssHighlights()) {
      clearHighlights();
      return;
    }
    const ranges = collectRanges(root, query, caseSensitive);
    const registry = (CSS as unknown as { highlights: Map<string, unknown> }).highlights;
    if (ranges.length === 0) {
      clearHighlights();
      return;
    }
    const clamped = ((activeIndex % ranges.length) + ranges.length) % ranges.length;
    const allHighlight = new Highlight(...ranges);
    const activeRange = ranges[clamped]!;
    const activeHighlight = new Highlight(activeRange);
    registry.set(HIGHLIGHT_ALL, allHighlight);
    registry.set(HIGHLIGHT_ACTIVE, activeHighlight);

    const parent = activeRange.startContainer.parentElement;
    if (parent) {
      parent.scrollIntoView({ block: "nearest", behavior: reducedMotion() ? "auto" : "smooth" });
    }
  }, [query, caseSensitive, activeIndex, total, containerRef]);

  return (
    <div className="thread-find" role="search" aria-label={t("find.label")}>
      <IconSearch className="thread-find-icon" />
      <input
        ref={inputRef}
        className="thread-find-input"
        value={query}
        placeholder={t("find.placeholder")}
        aria-label={t("find.placeholder")}
        onChange={(e) => onQueryChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            e.preventDefault();
            e.stopPropagation();
            onClose();
          } else if (e.key === "Enter") {
            e.preventDefault();
            if (e.shiftKey) onPrev();
            else onNext();
          }
        }}
      />
      {query.trim().length > 0 && (
        <span className="thread-find-count" aria-live="polite">
          {total > 0 ? `${activeIndex + 1} / ${total}` : t("find.none")}
        </span>
      )}
      <button
        type="button"
        className="thread-find-btn"
        data-on={caseSensitive || undefined}
        aria-pressed={caseSensitive}
        aria-label={t("find.matchCase")}
        title={t("find.matchCase")}
        onClick={onToggleCase}
      >
        Aa
      </button>
      <button
        type="button"
        className="thread-find-btn"
        disabled={total === 0}
        aria-label={t("find.prev")}
        title={t("find.prev")}
        onClick={onPrev}
      >
        <IconChevronUp />
      </button>
      <button
        type="button"
        className="thread-find-btn"
        disabled={total === 0}
        aria-label={t("find.next")}
        title={t("find.next")}
        onClick={onNext}
      >
        <IconChevronDown />
      </button>
      <button
        type="button"
        className="thread-find-btn"
        aria-label={t("find.close")}
        title={t("find.close")}
        onClick={onClose}
      >
        <IconClose />
      </button>
    </div>
  );
}
