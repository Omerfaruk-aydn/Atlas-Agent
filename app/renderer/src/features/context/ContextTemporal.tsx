// The compact temporal strip: Added (context growth per model step), Total
// (cumulative context against the compaction threshold) and Cache (hit rate).

import { useMemo, type CSSProperties, type ReactNode } from "react";
import { fmtTok, SMALL_KEY, type ContextCategory, type ContextDerived, type ContextFocus, type ContextSnapshot } from "../../lib/context";
import { catStyle, type ContextPalette } from "../../lib/context-palette";
import { t } from "../../lib/i18n";
import type { ContextTimeMode } from "../../stores/context";

const CHART_H = 44;
const PAD_T = 3;
const PAD_B = 1;
const INNER_H = CHART_H - PAD_T - PAD_B;

function forEachBin(cols: number, n: number, fn: (b: number, s0: number, s1: number) => void) {
  for (let b = 0; b < cols; b++) {
    const s0 = Math.floor((b / cols) * n);
    const s1 = Math.min(n, Math.max(s0 + 1, Math.floor(((b + 1) / cols) * n)));
    fn(b, s0, s1);
  }
}

interface AddedBin {
  tot: number;
  bh: number;
  catId: ContextCategory;
  catSet: Set<ContextCategory>;
  hasSmall: boolean;
}

function buildAddedBins(snapshot: ContextSnapshot, derived: ContextDerived, cols: number) {
  const steps = snapshot.steps;
  const n = steps.length;
  const bins: AddedBin[] = [];
  let peak = 1;
  let peakIdx = 0;
  if (n > 0) {
    forEachBin(cols, n, (b, s0, s1) => {
      const catSum = new Map<ContextCategory, number>();
      const catSet = new Set<ContextCategory>();
      let hasSmall = false;
      let sumPos = 0;
      for (let i = s0; i < s1; i++) {
        const st = steps[i]!;
        const isTrueStart = i === 0 && (st.index === 1 || st.index === undefined);
        const add = Math.max(0, (isTrueStart ? st.prompt : st.delta) || 0);
        sumPos += add;
        const cat: ContextCategory = isTrueStart ? "baseline" : st.primaryCat || "codemode";
        catSum.set(cat, (catSum.get(cat) ?? 0) + (add || 1));
        catSet.add(cat);
        if (derived.smallSet.has(cat)) hasSmall = true;
        if (Array.isArray(st.items)) {
          for (const it of st.items) {
            if (it && it.cat) {
              catSet.add(it.cat);
              if (derived.smallSet.has(it.cat)) hasSmall = true;
            }
          }
        }
      }
      let bestC: ContextCategory = "codemode";
      let bestV = -1;
      for (const [cat, value] of catSum) {
        if (value > bestV) {
          bestV = value;
          bestC = cat;
        }
      }
      bins[b] = { tot: sumPos, bh: 0, catId: bestC, catSet, hasSmall };
    });
    let restPeak = 0;
    let restIdx = 0;
    for (let b = cols >= 4 ? 1 : 0; b < cols; b++) {
      const bin = bins[b]!;
      if (bin.tot > restPeak) {
        restPeak = bin.tot;
        restIdx = b;
      }
    }
    if (restPeak > 0) {
      peak = restPeak;
      peakIdx = restIdx;
    } else {
      peak = Math.max(1, bins[0]?.tot ?? 0);
      peakIdx = 0;
    }
    for (const bin of bins) {
      if (bin.tot > 0) bin.bh = Math.max(3, Math.min(INNER_H, Math.round((bin.tot / peak) * INNER_H)));
    }
  } else {
    for (let b = 0; b < cols; b++) bins[b] = { tot: 0, bh: 0, catId: "codemode", catSet: new Set(), hasSmall: false };
  }
  const first = steps[0];
  const last = steps[n - 1];
  return {
    bins,
    peak,
    peakIdx,
    count: n,
    leftText: first ? `#${first.index || 1} · ${fmtTok(first.prompt)}` : "",
    rightText: last ? `#${last.index || n} · ${fmtTok(last.prompt)}` : "",
  };
}

