// The Context tab: header + usage rail, compact Map, temporal strip and the
// granular ledger for the current chat's context window.

import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import type { ContextItem } from "../../lib/context";
import { contextExportJSON, deriveContext, fill, fmtTok, focusMatches, type ContextFocus } from "../../lib/context";
import { catStyle, resolveContextPalette } from "../../lib/context-palette";
import { lang, t } from "../../lib/i18n";
import { IconDownload } from "../../primitives/icons";
import { Tip } from "../../primitives/ui";
import { useApp } from "../../stores/app";
import { useContextView } from "../../stores/context";
import { ContextLedger } from "./ContextLedger";
import { ContextMap } from "./ContextMap";
import { ContextRawModal } from "./ContextRawModal";
import { ContextRing } from "./ContextRing";
import { ContextTemporal } from "./ContextTemporal";
import { useContextData } from "./useContextData";
import { useDelayedHover } from "./useDelayedHover";

const numberFormat = new Intl.NumberFormat(lang);
const fmtNum = (n: number) => numberFormat.format(Math.round(n || 0));

function buildCacheHelp(snapshot: { compacted: boolean; cacheStepCount: number; sessCacheRead: number; sessCacheIn: number; sessCacheWrite: number; cacheMissCount: number; cachePct: number }): string {
  const scope = t(snapshot.compacted ? "tab.cache.scope.compaction" : "tab.cache.scope.session");
  const requests = fill(t("tab.cache.request"), { count: snapshot.cacheStepCount });
  const header = fill(t("tab.cache.helpHeader"), { scope, requests });
  const breakdown = [
    fill(t("tab.cache.read"), { tokens: fmtNum(snapshot.sessCacheRead) }),
    fill(t("tab.cache.fresh"), { tokens: fmtNum(snapshot.sessCacheIn) }),
    snapshot.sessCacheWrite > 0 ? fill(t("tab.cache.write"), { tokens: fmtTok(snapshot.sessCacheWrite) }) : "",
  ]
    .filter(Boolean)
    .join(" · ");
  const lastLine = snapshot.cacheMissCount > 0 ? fill(t("tab.cache.lastRequestMiss"), { pct: snapshot.cachePct, misses: fill(t("tab.cache.miss"), { count: snapshot.cacheMissCount }) }) : fill(t("tab.cache.lastRequest"), { pct: snapshot.cachePct });
  return `${header}\n${breakdown}\n${lastLine}`;
}

