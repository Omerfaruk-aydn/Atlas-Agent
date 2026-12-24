// Theme-derived palette for the Context panel. Colours are read from Atlas CSS
// tokens and mixed into quiet category tints, so both themes stay coherent.

import type { ContextCategory } from "./context";

export interface Rgb {
  r: number;
  g: number;
  b: number;
  a: number;
}

function clamp(x: number): number {
  if (x < 0) return 0;
  if (x > 255) return 255;
  return Math.round(x);
}

export function parseColor(raw: string): Rgb {
  const s = (raw || "").trim().toLowerCase();
  if (s.startsWith("#")) {
    const h = s.slice(1);
    if (h.length === 3) {
      return {
        r: parseInt(h[0]! + h[0]!, 16) || 0,
        g: parseInt(h[1]! + h[1]!, 16) || 0,
        b: parseInt(h[2]! + h[2]!, 16) || 0,
        a: 255,
      };
    }
    if (h.length === 6 || h.length === 8) {
      return {
        r: parseInt(h.slice(0, 2), 16) || 0,
        g: parseInt(h.slice(2, 4), 16) || 0,
        b: parseInt(h.slice(4, 6), 16) || 0,
        a: h.length === 8 ? parseInt(h.slice(6, 8), 16) : 255,
      };
    }
  }
  const m = /^rgba?\(([^)]+)\)$/.exec(s);
  if (m) {
    const body = m[1]!;
    let alpha = 1;
    let rgbPart = body;
    if (body.includes("/")) {
      const [left, right] = body.split("/");
      rgbPart = left ?? "";
      alpha = Number.parseFloat((right ?? "").trim());
      if (Number.isNaN(alpha)) alpha = 1;
    }
    const parts = rgbPart
      .split(/[,\s]+/)
      .map((p) => p.trim())
      .filter(Boolean);
    const channel = (value: string | undefined): number => {
      if (!value) return 0;
      if (value.endsWith("%")) return clamp((Number.parseFloat(value) / 100) * 255);
      return clamp(Number.parseFloat(value) || 0);
    };
    if (parts.length >= 3) {
      if (parts.length >= 4 && !body.includes("/")) {
        const parsed = Number.parseFloat(parts[3]!);
        if (!Number.isNaN(parsed)) alpha = parsed;
      }
      return { r: channel(parts[0]), g: channel(parts[1]), b: channel(parts[2]), a: clamp(alpha * 255) };
    }
  }
  return { r: 128, g: 128, b: 128, a: 255 };
}

export function over(fg: Rgb, bg: Rgb): Rgb {
  const a = (Number.isFinite(fg.a) ? fg.a : 255) / 255;
  const inv = 1 - a;
  return {
    r: clamp(fg.r * a + bg.r * inv),
    g: clamp(fg.g * a + bg.g * inv),
    b: clamp(fg.b * a + bg.b * inv),
    a: 255,
  };
}

export function mix(a: Rgb, b: Rgb, t: number): Rgb {
  const u = Math.max(0, Math.min(1, t));
  const inv = 1 - u;
  return {
    r: clamp(a.r * inv + b.r * u),
    g: clamp(a.g * inv + b.g * u),
    b: clamp(a.b * inv + b.b * u),
    a: 255,
  };
}

function h2(n: number): string {
  const s = clamp(n).toString(16);
  return s.length < 2 ? `0${s}` : s;
}

export function hex(c: Rgb): string {
  return `#${h2(c.r)}${h2(c.g)}${h2(c.b)}${h2(c.a === undefined ? 255 : c.a)}`;
}

export function rgbHex(c: Rgb): string {
  return `#${h2(c.r)}${h2(c.g)}${h2(c.b)}`;
}

function srgbLin(b: number): number {
  const u = Math.max(0, Math.min(1, b / 255));
  return u <= 0.04045 ? u / 12.92 : ((u + 0.055) / 1.055) ** 2.4;
}

function relLuma(c: Rgb): number {
  return 0.2126 * srgbLin(c.r) + 0.7152 * srgbLin(c.g) + 0.0722 * srgbLin(c.b);
}