function barStyle(height: number): CSSProperties {
  return { flex: "1 1 0", minWidth: 1, maxWidth: 28, height };
}

function PlotDots({ palette, opacity = 1 }: { palette: ContextPalette; opacity?: number }) {
  return <span className="ctx-plot-dots" aria-hidden="true" style={{ backgroundImage: palette.dotMatrixBg, opacity }} />;
}

function TotalCurve({ snapshot, palette }: { snapshot: ContextSnapshot; palette: ContextPalette }) {
  const steps = snapshot.steps;
  const w = 480;
  const h = CHART_H;
  const padL = 2;
  const padR = 5;
  const padT = 6;
  const padB = 3;
  const pw = w - padL - padR;
  const ph = h - padT - padB;
  let peak = 1;
  for (const st of steps) if (st.prompt > peak) peak = st.prompt;
  let yMax = peak * 1.16;
  if (snapshot.limit && snapshot.limit > 0 && peak >= snapshot.limit * 0.35) yMax = Math.max(snapshot.limit, peak * 1.04);
  const yNum = (tok: number) => padT + ph - (Math.max(0, Math.min(yMax, tok)) / yMax) * ph;
  const n = steps.length;
  const xNum = (i: number) => (n <= 1 ? padL + pw * 0.5 : padL + (i / (n - 1)) * pw);
  const baseY = (padT + ph).toFixed(1);
  const trigger = snapshot.compactionTrigger;
  const nodes: ReactNode[] = [];
  nodes.push(
    <defs key="defs">
      <linearGradient id="ctx-total-grad" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stopColor={palette.textStrongRgb} stopOpacity="0.16" />
        <stop offset="100%" stopColor={palette.textStrongRgb} stopOpacity="0" />
      </linearGradient>
    </defs>,
  );
  if (trigger && trigger > 0 && trigger <= yMax) {
    const ty = yNum(trigger).toFixed(1);
    nodes.push(<line key="trigger" x1={padL} y1={ty} x2={w - padR} y2={ty} stroke={palette.textFaintRgb} strokeWidth="0.75" strokeDasharray="3,4" opacity="0.65" />);
  }
  if (n === 1) {
    const st = steps[0]!;
    nodes.push(<circle key="point" cx={xNum(0).toFixed(1)} cy={yNum(st.prompt).toFixed(1)} r="2.8" fill={palette.textStrongRgb} />);
  } else if (n > 1) {
    let segStart = 0;
    const flushSeg = (a: number, b: number, key: string) => {
      if (b < a) return;
      const pts: string[] = [];
      for (let i = a; i <= b; i++) pts.push(`${xNum(i).toFixed(1)},${yNum(steps[i]!.prompt).toFixed(1)}`);
      const poly = `${xNum(a).toFixed(1)},${baseY} ${pts.join(" ")} ${xNum(b).toFixed(1)},${baseY}`;
      nodes.push(<polygon key={`${key}-base`} points={poly} fill={palette.layer1Rgb} opacity="0.88" />);
      nodes.push(<polygon key={`${key}-fill`} points={poly} fill="url(#ctx-total-grad)" />);
      nodes.push(<polyline key={`${key}-line`} points={pts.join(" ")} fill="none" stroke={palette.textStrongRgb} strokeWidth="1.5" strokeLinejoin="round" strokeLinecap="round" />);
    };
    for (let i = 1; i < n; i++) {
      const st = steps[i]!;
      if (st.modelSwitched || st.afterCompaction) {
        flushSeg(segStart, i - 1, `s${segStart}`);
        const bx = ((xNum(i - 1) + xNum(i)) * 0.5).toFixed(1);
        nodes.push(<line key={`sep-${i}`} x1={bx} y1={padT} x2={bx} y2={baseY} stroke={palette.textFaintRgb} strokeWidth="0.75" strokeDasharray="2,2" opacity="0.65" />);
        segStart = i;
      }
    }
    flushSeg(segStart, n - 1, `s${segStart}`);
    const last = steps[n - 1]!;
    nodes.push(<circle key="end" cx={xNum(n - 1).toFixed(1)} cy={yNum(last.prompt).toFixed(1)} r="2.8" fill={palette.textStrongRgb} />);
  }
  return (
    <svg className="ctx-total-svg" viewBox={`0 0 ${w} ${h}`} preserveAspectRatio="none" aria-hidden="true">
      {nodes}
    </svg>
  );
}