export function ContextTab() {
  const { sessionId, session, messages, loaded, snapshot, limit } = useContextData();
  const dark = useApp((s) => s.scheme === "dark");
  const isBusy = useApp((s) => (sessionId ? !!s.busy[sessionId] : false));
  const isCompacting = useApp((s) => (sessionId ? !!s.compacting[sessionId] : false));
  const summarize = useApp((s) => s.summarize);
  const palette = useMemo(() => resolveContextPalette(dark), [dark]);
  const derived = useMemo(() => deriveContext(snapshot), [snapshot]);
  const selectedCat = useContextView((s) => s.selectedCat);
  const timeMode = useContextView((s) => s.timeMode);
  const setTimeMode = useContextView((s) => s.setTimeMode);
  const toggleSelected = useContextView((s) => s.toggleSelected);
  const hover = useDelayedHover(115, sessionId);
  const [width, setWidth] = useState(440);
  const [rawOpen, setRawOpen] = useState(false);
  const [rawTarget, setRawTarget] = useState<ContextItem | null>(null);
  const rootRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    useContextView.getState().resetForSession();
  }, [sessionId]);

  useEffect(() => {
    const el = rootRef.current;
    if (!el) return;
    const apply = () => {
      const next = Math.round(el.clientWidth);
      if (next > 0) setWidth((prev) => (prev === next ? prev : next));
    };
    apply();
    if (typeof ResizeObserver === "undefined") {
      window.addEventListener("resize", apply);
      return () => window.removeEventListener("resize", apply);
    }
    const observer = new ResizeObserver(apply);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  const openRaw = (item?: ContextItem) => {
    setRawTarget(item ?? null);
    setRawOpen(true);
  };

  const exportJSON = async () => {
    const state = useApp.getState();
    const title = session?.title ?? "";
    const model = messages.findLast((m) => m.role === "assistant" && m.model)?.model ?? "";
    const json = contextExportJSON(snapshot, { id: sessionId ?? "", title, model });
    const name = `context-${(sessionId ?? "chat").slice(0, 8)}.json`;
    try {
      if (window.atlas?.saveText) {
        const path = await window.atlas.saveText(name, json);
        if (path) state.toast(t("context.exported"));
        return;
      }
      const blob = new Blob([json], { type: "application/json" });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = name;
      a.click();
      URL.revokeObjectURL(url);
      state.toast(t("context.exported"));
    } catch (err) {
      state.toast(`${t("context.exportFailed")}: ${err instanceof Error ? err.message : String(err)}`, "danger");
    }
  };

  const padX = width < 380 ? 14 : 20;
  const innerW = Math.max(210, Math.floor(width - padX * 2));
  const focus: ContextFocus = (hover.id as ContextFocus) ?? selectedCat;
  const { smallSet, activeTok, isEst, suppressed, railSegs, railRemFree, hasNotch, notchRatio, showCache, cacheLow } = derived;
  const activePct = snapshot.usagePct ?? snapshot.estPct;
  const prefix = isEst ? "~" : "";
  const narrowTok = innerW < 270;
  const inlineCache = showCache && innerW >= 380;
  const stackCache = showCache && !inlineCache;
  const cacheActive = timeMode === "cache";
  const tokensLine = `${t("usage.tokens")}: ${limit ? `${fmtNum(activeTok)} / ${fmtNum(limit)}` : fmtNum(activeTok)}`;
  const heroHelp = activePct != null ? `${t("tab.contextUsed")}: ${prefix}${activePct}%\n${tokensLine}` : tokensLine;
  const tokLabel = limit ? (narrowTok ? `${prefix}${fmtTok(activeTok)}` : `${prefix}${fmtTok(activeTok)} / ${fmtTok(limit)}`) : "";
  const cacheLabel = fill(t("tab.cacheHit"), { pct: snapshot.sessCachePctText });
  const cacheHelp = buildCacheHelp(snapshot);
  const showContent = loaded && !!sessionId && !(snapshot.reconcile.kind === "no_request" && snapshot.baseEstTok <= 0 && snapshot.measured <= 0);
  const showMap = showContent && !suppressed && activeTok > 0;
  const showSteps = showContent && snapshot.steps.length > 0;

  const cacheButton = (compactRow: boolean) => (
    <button
      type="button"
      className="ctx-cache-btn"
      data-active={cacheActive || undefined}
      data-low={cacheLow || undefined}
      data-compact={compactRow || undefined}
      title={cacheHelp}
      onClick={() => setTimeMode(cacheActive ? "added" : "cache")}
    >
      {cacheLabel}
    </button>
  );

  const railNode =
    !suppressed && activeTok > 0 ? (
      <div className="ctx-rail" title={snapshot.compactionTrigger ? fill(t("tab.rail.compactionTrigger"), { tokens: fmtTok(snapshot.compactionTrigger) }) : undefined}>
        <span className="ctx-rail-track" style={{ backgroundColor: palette.layer2Rgb }} />
        <div className="ctx-rail-segs">
          {railSegs.map((seg) => {
            const hi = focusMatches(focus, seg.cat, smallSet);
            const dim = focus != null && !hi;
            const bg = seg.cat === "unattributed" ? palette.layer3Rgb : hi ? palette.textStrongRgb : catStyle(palette, seg.cat).dotHex;
            const opacity = dim ? (hover.id ? 0.36 : 0.28) : hi ? 1 : 0.92;
            return <span key={seg.cat} className="ctx-rail-seg" style={{ flexGrow: seg.value, backgroundColor: bg, opacity }} />;
          })}
          {railRemFree > 0 && <span style={{ flexGrow: railRemFree }} />}
        </div>
        {hasNotch && <span className="ctx-rail-notch" style={{ insetInlineStart: `${notchRatio * 100}%`, backgroundColor: palette.textFaintRgb }} />}
      </div>
    ) : (
      <div className="ctx-rail">
        <span className="ctx-rail-track" style={{ backgroundColor: palette.layer2Rgb }} />
      </div>
    );

  const statusCard = (children: ReactNode, key?: string) => (
    <div key={key} className="ctx-status-card">
      {children}
    </div>
  );

  let body: ReactNode = null;
  if (!sessionId) {
    body = statusCard(
      <>
        <span className="ctx-line ctx-line-medium">{t("context.noSessionTitle")}</span>
        <span className="ctx-sub ctx-muted">{t("context.noSessionBody")}</span>
      </>,
      "no-session",
    );
  } else if (!loaded) {
    body = statusCard(<span className="ctx-sub ctx-muted">{t("context.loading")}</span>, "loading");
  } else if (!showContent) {
    body = statusCard(
      <>
        <span className="ctx-line ctx-line-medium">{t("tab.empty.title")}</span>
        <span className="ctx-sub ctx-muted">{t("tab.empty.description")}</span>
      </>,
      "empty",
    );
  } else {
    const parts: ReactNode[] = [];
    if (snapshot.reconcile.kind === "drift") {
      parts.push(
        <span key="drift" className="ctx-micro ctx-faint ctx-wrap">
          {fill(t("warning.drift"), { pct: snapshot.reconcile.overPct })}
        </span>,
      );
    }
    if (showMap) {
      parts.push(
        <ContextMap
          key="map"
          snapshot={snapshot}
          derived={derived}
          palette={palette}
          innerW={innerW}
          selectedCat={selectedCat}
          hoverId={hover.id}
          onSelect={toggleSelected}
          onHoverEnter={hover.enter}
          onHoverLeave={hover.leave}
        />,
      );
    } else if (suppressed) {
      parts.push(
        <div key="mismatch" className="ctx-mismatch">
          <span className="ctx-micro ctx-warn ctx-wrap">{fill(t("warning.mismatch"), { pct: snapshot.reconcile.kind === "mismatch" ? snapshot.reconcile.overPct : 0 })}</span>
        </div>,
      );
    }
    if (showSteps && !suppressed) {
      parts.push(
        <ContextTemporal
          key="time"
          snapshot={snapshot}
          derived={derived}
          palette={palette}
          innerW={innerW}
          selectedCat={selectedCat}
          hoverId={hover.id}
          timeMode={timeMode}
          onModeChange={setTimeMode}
        />,
      );
    }
    if (!suppressed) {
      parts.push(
        <ContextLedger
          key="ledger"
          snapshot={snapshot}
          derived={derived}
          palette={palette}
          innerW={innerW}
          selectedCat={selectedCat}
          hoverId={hover.id}
          onSelect={toggleSelected}
          onHoverEnter={hover.enter}
          onHoverLeave={hover.leave}
          onOpenRaw={(item) => openRaw(item)}
        />,
      );
    }
    body = parts;
  }

  return (
    <div className="ctx-tab" ref={rootRef} style={{ ["--ctx-pad-x" as string]: `${padX}px` }}>
      <div className="ctx-scroll">
        <div className="ctx-content" style={{ paddingInline: padX, paddingBlockStart: 10, paddingBlockEnd: 18 }}>
          {sessionId && (
            <div className="ctx-head">
              <div className="ctx-head-top">
                <div className="ctx-head-main" title={heroHelp}>
                  <ContextRing percent={activePct} size={16} strokeWidth={2} className="ctx-head-ring" />
                  <span className="ctx-head-pct">{activePct != null ? `${prefix}${activePct}%` : `${prefix}${fmtTok(activeTok)}`}</span>
                  {tokLabel && (
                    <>
                      <span className="ctx-gap" />
                      <span className="ctx-inline-dot" />
                      <span className="ctx-gap" />
                      <span className="ctx-head-tok ctx-num">{tokLabel}</span>
                    </>
                  )}
                  {inlineCache && (
                    <>
                      <span className="ctx-gap" />
                      <span className="ctx-inline-dot" />
                      {cacheButton(false)}
                    </>
                  )}
                  {inlineCache && snapshot.overflow && <span className="ctx-warn-tag">{t("tab.overLimit")}</span>}
                </div>
                <div className="ctx-head-actions">
                  <button
                    type="button"
                    className="ctx-raw-toggle ctx-compact-btn"
                    disabled={!sessionId || isBusy || isCompacting}
                    onClick={() => {
                      if (sessionId) void summarize();
                    }}
                  >
                    {isCompacting ? t("context.compacting") : t("context.compact")}
                  </button>
                  <Tip label={t("tab.raw")}>
                    <button type="button" className="ctx-raw-toggle" data-open={rawOpen || undefined} disabled={!sessionId} onClick={() => openRaw()}>
                      {t("tab.raw")}
                    </button>
                  </Tip>
                  <Tip label={t("tab.exportJson")}>
                    <button type="button" className="ctx-export-btn" aria-label={t("tab.exportJson")} disabled={!sessionId} onClick={() => void exportJSON()}>
                      <IconDownload />
                    </button>
                  </Tip>
                </div>
              </div>
              {railNode}
              {stackCache && (
                <div className="ctx-head-cache">
                  {cacheButton(true)}
                  {snapshot.overflow && <span className="ctx-warn-tag">{t("tab.overLimit")}</span>}
                </div>
              )}
            </div>
          )}
          {body}
        </div>
      </div>
      <ContextRawModal open={rawOpen} onClose={() => setRawOpen(false)} snapshot={snapshot} messages={messages} targetItem={rawTarget} palette={palette} />
    </div>
  );
}
