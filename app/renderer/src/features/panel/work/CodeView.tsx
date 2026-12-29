// The Files panel's viewer: a header with the path, copy and more controls,
// then the highlighted file with a line-number gutter and wrapped lines.

import { DropdownMenu } from "radix-ui";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { http } from "../../../api/http";
import type { FileContent } from "../../../api/types";
import { baseOf, dirOf, splitLines } from "../../../lib/changes";
import { languageOfFile, useTokens } from "../../../lib/highlight";
import { t } from "../../../lib/i18n";
import { useApp } from "../../../stores/app";
import { IconCheckSmall, IconCopyStroke, IconEllipsis, IconFolderOutline, IconOpenExternal } from "./icons";
import { ReviewMessage, WorkTip } from "./WorkParts";

const api = (suffix: string) => `/api/workspaces/${encodeURIComponent(useApp.getState().workspace?.id ?? "")}${suffix}`;

function lineSpans(tokens: { content: string; color?: string; fontStyle?: number }[] | undefined, text: string): ReactNode {
  if (!tokens || tokens.length === 0) return text || "\u200b";
  return tokens.map((token, i) => {
    const style: React.CSSProperties = {};
    if (token.color) style.color = token.color;
    const font = token.fontStyle ?? 0;
    if (font & 1) style.fontStyle = "italic";
    if (font & 2) style.fontWeight = 700;
    return (
      <span key={i} style={style}>
        {token.content}
      </span>
    );
  });
}