export function ContextTemporal({
  snapshot,
  derived,
  palette,
  innerW,
  selectedCat,
  hoverId,
  timeMode,
  onModeChange,
}: {
  snapshot: ContextSnapshot;
  derived: ContextDerived;
  palette: ContextPalette;
  innerW: number;
  selectedCat: ContextFocus;
  hoverId: string | null;
  timeMode: ContextTimeMode;
  onModeChange(mode: ContextTimeMode): void;
}) {
  const steps = snapshot.steps;
  const n = steps.length;
  const maxCols = innerW >= 520 ? 48 : innerW >= 380 ? 36 : 26;
  const cols = Math.max(1, Math.min(maxCols, n));
  const focus: ContextFocus = (hoverId as ContextFocus) ?? selectedCat;

  const added = useMemo(() => buildAddedBins(snapshot, derived, cols), [snapshot, derived, cols]);
  const titleKey = timeMode === "added" ? "chart.mode.addedTitle" : timeMode === "total" ? "chart.mode.totalTitle" : "chart.mode.cacheTitle";

  const modeButton = (mode: ContextTimeMode, labelKey: Parameters<typeof t>[0]) => {
    const active = timeMode === mode;
    return (
      <button key={mode} type="button" className="ctx-mode-btn" data-active={active || undefined} aria-pressed={active} onClick={() => onModeChange(mode)}>
        {t(labelKey)}
      </button>
    );
  };

  let card: ReactNode;
  if (timeMode === "cache") {
    if (!snapshot.hasCache) {
      card = (
        <div className="ctx-time-card ctx-time-card-empty">
          <span className="ctx-micro ctx-faint">{t("context.cacheUnavailable")}</span>
        </div>
      );
    } else {
      const leftText = "0–100%";
      const midText = snapshot.cacheMissCount > 0 ? `${snapshot.sessCachePctText} · ${t("context.cache.miss").replace("{count}", String(snapshot.cacheMissCount))}` : snapshot.sessCachePctText;
      const rightText = t("chart.axis.lastPct").replace("{pct}", `${snapshot.cachePct}%`);
      const bars: ReactNode[] = [];
      forEachBin(cols, n, (b, s0, s1) => {
        let sumRead = 0;
        let sumPrompt = 0;
        let hadMiss = false;
        for (let i = s0; i < s1; i++) {
          const st = steps[i]!;
          sumRead += st.cacheRead || 0;
          sumPrompt += st.prompt || 0;
          if (i > 0 && st.prompt > 0 && (st.cacheRead || 0) / st.prompt < 0.5) hadMiss = true;
        }
        const pct = sumPrompt > 0 ? Math.max(0, Math.min(1, sumRead / sumPrompt)) : 0;
        if (pct <= 0.01) {
          bars.push(
            <span key={b} className="ctx-bar-cell" style={{ ...barStyle(2), borderRadius: 0.75, backgroundColor: b === 0 ? palette.layer3Rgb : palette.warningRgb, opacity: b === 0 ? 0.7 : 0.85 }} />,
          );
        } else {
          const isMiss = hadMiss && pct < 0.65;
          bars.push(
            <span key={b} className="ctx-bar-cell" style={barStyle(Math.max(3, Math.round(pct * INNER_H)))}>
              <span style={{ display: "block", width: "100%", height: "100%", borderRadius: 1, backgroundColor: isMiss ? palette.warningRgb : palette.textMutedRgb, opacity: isMiss ? 0.82 : pct >= 0.9 ? 0.85 : 0.62 }} />
            </span>,
          );
        }
      });
      card = (
        <div className="ctx-time-card">
          <div className="ctx-plot-frame" style={{ height: CHART_H }}>
            <PlotDots palette={palette} />
            <div className="ctx-plot-bars" style={{ paddingBlockStart: PAD_T, paddingBlockEnd: PAD_B }}>
              {bars}
            </div>
          </div>
          <div className="ctx-axis">
            <span className="ctx-faint">{leftText}</span>
            <span className="ctx-faint">{midText}</span>
            <span className="ctx-muted">{rightText}</span>
          </div>
        </div>
      );
    }
  } else if (timeMode === "total") {
    const firstIdx = steps[0]?.index || 1;
    const lastIdx = steps[n - 1]?.index || n;
    const leftText = n > 0 ? `#${firstIdx} · ${fmtTok(steps[0]!.prompt)}` : "";
    const midText = snapshot.compactionTrigger ? t("chart.axis.compactAt").replace("{tokens}", fmtTok(snapshot.compactionTrigger)) : "";
    const rightText = n > 0 ? `#${lastIdx} · ${fmtTok(steps[n - 1]!.prompt)}` : "";
    card = (
      <div className="ctx-time-card">
        <div className="ctx-plot-frame" style={{ height: CHART_H }}>
          <PlotDots palette={palette} opacity={0.5} />
          <TotalCurve snapshot={snapshot} palette={palette} />
        </div>
        <div className="ctx-axis">
          <span className="ctx-faint">{leftText}</span>
          <span className="ctx-faint">{midText}</span>
          <span className="ctx-muted">{rightText}</span>
        </div>
      </div>
    );
  } else {
    const { bins, peakIdx } = added;
    const highlight = new Set<number>();
    if (focus != null) {
      const isSmallFocus = focus === SMALL_KEY;
      for (let b = 0; b < cols; b++) {
        const bin = bins[b]!;
        if (bin.tot <= 0) continue;
        const hit = isSmallFocus ? bin.hasSmall || (bin.catId !== "unattributed" && derived.smallSet.has(bin.catId)) : bin.catSet.has(focus as ContextCategory) || bin.catId === focus;
        if (hit) highlight.add(b);
      }
    }
    const bars: ReactNode[] = [];
    for (let b = 0; b < cols; b++) {
      const bin = bins[b]!;
      if (bin.tot <= 0) {
        bars.push(<span key={b} className="ctx-bar-cell" style={{ ...barStyle(1), backgroundColor: palette.layer3Rgb }} />);
        continue;
      }
      const focused = focus == null ? false : highlight.has(b);
      const dim = focus != null && !focused;
      const isPeak = focus == null && b === peakIdx;
      const fill = focused ? palette.textStrongRgb : catStyle(palette, bin.catId).dotHex;
      const opacity = dim ? 0.3 : focused || isPeak ? 0.96 : 0.8;
      bars.push(
        <span key={b} className="ctx-bar-cell" style={barStyle(bin.bh)}>
          <span style={{ display: "block", width: "100%", height: "100%", borderRadius: 1, backgroundColor: fill, opacity }} />
        </span>,
      );
    }
    card = (
      <div className="ctx-time-card">
        <div className="ctx-plot-frame" style={{ height: CHART_H }}>
          <PlotDots palette={palette} />
          <div className="ctx-plot-bars" style={{ paddingBlockStart: PAD_T, paddingBlockEnd: PAD_B }}>
            {bars}
          </div>
        </div>
        <div className="ctx-axis">
          <span className="ctx-faint">{added.leftText}</span>
          <span className="ctx-faint">{added.count > 1 ? t("chart.axis.peak").replace("{tokens}", fmtTok(added.peak)) : ""}</span>
          <span className="ctx-muted">{added.rightText}</span>
        </div>
      </div>
    );
  }

  return (
    <section className="ctx-section" aria-label={t(titleKey)}>
      <div className="ctx-section-hdr">
        <span className="ctx-sub">{t(titleKey)}</span>
        <div className="ctx-mode-group" role="group" aria-label={t("chart.mode.label")}>
          {modeButton("added", "chart.mode.added")}
          {modeButton("total", "chart.mode.total")}
          {modeButton("cache", "chart.mode.cache")}
        </div>
      </div>
      {card}
    </section>
  );
}
