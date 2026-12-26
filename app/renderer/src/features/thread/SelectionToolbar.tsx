// Floating mini-toolbar over selected text inside the conversation: lets the
// reader Quote, Explain, or Copy any passage straight into the composer.

import { useEffect, useRef, useState } from "react";
import { t } from "../../lib/i18n";
import { IconChat, IconCheck, IconCopy, IconSparkle } from "../../primitives/icons";
import { useApp } from "../../stores/app";

interface SelectionState {
  text: string;
  left: number;
  top: number;
}

function asQuote(text: string): string {
  return text
    .split(/\r?\n/)
    .map((line) => `> ${line}`)
    .join("\n");
}

export function SelectionToolbar({
  sessionId,
  threadRef,
  scrollRef,
}: {
  sessionId: string;
  threadRef: React.RefObject<HTMLDivElement | null>;
  scrollRef: React.RefObject<HTMLDivElement | null>;
}) {
  const [selection, setSelection] = useState<SelectionState | null>(null);
  const [copied, setCopied] = useState(false);
  const timerRef = useRef(0);
  const copyTimer = useRef(0);

  useEffect(() => () => {
    clearTimeout(timerRef.current);
    clearTimeout(copyTimer.current);
  }, []);

  useEffect(() => {
    const read = () => {
      const sel = window.getSelection();
      const thread = threadRef.current;
      const scroller = scrollRef.current;
      if (!sel || sel.isCollapsed || sel.rangeCount === 0 || !thread || !scroller) {
        setSelection(null);
        return;
      }
      const raw = sel.toString().trim();
      if (raw.length < 3) {
        setSelection(null);
        return;
      }
      const range = sel.getRangeAt(0);
      const anchor = range.commonAncestorContainer;
      const anchorEl = anchor.nodeType === Node.ELEMENT_NODE ? (anchor as Element) : anchor.parentElement;
      if (!anchorEl || !scroller.contains(anchorEl) || !anchorEl.closest(".turn")) {
        setSelection(null);
        return;
      }
      if (anchorEl.closest("input, textarea, button, .thread-find, .selection-bar")) {
        setSelection(null);
        return;
      }
      const rect = range.getBoundingClientRect();
      if (rect.width === 0 && rect.height === 0) {
        setSelection(null);
        return;
      }
      const bounds = thread.getBoundingClientRect();
      const rawLeft = rect.left - bounds.left + rect.width / 2;
      const clampedLeft = Math.max(110, Math.min(bounds.width - 110, rawLeft));
      const rawTop = rect.top - bounds.top - 42;
      const top = rawTop < 8 ? Math.min(bounds.height - 44, rect.bottom - bounds.top + 8) : rawTop;
      setSelection({ text: raw, left: clampedLeft, top });
    };

    const onSelectionChange = () => {
      clearTimeout(timerRef.current);
      timerRef.current = window.setTimeout(read, 60);
    };
    const onScroll = () => setSelection(null);
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") setSelection(null);
    };

    const scroller = scrollRef.current;
    document.addEventListener("selectionchange", onSelectionChange);
    scroller?.addEventListener("scroll", onScroll, { passive: true });
    document.addEventListener("keydown", onKeyDown);
    return () => {
      clearTimeout(timerRef.current);
      document.removeEventListener("selectionchange", onSelectionChange);
      scroller?.removeEventListener("scroll", onScroll);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [threadRef, scrollRef]);

  if (!selection) return null;

  const insert = (prefix = "") => {
    const snippet = `${prefix}${asQuote(selection.text)}\n\n`;
    useApp.getState().insertInComposer(snippet, { append: true, target: sessionId });
    window.getSelection()?.removeAllRanges();
    setSelection(null);
  };

  const copy = () => {
    void navigator.clipboard.writeText(selection.text).then(() => {
      setCopied(true);
      clearTimeout(copyTimer.current);
      copyTimer.current = window.setTimeout(() => {
        setCopied(false);
        setSelection(null);
      }, 650);
    });
  };

  return (
    <div
      className="selection-bar"
      role="toolbar"
      aria-label={t("sel.actions")}
      style={{ insetInlineStart: `${selection.left}px`, insetBlockStart: `${selection.top}px` }}
      onMouseDown={(e) => e.preventDefault()}
    >
      <button type="button" className="selection-btn" onClick={() => insert("")}>
        <IconChat />
        <span>{t("sel.quote")}</span>
      </button>
      <button type="button" className="selection-btn" onClick={() => insert(`${t("sel.explainPrompt")}\n`)}>
        <IconSparkle />
        <span>{t("sel.explain")}</span>
      </button>
      <button type="button" className="selection-btn" onClick={copy}>
        {copied ? <IconCheck /> : <IconCopy />}
        <span>{copied ? t("thread.copied") : t("thread.copy")}</span>
      </button>
    </div>
  );
}