export function CodeView({ path }: { path: string }) {
  const [file, setFile] = useState<FileContent | null>(null);
  const [error, setError] = useState("");
  const [copied, setCopied] = useState(false);
  const [loading, setLoading] = useState(true);
  const [selQuote, setSelQuote] = useState<{ start: number; end: number; text: string; top: number; left: number } | null>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const workspace = useApp((s) => s.workspace);
  const toast = useApp((s) => s.toast);
  const insertInComposer = useApp((s) => s.insertInComposer);
  const language = useMemo(() => languageOfFile(path), [path]);

  useEffect(() => {
    const onSelectionChange = () => {
      const sel = window.getSelection();
      const box = scrollRef.current;
      if (!sel || sel.isCollapsed || !box) {
        setSelQuote(null);
        return;
      }
      const text = sel.toString().trim();
      if (!text || !box.contains(sel.anchorNode) || !box.contains(sel.focusNode)) {
        setSelQuote(null);
        return;
      }
      const range = sel.getRangeAt(0);
      const startEl = (range.startContainer.nodeType === 1 ? (range.startContainer as Element) : range.startContainer.parentElement)?.closest("[data-line]");
      const endEl = (range.endContainer.nodeType === 1 ? (range.endContainer as Element) : range.endContainer.parentElement)?.closest("[data-line]");
      const sLine = Number(startEl?.getAttribute("data-line") ?? 0);
      const eLine = Number(endEl?.getAttribute("data-line") ?? sLine);
      const lo = sLine && eLine ? Math.min(sLine, eLine) : 0;
      const hi = sLine && eLine ? Math.max(sLine, eLine) : 0;
      const rect = range.getBoundingClientRect();
      const boxRect = box.getBoundingClientRect();
      setSelQuote({
        start: lo,
        end: hi,
        text,
        top: Math.max(8, rect.top - boxRect.top + box.scrollTop - 36),
        left: Math.max(8, Math.min(boxRect.width - 140, rect.left - boxRect.left)),
      });
    };
    document.addEventListener("selectionchange", onSelectionChange);
    return () => document.removeEventListener("selectionchange", onSelectionChange);
  }, [path]);

  const askSelection = () => {
    if (!selQuote) return;
    const ref = selQuote.start > 0 ? `@${path}:L${selQuote.start}${selQuote.end > selQuote.start ? `-L${selQuote.end}` : ""}` : `@${path}`;
    const snippet = selQuote.text.length > 600 ? `${selQuote.text.slice(0, 600)}…` : selQuote.text;
    insertInComposer(`${ref}\n\`\`\`\n${snippet}\n\`\`\`\n`);
    window.getSelection()?.removeAllRanges();
    setSelQuote(null);
  };

  useEffect(() => {
    let live = true;
    setFile(null);
    setError("");
    setLoading(true);
    setCopied(false);
    http
      .get<FileContent>(api(`/files/content?path=${encodeURIComponent(path)}`))
      .then((next) => {
        if (live) setFile(next);
      })
      .catch((err: unknown) => {
        if (live) setError(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        if (live) setLoading(false);
      });
    return () => {
      live = false;
    };
  }, [path]);

  const content = file && !file.binary ? file.content : "";
  const tokens = useTokens(content, language, 140);
  const lines = useMemo(() => splitLines(content), [content]);

  useEffect(() => {
    if (!copied) return;
    const timer = window.setTimeout(() => setCopied(false), 1600);
    return () => window.clearTimeout(timer);
  }, [copied]);

  const copyContent = () => {
    if (!content) return;
    void navigator.clipboard?.writeText(content).then(() => {
      setCopied(true);
      toast(t("panel.copied"));
    });
  };
  const copyPath = () => {
    const root = (workspace?.path ?? "").replace(/[\\/]+$/, "");
    void navigator.clipboard?.writeText(root ? `${root}\\${path.replaceAll("/", "\\")}` : path).then(() => toast(t("panel.copied")));
  };
  const reveal = () => {
    if (workspace) void window.atlas?.reveal(`${workspace.path.replace(/[\\/]+$/, "")}/${path}`.replaceAll("/", "\\"));
  };

  const dir = dirOf(path);
  const name = baseOf(path);

  return (
    <div className="rw-codeview">
      <div className="rw-code-head">
        <WorkTip label={path}>
          <span className="rw-crumb" tabIndex={0}>
            {dir && <span className="rw-crumb-dir">{dir}</span>}
            <strong className="rw-crumb-name">{name}</strong>
          </span>
        </WorkTip>
        <span className="rw-code-actions">
          <WorkTip label={copied ? t("rv.copied") : t("rv.copyFile")}>
            <button type="button" className="rw-icon-btn" aria-label={t("rv.copyFile")} onClick={copyContent} disabled={!content}>
              {copied ? <IconCheckSmall /> : <IconCopyStroke />}
            </button>
          </WorkTip>
          <DropdownMenu.Root modal={false}>
            <DropdownMenu.Trigger asChild>
              <button type="button" className="rw-icon-btn" aria-label={t("rv.fileActions")}>
                <IconEllipsis />
              </button>
            </DropdownMenu.Trigger>
            <DropdownMenu.Portal>
              <DropdownMenu.Content className="rw-menu" side="bottom" align="end" sideOffset={4} collisionPadding={8}>
                <DropdownMenu.Item className="rw-menu-item" onSelect={copyPath}>
                  <IconCopyStroke />
                  <span>{t("rv.openIn.copyPath")}</span>
                </DropdownMenu.Item>
                <DropdownMenu.Item className="rw-menu-item" onSelect={reveal}>
                  <IconOpenExternal />
                  <span>{t("rv.openIn.explorer")}</span>
                </DropdownMenu.Item>
              </DropdownMenu.Content>
            </DropdownMenu.Portal>
          </DropdownMenu.Root>
        </span>
      </div>
      <div className="rw-code-scroll" ref={scrollRef}>
        {selQuote && (
          <button
            type="button"
            className="code-ask-pill"
            style={{ top: selQuote.top, left: selQuote.left }}
            onMouseDown={(e) => e.preventDefault()}
            onClick={askSelection}
          >
            {t("code.askSelection")}
            {selQuote.start > 0 ? ` · L${selQuote.start}${selQuote.end > selQuote.start ? `-${selQuote.end}` : ""}` : ""}
          </button>
        )}
        {loading ? (
          <div className="rw-empty rw-empty-soft" role="status">
            <span className="rw-empty-text">{t("rv.loadingFile")}</span>
          </div>
        ) : error ? (
          <ReviewMessage icon={<IconFolderOutline className="rw-empty-icon" />} title={t("rv.fileFailed")} description={error} wide />
        ) : file?.binary ? (
          <ReviewMessage icon={<IconFolderOutline className="rw-empty-icon" />} title={t("rail.binary")} />
        ) : (
          <>
            <div className="rw-code-body">
              {lines.map((line, i) => (
                <div className="rw-cl" key={i} data-line={i + 1}>
                  <span className="rw-cl-no">{i + 1}</span>
                  <span className="rw-cl-code">{lineSpans(tokens?.[i] ? tokens[i]!.map((tok) => ({ content: tok.content, color: tok.color, fontStyle: tok.fontStyle })) : undefined, line)}</span>
                </div>
              ))}
            </div>
            {file?.truncated && <div className="rw-code-note">{t("rail.truncated")}</div>}
          </>
        )}
      </div>
    </div>
  );
}
