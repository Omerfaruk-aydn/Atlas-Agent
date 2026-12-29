// Streaming markdown. The text is cut into top-level blocks and each block is
// memoized, so a token only re-renders the block it landed in. While a message
// streams, words are wrapped in spans whose CSS animation runs once, on mount:
// new words fade in and old ones stay still, with no bookkeeping.

import { marked } from "marked";
import { memo, useEffect, useMemo, useRef, useState, type ComponentProps, type MouseEvent, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import ReactMarkdown, { type Components } from "react-markdown";
import remarkGfm from "remark-gfm";
import remend from "remend";
import { t } from "../../lib/i18n";
import { useSmoothedText } from "../../lib/stream-pace";
import { IconCheck, IconCopy, IconDownload, IconExpand, IconExternal, IconList, IconMinus, IconPlus, IconReset, IconWrap } from "../../primitives/icons";
import { Modal } from "../../primitives/ui";
import { useApp } from "../../stores/app";
import { usePanel } from "../../stores/panel";
import { Code } from "./CodeView";
import { SiteIcon } from "./SiteIcon";

interface HastNode {
  type: string;
  value?: string;
  tagName?: string;
  properties?: Record<string, unknown>;
  children?: HastNode[];
}

const LIVE_WORDS = 40;

function countWords(node: HastNode): number {
  if (!node.children || node.tagName === "code" || node.tagName === "pre") return 0;
  let total = 0;
  for (const child of node.children) {
    total += child.type === "text" ? (child.value ?? "").split(/\s+/).filter(Boolean).length : countWords(child);
  }
  return total;
}

/** Wrap only the last LIVE_WORDS words in animated spans; older words stay
 *  plain text, so a long streaming block carries at most a screenful of
 *  animating nodes instead of one span per word in the whole answer. */
function wrapWords(node: HastNode, state?: { seen: number; from: number }) {
  if (!node.children || node.tagName === "code" || node.tagName === "pre") return;
  const walk = state ?? { seen: 0, from: Math.max(0, countWords(node) - LIVE_WORDS) };
  node.children = node.children.flatMap((child) => {
    if (child.type !== "text") {
      wrapWords(child, walk);
      return [child];
    }
    return (child.value ?? "")
      .split(/(\s+)/)
      .filter(Boolean)
      .map((word) => {
        if (/^\s+$/.test(word)) return { type: "text", value: word };
        const live = walk.seen++ >= walk.from;
        return live
          ? { type: "element", tagName: "span", properties: { className: ["w"] }, children: [{ type: "text", value: word }] }
          : { type: "text", value: word };
      });
  });
}

const rehypeWords = () => (tree: HastNode) => wrapWords(tree);

const remarkPlugins = [remarkGfm];
const liveRehype = [rehypeWords];
const noRehype: [] = [];

function textOf(node: ReactNode): string {
  if (typeof node === "string" || typeof node === "number") return String(node);
  if (Array.isArray(node)) return node.map(textOf).join("");
  if (node && typeof node === "object" && "props" in node) return textOf((node.props as { children?: ReactNode }).children);
  return "";
}

export function CopyButton({ text, announce }: { text: string; announce?: string }) {
  const [done, setDone] = useState(false);
  const timer = useRef(0);
  useEffect(() => () => clearTimeout(timer.current), []);
  return (
    <>
      <button
        type="button"
        className="icon-button"
        data-size="sm"
        data-done={done || undefined}
        aria-label={t("thread.copy")}
        title={done ? t("thread.copied") : t("thread.copy")}
        onClick={() => {
          void navigator.clipboard.writeText(text).then(() => {
            setDone(true);
            clearTimeout(timer.current);
            timer.current = window.setTimeout(() => setDone(false), 1600);
          });
        }}
      >
        {done ? <IconCheck key="check" className="icon-in" /> : <IconCopy key="copy" className="icon-in" />}
      </button>
      <span className="sr-only" role="status" aria-live="polite">
        {done ? (announce ?? t("thread.copied")) : ""}
      </span>
    </>
  );
}

const EXTENSIONS: Record<string, string> = {
  javascript: "js", js: "js", typescript: "ts", ts: "ts", tsx: "tsx", jsx: "jsx", python: "py", py: "py", go: "go", rust: "rs", rs: "rs", java: "java", kotlin: "kt",
  c: "c", cpp: "cpp", "c++": "cpp", csharp: "cs", cs: "cs", ruby: "rb", php: "php", swift: "swift", bash: "sh", sh: "sh", shell: "sh", zsh: "sh", powershell: "ps1", ps1: "ps1",
  json: "json", yaml: "yml", yml: "yml", toml: "toml", html: "html", css: "css", scss: "scss", sql: "sql", markdown: "md", md: "md", xml: "xml", diff: "diff", mermaid: "mmd", dockerfile: "Dockerfile",
};

/** Asks where to keep a block of code; the main process shows the save dialog. */
function saveCode(code: string, language: string) {
  const ext = EXTENSIONS[language.toLowerCase()] ?? "txt";
  const name = ext === "Dockerfile" ? "Dockerfile" : `snippet.${ext}`;
  const text = code.endsWith("\n") ? code : code + "\n";
  void window.atlas?.saveText(name, text).then((saved) => {
    if (saved) useApp.getState().toast(`${t("code.saved")} ${saved}`);
  });
}

let diagramSeq = 0;

/**
 * A mermaid source drawn as a picture. Mermaid loads on first use, in its own
 * chunk. Text that does not parse yet (a half-streamed diagram) leaves the
 * source showing and tries again when it changes.
 */
function useDiagram(code: string, enabled: boolean): string | null {
  const scheme = useApp((s) => s.scheme);
  const [svg, setSvg] = useState<string | null>(null);
  useEffect(() => {
    if (!enabled) return;
    let cancelled = false;
    const timer = setTimeout(() => {
      void (async () => {
        try {
          const { default: mermaid } = await import("mermaid");
          mermaid.initialize({ startOnLoad: false, securityLevel: "strict", suppressErrorRendering: true, theme: scheme === "dark" ? "dark" : "neutral", fontFamily: "inherit" });
          const out = await mermaid.render(`atlas-diagram-${++diagramSeq}`, code);
          if (!cancelled) setSvg(out.svg);
        } catch {
          if (!cancelled) setSvg(null);
        }
      })();
    }, 350);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [code, enabled, scheme]);
  return svg;
}

function DownloadButton({ code, language }: { code: string; language: string }) {
  if (!window.atlas?.saveText) return null;
  return (
    <button type="button" className="icon-button" data-size="sm" aria-label={t("code.download")} title={t("code.download")} onClick={() => saveCode(code, language)}>
      <IconDownload />
    </button>
  );
}

function DiagramLightbox({ svg, onClose }: { svg: string; onClose(): void }) {
  const [zoom, setZoom] = useState(1);
  const [pan, setPan] = useState({ x: 0, y: 0 });
  const dragRef = useRef<{ x: number; y: number; px: number; py: number } | null>(null);

  const downloadSvg = () => {
    if (window.atlas?.saveText) {
      void window.atlas.saveText("diagram.svg", svg).then((saved) => {
        if (saved) useApp.getState().toast(`${t("code.saved")} ${saved}`);
      });
      return;
    }
    const blob = new Blob([svg], { type: "image/svg+xml;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = "diagram.svg";
    a.click();
    URL.revokeObjectURL(url);
  };

  const clampZoom = (v: number) => Math.max(0.5, Math.min(3, Math.round(v * 100) / 100));

  const onPointerDown = (e: ReactPointerEvent<HTMLDivElement>) => {
    dragRef.current = { x: e.clientX, y: e.clientY, px: pan.x, py: pan.y };
    e.currentTarget.setPointerCapture(e.pointerId);
  };
  const onPointerMove = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (!dragRef.current) return;
    setPan({ x: dragRef.current.px + (e.clientX - dragRef.current.x), y: dragRef.current.py + (e.clientY - dragRef.current.y) });
  };
  const onPointerUp = (e: ReactPointerEvent<HTMLDivElement>) => {
    dragRef.current = null;
    if (e.currentTarget.hasPointerCapture(e.pointerId)) e.currentTarget.releasePointerCapture(e.pointerId);
  };

  return (
    <Modal open onClose={onClose} title={t("code.diagram")} className="diagram-modal">
      <div className="diagram-modal-bar">
        <button type="button" className="icon-button" data-size="sm" aria-label={t("diagram.zoomOut")} title={t("diagram.zoomOut")} onClick={() => setZoom((z) => clampZoom(z - 0.25))}>
          <IconMinus />
        </button>
        <span className="diagram-zoom-label">{Math.round(zoom * 100)}%</span>
        <button type="button" className="icon-button" data-size="sm" aria-label={t("diagram.zoomIn")} title={t("diagram.zoomIn")} onClick={() => setZoom((z) => clampZoom(z + 0.25))}>
          <IconPlus />
        </button>
        <button
          type="button"
          className="icon-button"
          data-size="sm"
          aria-label={t("diagram.reset")}
          title={t("diagram.reset")}
          onClick={() => {
            setZoom(1);
            setPan({ x: 0, y: 0 });
          }}
        >
          <IconReset />
        </button>
        <span className="diagram-modal-gap" />
        <button type="button" className="button" onClick={downloadSvg}>
          <IconDownload />
          {t("diagram.downloadSvg")}
        </button>
      </div>
      <div
        className="diagram-modal-stage"
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={onPointerUp}
      >
        <div
          className="diagram-modal-canvas"
          style={{ transform: `translate(${pan.x}px, ${pan.y}px) scale(${zoom})` }}
          dangerouslySetInnerHTML={{ __html: svg }}
        />
      </div>
    </Modal>
  );
}

function CodeBlock({ children }: ComponentProps<"pre">) {
  const code = textOf(children).replace(/\n$/, "");
  const child = Array.isArray(children) ? children[0] : children;
  const className = child && typeof child === "object" && "props" in child ? (child.props as { className?: string }).className : "";
  const language = /language-([\w+-]+)/.exec(className ?? "")?.[1] ?? "";
  const [wrap, setWrap] = useState(false);
  const [source, setSource] = useState(false);
  const [zoomed, setZoomed] = useState(false);
  const diagram = useDiagram(code, language === "mermaid");
  const lowerLang = language.toLowerCase();
  const canOpenPreview = lowerLang === "html" || lowerLang === "htm" || lowerLang === "svg" || lowerLang === "mermaid" || code.split("\n").length >= 15;
  const openInPanel = () => {
    usePanel.getState().openPreview({
      title: lowerLang === "mermaid" ? t("code.diagram") : language || t("preview.title"),
      language,
      code,
    });
  };
  if (diagram && !source) {
    return (
      <div className="code-block">
        <div className="code-head">
          <span>{language}</span>
          <span className="code-tools">
            <button type="button" className="icon-button" data-size="sm" aria-label={t("preview.openInPanel")} title={t("preview.openInPanel")} onClick={openInPanel}>
              <IconExternal />
            </button>
            <button type="button" className="icon-button" data-size="sm" aria-label={t("diagram.zoom")} title={t("diagram.zoom")} onClick={() => setZoomed(true)}>
              <IconExpand />
            </button>
            <button type="button" className="icon-button" data-size="sm" aria-label={t("code.showSource")} title={t("code.showSource")} onClick={() => setSource(true)}>
              <IconList />
            </button>
            <DownloadButton code={code} language={language} />
            <CopyButton text={code} announce={t("code.copied")} />
          </span>
        </div>
        <div className="diagram" data-zoomable="" role="button" tabIndex={0} aria-label={t("diagram.zoom")} onClick={() => setZoomed(true)} onKeyDown={(e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); setZoomed(true); } }} dangerouslySetInnerHTML={{ __html: diagram }} />
        {zoomed && <DiagramLightbox svg={diagram} onClose={() => setZoomed(false)} />}
      </div>
    );
  }
  return (
    <div className="code-block" data-wrap={wrap || undefined}>
      <div className="code-head">
        <span>{language}</span>
        <span className="code-tools">
          {diagram && (
            <button type="button" className="icon-button" data-size="sm" data-on aria-label={t("code.showDiagram")} title={t("code.showDiagram")} onClick={() => setSource(false)}>
              <IconList />
            </button>
          )}
          {canOpenPreview && (
            <button type="button" className="icon-button" data-size="sm" aria-label={t("preview.openInPanel")} title={t("preview.openInPanel")} onClick={openInPanel}>
              <IconExternal />
            </button>
          )}
          <button type="button" className="icon-button" data-size="sm" data-on={wrap || undefined} aria-pressed={wrap} aria-label={t(wrap ? "code.unwrap" : "code.wrap")} title={t(wrap ? "code.unwrap" : "code.wrap")} onClick={() => setWrap(!wrap)}>
            <IconWrap />
          </button>
          <DownloadButton code={code} language={language} />
          <CopyButton text={code} announce={t("code.copied")} />
        </span>
      </div>
      <pre>
        <Code code={code} language={language} />
      </pre>
    </div>
  );
}

function hostOf(href: string | undefined): string {
  if (!href || !/^https?:/.test(href)) return "";
  try {
    return new URL(href).hostname.replace(/^www\./, "");
  } catch {
    return "";
  }
}

/** Links leave through the main process, which opens the system browser. */
function openLink(e: MouseEvent<HTMLAnchorElement>, href: string | undefined) {
  e.preventDefault();
  if (href) void window.atlas?.openExternal(href);
}

const components: Components = {
  pre: CodeBlock,
  a: ({ href, children }) => {
    const host = hostOf(href);
    return (
      <a href={href} title={href} onClick={(e) => openLink(e, href)}>
        {host && <SiteIcon host={host} />}
        {children}
      </a>
    );
  },
  // Remote images are blocked by the CSP; a link is what can honestly be shown.
  img: ({ src, alt }) => (
    <a href={typeof src === "string" ? src : undefined} onClick={(e) => openLink(e, typeof src === "string" ? src : undefined)}>
      {alt || String(src)}
    </a>
  ),
};

const Block = memo(function Block({ raw, live }: { raw: string; live: boolean }) {
  return (
    <ReactMarkdown remarkPlugins={remarkPlugins} rehypePlugins={live ? liveRehype : noRehype} components={components}>
      {raw}
    </ReactMarkdown>
  );
});

function splitBlocks(text: string): string[] {
  return marked
    .lexer(text)
    .filter((token) => token.type !== "space")
    .map((token) => token.raw);
}

export function Markdown({ text, streaming }: { text: string; streaming: boolean }) {
  const shown = useSmoothedText(text, streaming);
  const blocks = useMemo(() => splitBlocks(shown), [shown]);
  // Keep word-in spans alive briefly after streaming finishes so the final
  // words complete their opacity fade instead of snapping.
  const [settling, setSettling] = useState(false);
  const wasStreaming = useRef(streaming);
  useEffect(() => {
    if (wasStreaming.current && !streaming) {
      setSettling(true);
      const timer = window.setTimeout(() => setSettling(false), 210);
      wasStreaming.current = false;
      return () => window.clearTimeout(timer);
    }
    wasStreaming.current = streaming;
    if (streaming) setSettling(false);
    return undefined;
  }, [streaming]);
  const live = streaming || settling;
  // While tokens flow the text itself is motion enough; only when the
  // stream stalls for a beat does a quiet caret mark "still writing".
  const [paused, setPaused] = useState(false);
  useEffect(() => {
    if (!streaming) {
      setPaused(false);
      return;
    }
    setPaused(false);
    const timer = window.setTimeout(() => setPaused(true), 400);
    return () => window.clearTimeout(timer);
  }, [shown, streaming]);
  return (
    <div className="markdown" data-streaming={streaming || undefined} data-paused={streaming && paused || undefined}>
      {blocks.map((raw, i) => (
        <Block key={i} raw={streaming && i === blocks.length - 1 ? remend(raw) : raw} live={live} />
      ))}
    </div>
  );
}