export function contrastRatio(a: Rgb, b: Rgb): number {
  const la = relLuma(a);
  const lb = relLuma(b);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

function ensureContrast(fg: Rgb, bg: Rgb, target: Rgb, minRatio: number): Rgb {
  if (contrastRatio(fg, bg) >= minRatio) return fg;
  let lo = 0;
  let hi = 1;
  let best = target;
  for (let i = 0; i < 10; i++) {
    const mid = (lo + hi) * 0.5;
    const candidate = mix(fg, target, mid);
    if (contrastRatio(candidate, bg) >= minRatio) {
      best = candidate;
      hi = mid;
    } else {
      lo = mid;
    }
  }
  return best;
}

export interface ContextCatStyle {
  id: ContextCategory;
  dot: Rgb;
  icon: Rgb;
  fill: Rgb;
  edge: Rgb;
  dotHex: string;
  dotRgb: string;
  iconHex: string;
  fillHex: string;
  fillDimHoverHex: string;
  fillDimSelHex: string;
  fillRgb: string;
  edgeHex: string;
}

export interface ContextPalette {
  key: string;
  dark: boolean;
  bg: Rgb;
  layer1: Rgb;
  layer2: Rgb;
  layer3: Rgb;
  borderWeak: Rgb;
  borderBase: Rgb;
  borderStrong: Rgb;
  textStrong: Rgb;
  textMuted: Rgb;
  textFaint: Rgb;
  accent: Rgb;
  warning: Rgb;
  danger: Rgb;
  info: Rgb;
  success: Rgb;
  bgRgb: string;
  layer1Rgb: string;
  layer2Rgb: string;
  layer3Rgb: string;
  borderWeakRgb: string;
  borderBaseRgb: string;
  borderStrongRgb: string;
  textStrongRgb: string;
  textMutedRgb: string;
  textFaintRgb: string;
  warningRgb: string;
  infoRgb: string;
  borderDimHoverHex: string;
  borderDimSelHex: string;
  trackDimHoverHex: string;
  trackDimSelHex: string;
  trackDimOtherHex: string;
  cats: Record<ContextCategory, ContextCatStyle>;
  sheenBg: string;
  hatchBg: string;
  dotMatrixBg: string;
}

function makeCat(id: ContextCategory, dot: Rgb, fill: Rgb, edge: Rgb, target: Rgb, minIconContrast: number, trayBg: Rgb): ContextCatStyle {
  const topBg = target.r > 128 ? mix(fill, { r: 255, g: 255, b: 255, a: 255 }, 0.06) : fill;
  const icon = ensureContrast(dot, topBg, target, minIconContrast);
  const fillDimHover = mix(trayBg, fill, 0.62);
  const fillDimSel = mix(trayBg, fill, 0.42);
  return {
    id,
    dot,
    icon,
    fill,
    edge,
    dotHex: hex(dot),
    dotRgb: rgbHex(dot),
    iconHex: hex(icon),
    fillHex: hex(fill),
    fillDimHoverHex: hex(fillDimHover),
    fillDimSelHex: hex(fillDimSel),
    fillRgb: rgbHex(fill),
    edgeHex: hex(edge),
  };
}

function dataUri(svg: string): string {
  return `url("data:image/svg+xml,${encodeURIComponent(svg)}")`;
}

let cached: ContextPalette | null = null;

export function resolveContextPalette(dark: boolean): ContextPalette {
  const key = dark ? "dark" : "light";
  if (cached && cached.key === key) return cached;
  const read = (name: string, fallback: string): string => {
    if (typeof document === "undefined" || typeof getComputedStyle === "undefined") return fallback;
    const value = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
    return value || fallback;
  };
  const defaults = dark
    ? {
        surface: "#141415",
        surface1: "#18181a",
        surface2: "#1f1f22",
        surface3: "#29292d",
        ink: "#ececed",
        ink2: "#a6a6ad",
        ink3: "#808088",
        line1: "rgb(255 255 255 / 0.06)",
        line2: "rgb(255 255 255 / 0.10)",
        line3: "rgb(255 255 255 / 0.18)",
        info: "#7ea2ff",
        warning: "#f5b83d",
        danger: "#ff6b63",
        success: "#3dd68c",
        blue: "#7ea2ff",
        cyan: "#62c7d6",
        purple: "#b4a0ed",
        pink: "#e58cb0",
        orange: "#f0a068",
        yellow: "#e0c15c",
      }
    : {
        surface: "#ffffff",
        surface1: "#f9f8f6",
        surface2: "#f1efeb",
        surface3: "#e8e5df",
        ink: "#1a1917",
        ink2: "#5a5650",
        ink3: "#736f68",
        line1: "rgb(26 25 23 / 0.07)",
        line2: "rgb(26 25 23 / 0.11)",
        line3: "rgb(26 25 23 / 0.20)",
        info: "#2f5bd3",
        warning: "#9a6400",
        danger: "#c9362f",
        success: "#157347",
        blue: "#4f7fe0",
        cyan: "#2a8e9e",
        purple: "#7b65c4",
        pink: "#c2557d",
        orange: "#c2682a",
        yellow: "#a8871f",
      };
  const bg = parseColor(read("--atlas-surface", defaults.surface));
  const flat = (name: string, fallback: string): Rgb => over(parseColor(read(name, fallback)), bg);
  const layer1 = flat("--atlas-surface-1", defaults.surface1);
  const layer2 = flat("--atlas-surface-2", defaults.surface2);
  const layer3 = flat("--atlas-surface-3", defaults.surface3);
  const borderWeak = flat("--atlas-line-1", defaults.line1);
  const borderBase = flat("--atlas-line-2", defaults.line2);
  const borderStrong = flat("--atlas-line-3", defaults.line3);
  const textStrong = flat("--atlas-ink", defaults.ink);
  const textMuted = flat("--atlas-ink-2", defaults.ink2);
  const textFaint = flat("--atlas-ink-3", defaults.ink3);
  const infoCol = flat("--atlas-info", defaults.info);
  const warning = flat("--atlas-warning", defaults.warning);
  const danger = flat("--atlas-danger", defaults.danger);
  const success = flat("--atlas-success", defaults.success);
  const blue = flat("--atlas-cat-blue", defaults.blue);
  const cyan = flat("--atlas-cat-cyan", defaults.cyan);
  const purple = flat("--atlas-cat-purple", defaults.purple);
  const pink = flat("--atlas-cat-pink", defaults.pink);
  const orange = flat("--atlas-cat-orange", defaults.orange);
  const yellow = flat("--atlas-cat-yellow", defaults.yellow);

  const dotLift = dark ? textStrong : { r: 22, g: 22, b: 22, a: 255 };
  const tone = (seed: Rgb, lift: number, wash: number): [Rgb, Rgb, Rgb] => {
    const dot = mix(seed, dotLift, dark ? lift : lift * 0.25);
    const base = dark ? mix(layer1, layer2, 0.45) : layer1;
    const fill = mix(base, dot, dark ? wash : wash * 0.7);
    const edge = mix(borderBase, dot, dark ? 0.2 : 0.18);
    return [dot, fill, edge];
  };

  const [shDot, shFill, shEdge] = tone(success, 0.1, 0.13);
  const [agDot, agFill, agEdge] = tone(purple, 0.42, 0.14);
  const [cmDot, cmFill, cmEdge] = tone(mix(textMuted, infoCol, 0.35), 0.12, 0.11);
  const [flDot, flFill, flEdge] = tone(infoCol, 0.12, 0.13);
  const [skDot, skFill, skEdge] = tone(pink, 0.42, 0.15);
  const [ggDot, ggFill, ggEdge] = tone(orange, 0.38, 0.15);
  const [glDot, glFill, glEdge] = tone(yellow, 0.34, 0.14);
  const [mcDot, mcFill, mcEdge] = tone(cyan, 0.4, 0.14);
  const [ccDot, ccFill, ccEdge] = tone(blue, 0.4, 0.13);
  const [mdDot, mdFill, mdEdge] = tone(orange, 0.28, 0.12);
  const [cpDot, cpFill, cpEdge] = tone(mix(textMuted, cyan, 0.22), 0.2, 0.1);
  const [ntDot, ntFill, ntEdge] = tone(mix(textFaint, textMuted, 0.5), 0.15, 0.08);
  const [unSeedDot] = tone(mix(textFaint, textMuted, 0.4), 0.08, 0.06);

  const chDot = mix(textStrong, textMuted, 0.35);
  const chFill = mix(layer2, textStrong, dark ? 0.08 : 0.06);
  const chEdge = borderBase;
  const rsDot = mix(warning, dotLift, dark ? 0.25 : 0.1);
  const rsFill = mix(layer1, warning, dark ? 0.12 : 0.09);
  const rsEdge = borderWeak;
  const syDot = textFaint;
  const syFill = layer2;
  const syEdge = borderWeak;
  const unDot = unSeedDot;
  const unFill = dark ? mix(bg, layer1, 0.85) : mix(bg, layer1, 0.65);
  const unEdge = borderWeak;

  const cats: Record<ContextCategory, ContextCatStyle> = {
    shell: makeCat("shell", shDot, shFill, shEdge, dotLift, 6.4, layer1),
    agents: makeCat("agents", agDot, agFill, agEdge, dotLift, 6.4, layer1),
    codemode: makeCat("codemode", cmDot, cmFill, cmEdge, dotLift, 6.4, layer1),
    files: makeCat("files", flDot, flFill, flEdge, dotLift, 6.4, layer1),
    skills: makeCat("skills", skDot, skFill, skEdge, dotLift, 6.4, layer1),
    agents_global: makeCat("agents_global", ggDot, ggFill, ggEdge, dotLift, 6.4, layer1),
    agents_local: makeCat("agents_local", glDot, glFill, glEdge, dotLift, 6.4, layer1),
    mcp: makeCat("mcp", mcDot, mcFill, mcEdge, dotLift, 6.4, layer1),
    cm_catalog: makeCat("cm_catalog", ccDot, ccFill, ccEdge, dotLift, 6.4, layer1),
    baseline: makeCat("baseline", syDot, syFill, syEdge, dotLift, 5.8, layer1),
    chat: makeCat("chat", chDot, chFill, chEdge, dotLift, 6.8, layer1),
    reasoning: makeCat("reasoning", rsDot, rsFill, rsEdge, dotLift, 6.4, layer1),
    media: makeCat("media", mdDot, mdFill, mdEdge, dotLift, 6.4, layer1),
    compaction: makeCat("compaction", cpDot, cpFill, cpEdge, dotLift, 6.0, layer1),
    notices: makeCat("notices", ntDot, ntFill, ntEdge, dotLift, 5.8, layer1),
    unattributed: makeCat("unattributed", unDot, unFill, unEdge, dotLift, 6.2, layer1),
  };

  const sheenTop = dark ? "0.065" : "0.24";
  const sheenSvg = `<svg xmlns="http://www.w3.org/2000/svg" width="4" height="64" viewBox="0 0 4 64"><defs><linearGradient id="g" x1="0" y1="0" x2="0" y2="1"><stop offset="0%" stop-color="#ffffff" stop-opacity="${sheenTop}"/><stop offset="55%" stop-color="#ffffff" stop-opacity="0"/></linearGradient></defs><rect width="4" height="64" fill="url(#g)"/></svg>`;
  const hatchSvg = `<svg xmlns="http://www.w3.org/2000/svg" width="600" height="144" viewBox="0 0 600 144"><defs><pattern id="p" width="6" height="6" patternUnits="userSpaceOnUse"><path d="M-1,1 l2,-2 M0,6 l6,-6 M5,7 l2,-2" stroke="${rgbHex(textFaint)}" stroke-width="0.95" opacity="0.38"/></pattern></defs><rect width="600" height="144" fill="url(#p)"/></svg>`;
  const dotCol = dark ? rgbHex(layer3) : rgbHex(borderBase);
  const dotSvg = `<svg xmlns="http://www.w3.org/2000/svg" width="720" height="64" viewBox="0 0 720 64"><defs><pattern id="d" width="6" height="6" patternUnits="userSpaceOnUse"><rect x="2" y="2" width="1.6" height="1.6" fill="${dotCol}" opacity="${dark ? "0.72" : "0.58"}"/></pattern></defs><rect width="720" height="64" fill="url(#d)"/></svg>`;

  cached = {
    key,
    dark,
    bg,
    layer1,
    layer2,
    layer3,
    borderWeak,
    borderBase,
    borderStrong,
    textStrong,
    textMuted,
    textFaint,
    accent: textStrong,
    warning,
    danger,
    info: infoCol,
    success,
    bgRgb: rgbHex(bg),
    layer1Rgb: rgbHex(layer1),
    layer2Rgb: rgbHex(layer2),
    layer3Rgb: rgbHex(layer3),
    borderWeakRgb: rgbHex(borderWeak),
    borderBaseRgb: rgbHex(borderBase),
    borderStrongRgb: rgbHex(borderStrong),
    textStrongRgb: rgbHex(textStrong),
    textMutedRgb: rgbHex(textMuted),
    textFaintRgb: rgbHex(textFaint),
    warningRgb: rgbHex(warning),
    infoRgb: rgbHex(infoCol),
    borderDimHoverHex: hex(mix(layer1, borderBase, 0.62)),
    borderDimSelHex: hex(mix(layer1, borderBase, 0.42)),
    trackDimHoverHex: hex(mix(bg, layer3, 0.7)),
    trackDimSelHex: hex(mix(bg, layer3, 0.54)),
    trackDimOtherHex: hex(mix(bg, layer3, 0.52)),
    cats,
    sheenBg: dataUri(sheenSvg),
    hatchBg: dataUri(hatchSvg),
    dotMatrixBg: dataUri(dotSvg),
  };
  return cached;
}

export function catStyle(pal: ContextPalette, id: ContextCategory): ContextCatStyle {
  return pal.cats[id] ?? pal.cats.unattributed;
}
