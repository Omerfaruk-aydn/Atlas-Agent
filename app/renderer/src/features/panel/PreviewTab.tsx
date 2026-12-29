// Live Artifact Preview tab for the right side panel: renders HTML/SVG in a
// strictly sandboxed iframe, Mermaid diagrams as inline SVG, and any other code
// snippet with syntax highlighting, plus instant Preview / Code toggle.

import { useEffect, useState } from "react";
import { t } from "../../lib/i18n";
import type { PanelTab } from "../../lib/panel";
import { IconCheck, IconCopy, IconDownload } from "../../primitives/icons";
import { useApp } from "../../stores/app";
import { Code } from "../thread/CodeView";

const EXTENSIONS: Record<string, string> = {
  html: "html",
  htm: "html",
  svg: "svg",
  mermaid: "mmd",
  javascript: "js",
  js: "js",
  typescript: "ts",
  ts: "ts",
  tsx: "tsx",
  jsx: "jsx",
  css: "css",
  json: "json",
  python: "py",
  go: "go",
  rust: "rs",
  markdown: "md",
  md: "md",
};

function canRenderLive(language: string): boolean {
  const lang = language.toLowerCase();
  return lang === "html" || lang === "htm" || lang === "svg" || lang === "mermaid";
}

function buildHtmlSrcDoc(code: string, language: string, dark: boolean): string {
  const lang = language.toLowerCase();
  if (lang === "svg") {
    const bg = dark ? "#141415" : "#ffffff";
    return `<!doctype html><html><head><meta charset="utf-8"><style>html,body{margin:0;height:100%;display:grid;place-items:center;background:${bg};overflow:auto;padding:16px;box-sizing:border-box;}svg{max-width:100%;height:auto;}</style></head><body>${code}</body></html>`;
  }
  if (/<!doctype|<html[\s>]/i.test(code)) return code;
  const fg = dark ? "#ececed" : "#1a1917";
  const bg = dark ? "#141415" : "#ffffff";
  return `<!doctype html><html><head><meta charset="utf-8"><style>html,body{margin:0;padding:16px;font-family:system-ui,sans-serif;color:${fg};background:${bg};box-sizing:border-box;}</style></head><body>${code}</body></html>`;
}

let previewMermaidSeq = 0;

function MermaidStage({ code }: { code: string }) {
  const scheme = useApp((s) => s.scheme);
  const [svg, setSvg] = useState<string | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    let cancelled = false;
    setError("");
    void (async () => {
      try {
        const { default: mermaid } = await import("mermaid");
        mermaid.initialize({
          startOnLoad: false,
          securityLevel: "strict",
          suppressErrorRendering: true,
          theme: scheme === "dark" ? "dark" : "neutral",
          fontFamily: "inherit",
        });
        const out = await mermaid.render(`atlas-preview-diagram-${++previewMermaidSeq}`, code);
        if (!cancelled) setSvg(out.svg);
      } catch (err) {
        if (!cancelled) {
          setSvg(null);
          setError(err instanceof Error ? err.message : String(err));
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [code, scheme]);

  if (error) return <pre className="preview-code">{code}</pre>;
  if (!svg) return <div className="preview-empty">{t("app.loading")}</div>;
  return <div className="preview-diagram" dangerouslySetInnerHTML={{ __html: svg }} />;
}

export function PreviewTab({ tab }: { tab: PanelTab }) {
  const preview = tab.preview;
  const scheme = useApp((s) => s.scheme);
  const language = preview?.language ?? "";
  const code = preview?.code ?? "";
  const liveCapable = canRenderLive(language);
  const [mode, setMode] = useState<"preview" | "code">(liveCapable ? "preview" : "code");
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    setMode(canRenderLive(language) ? "preview" : "code");
  }, [tab.id, language]);

  if (!preview) {
    return <div className="preview-empty">{t("preview.empty")}</div>;
  }

  const copy = () => {
    void navigator.clipboard.writeText(code).then(() => {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1400);
    });
  };

  const download = () => {
    const ext = EXTENSIONS[language.toLowerCase()] ?? "txt";
    const name = `artifact.${ext}`;
    if (window.atlas?.saveText) {
      void window.atlas.saveText(name, code).then((saved) => {
        if (saved) useApp.getState().toast(`${t("code.saved")} ${saved}`);
      });
      return;
    }
    const blob = new Blob([code], { type: "text/plain;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = name;
    a.click();
    URL.revokeObjectURL(url);
  };

  return (
    <div className="preview-tab">
      <div className="preview-head">
        <span className="preview-title">{preview.title || language || t("preview.title")}</span>
        {language && <span className="preview-lang">{language}</span>}
        <span className="preview-gap" />
        {liveCapable && (
          <div className="preview-seg" role="tablist" aria-label={t("preview.mode")}>
            <button
              type="button"
              role="tab"
              aria-selected={mode === "preview"}
              data-active={mode === "preview" || undefined}
              onClick={() => setMode("preview")}
            >
              {t("preview.live")}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={mode === "code"}
              data-active={mode === "code" || undefined}
              onClick={() => setMode("code")}
            >
              {t("preview.code")}
            </button>
          </div>
        )}
        <button type="button" className="icon-button" data-size="sm" aria-label={t("thread.copy")} title={t("thread.copy")} onClick={copy}>
          {copied ? <IconCheck /> : <IconCopy />}
        </button>
        <button type="button" className="icon-button" data-size="sm" aria-label={t("code.download")} title={t("code.download")} onClick={download}>
          <IconDownload />
        </button>
      </div>
      <div className="preview-stage">
        {mode === "preview" && liveCapable ? (
          language.toLowerCase() === "mermaid" ? (
            <MermaidStage code={code} />
          ) : (
            <iframe
              className="preview-frame"
              sandbox="allow-scripts"
              title={preview.title || t("preview.title")}
              srcDoc={buildHtmlSrcDoc(code, language, scheme === "dark")}
            />
          )
        ) : (
          <pre className="preview-code">
            <Code code={code} language={language} delay={0} />
          </pre>
        )}
      </div>
    </div>
  );
}
