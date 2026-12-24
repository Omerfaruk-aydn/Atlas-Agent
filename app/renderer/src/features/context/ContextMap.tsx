// The compact proportional Map: a squarified treemap of what fills the
// context window. Small categories fold into one Setup/Other tile, and the
// unattributed residual (when present) gets its own hatched column.

import { useMemo, type CSSProperties } from "react";
import {
  bucketLabel,
  categoryShort,
  fmtPct,
  fmtTok,
  layoutTreemap,
  SETUP_CATEGORIES,
  SMALL_KEY,
  type ContextBucket,
  type ContextCategory,
  type ContextDerived,
  type ContextFocus,
  type ContextSnapshot,
  type TreemapLeaf,
} from "../../lib/context";
import { catStyle, type ContextPalette } from "../../lib/context-palette";
import { t } from "../../lib/i18n";
import { CategoryIcon } from "./ContextIcons";

const CANON_W = 480;
const CANON_H = 96;
const TRAY_PAD = 3;
const TILE_PAD = 1;

type MapCat = ContextCategory | typeof SMALL_KEY;

interface MapItem {
  id: string;
  cat: MapCat;
  label: string;
  value: number;
  share: number;
  kind: "cat" | "leaf" | "small" | "other";
}

function bucketMapLabel(bucket: ContextBucket, snapshot: ContextSnapshot): string {
  if (bucket.id === "agents_global" || bucket.id === "agents_local" || bucket.id === "media") return bucketLabel(bucket, snapshot.media);
  return categoryShort(bucket.id);
}

function buildMapTree(snapshot: ContextSnapshot) {
  const mapDenom = Math.max(1, snapshot.measured > 0 ? snapshot.measured : snapshot.estTotal);
  const knownItems: MapItem[] = [];
  let unattrTok = 0;
  let smallSum = 0;
  let smallAllSetup = true;
  let knownSum = 0;

  for (const b of snapshot.buckets) {
    if (b.displayTok <= 0) continue;
    if (b.displayTok / mapDenom < 0.018) {
      smallSum += b.displayTok;
      if (!SETUP_CATEGORIES.includes(b.id)) smallAllSetup = false;
      continue;
    }
    knownSum += b.displayTok;
    knownItems.push({
      id: `c-${b.id}`,
      cat: b.id,
      label: bucketMapLabel(b, snapshot),
      value: b.displayTok,
      share: b.shareUsed,
      kind: b.items.length > 0 ? "cat" : "leaf",
    });
  }

  if (smallSum > 0 && smallSum / mapDenom >= 0.008) {
    knownSum += smallSum;
    knownItems.push({
      id: "c-small",
      cat: SMALL_KEY,
      label: t(smallAllSetup ? "chart.map.setup" : "chart.map.other"),
      value: smallSum,
      share: smallSum / mapDenom,
      kind: "small",
    });
  }

  if (snapshot.unattributedTok > 0 && snapshot.unattributedTok / mapDenom >= 0.015) {
    unattrTok = snapshot.unattributedTok;
  }

  const grandSum = Math.max(1, knownSum + unattrTok);
  const unattrFrac = unattrTok > 0 ? unattrTok / grandSum : 0;
  const unattrCanonW = CANON_W * unattrFrac;
  const includeUnattr = unattrCanonW > 2;
  const knownCanonW = includeUnattr ? Math.max(0, CANON_W - unattrCanonW) : CANON_W;
  const knownFrac = knownCanonW / CANON_W;

  const leaves: TreemapLeaf<MapItem>[] = layoutTreemap(knownItems, knownCanonW, CANON_H).map((leaf) => ({
    ...leaf,
    rx: leaf.rx * knownFrac,
    rw: leaf.rw * knownFrac,
  }));
  if (includeUnattr) {
    const other: MapItem = {
      id: "c-other",
      cat: "unattributed",
      label: t("category.unattributed"),
      value: unattrTok,
      share: unattrTok / mapDenom,
      kind: "other",
    };
    leaves.push({
      item: other,
      rx: leaves.length > 0 ? knownFrac : 0,
      ry: 0,
      rw: leaves.length > 0 ? unattrFrac : 1,
      rh: 1,
    });
  }
  return leaves;
}

function tileSpec(leaf: TreemapLeaf<MapItem>, snapshot: ContextSnapshot, pal: ContextPalette, mapW: number, mapH: number) {
  const item = leaf.item;
  const estW = Math.max(2, leaf.rw * mapW);
  const estH = Math.max(2, leaf.rh * mapH);
  const rw = Math.max(2, estW - TILE_PAD * 2);
  const rh = Math.max(2, estH - TILE_PAD * 2);
  const isSmall = item.kind === "small";
  const isOther = item.kind === "other";
  const styleCat: ContextCategory = isSmall ? "baseline" : (item.cat as ContextCategory);
  const style = catStyle(pal, styleCat);
  const estimated = !(snapshot.measured > 0) && snapshot.estTotal > 0;
  const prefix = estimated ? "~" : "";
  const label = item.label;
  const pctText = `${prefix}${fmtPct(item.share)}`;
  const tokText = `${prefix}${fmtTok(item.value)}`;
  const tileRad = Math.max(2, Math.min(4, Math.floor(Math.min(rw, rh) * 0.45)));
  const showName = rw >= Math.ceil(label.length * 7.2) + 34 && rh >= 24;
  const showVal = rw >= 48 && rh >= 42;
  const tall = rw >= 90 && rh >= 56;
  const showCompactIcon = !showName && rw >= 22 && rh >= 22;
  const showCompactPct = showCompactIcon && rw >= 46 && rh >= 58;
  const needsSheen = !isOther && rw >= 12 && rh >= 12;
  return { item, isSmall, isOther, style, label, pctText, tokText, tileRad, showName, showVal, tall, showCompactIcon, showCompactPct, needsSheen };
}

export function ContextMap({
  snapshot,
  derived,
  palette,
  innerW,
  selectedCat,
  hoverId,
  onSelect,
  onHoverEnter,
  onHoverLeave,
}: {
  snapshot: ContextSnapshot;
  derived: ContextDerived;
  palette: ContextPalette;
  innerW: number;
  selectedCat: ContextFocus;
  hoverId: string | null;
  onSelect(cat: string): void;
  onHoverEnter(cat: string): void;
  onHoverLeave(cat: string): void;
}) {
  const leaves = useMemo(() => buildMapTree(snapshot), [snapshot]);
  const mapW = Math.max(196, innerW - TRAY_PAD * 2 - 1);
  const mapH = innerW >= 500 ? 96 : 88;
  const focus: ContextFocus = (hoverId as ContextFocus) ?? selectedCat;
  const { smallSet } = derived;

  const matchesFocus = (tileCat: MapCat, target: ContextFocus) => {
    if (!target) return false;
    if (tileCat === SMALL_KEY) return target === SMALL_KEY || (target !== "unattributed" && smallSet.has(target as ContextCategory));
    return target === tileCat;
  };

  return (
    <section className="ctx-section" aria-label={t("context.usedTitle")}>
      <div className="ctx-section-hdr">
        <span className="ctx-sub">{t("usage.contextUsed")}</span>
      </div>
      <div className="ctx-map-tray">
        <div className="ctx-map-frame" style={{ height: mapH }}>
          {leaves.map((leaf) => {
            const spec = tileSpec(leaf, snapshot, palette, mapW, mapH);
            const pinned = matchesFocus(spec.item.cat, selectedCat);
            const focused = matchesFocus(spec.item.cat, focus);
            const dim = focus != null && !focused;
            const dimKind = !dim ? 0 : hoverId ? 2 : 1;
            const dimAlpha = dimKind === 2 ? 0.62 : dimKind === 1 ? 0.42 : 1;
            const tileFill = dimKind === 2 ? spec.style.fillDimHoverHex : dimKind === 1 ? spec.style.fillDimSelHex : spec.style.fillHex;
            const borderColor = focused ? palette.borderStrongRgb : dimKind === 2 ? palette.borderDimHoverHex : dimKind === 1 ? palette.borderDimSelHex : palette.borderBaseRgb;
            const borderWidth = pinned ? 1 : focused ? 0.75 : 0.5;
            const motif = spec.isOther ? palette.hatchBg : spec.needsSheen ? palette.sheenBg : undefined;
            const motifSize = spec.isOther ? "100% 100%" : "100% 100%";
            const actionHint = t(pinned ? "chart.map.clickAll" : "chart.map.clickFilter");
            const title = `${spec.label} · ${spec.tokText} (${spec.pctText}) · ${actionHint}`;
            const position: CSSProperties = {
              insetInlineStart: `${leaf.rx * 100}%`,
              insetBlockStart: `${leaf.ry * 100}%`,
              inlineSize: `${leaf.rw * 100}%`,
              blockSize: `${leaf.rh * 100}%`,
              padding: TILE_PAD,
            };
            const contentOpacity = dimAlpha;
            const iconColor = spec.isOther ? palette.textMutedRgb : spec.style.iconHex;
            return (
              <div key={spec.item.id} className="ctx-tile-cell" style={position}>
                <button
                  type="button"
                  className="ctx-tile"
                  title={title}
                  aria-pressed={pinned}
                  aria-label={title}
                  style={{ backgroundColor: tileFill, borderColor, borderWidth, borderRadius: spec.tileRad }}
                  onPointerEnter={() => onHoverEnter(spec.item.cat)}
                  onPointerLeave={() => onHoverLeave(spec.item.cat)}
                  onFocus={() => onHoverEnter(spec.item.cat)}
                  onBlur={() => onHoverLeave(spec.item.cat)}
                  onClick={() => onSelect(spec.item.cat)}
                >
                  {motif && <span className="ctx-tile-motif" aria-hidden="true" style={{ backgroundImage: motif, backgroundSize: motifSize, opacity: dimAlpha, borderRadius: Math.max(1, spec.tileRad - borderWidth) }} />}
                  {spec.showCompactIcon &&
                    (spec.showCompactPct ? (
                      <span className="ctx-tile-compact-col" style={{ insetInlineStart: 7, insetBlockStart: 7, insetInlineEnd: 6, insetBlockEnd: 7, opacity: contentOpacity }}>
                        <CategoryIcon id={spec.isSmall ? "baseline" : (spec.item.cat as ContextCategory)} size={13} style={{ color: iconColor }} />
                        <span className="ctx-tile-compact-pct" style={{ color: spec.isOther ? palette.textMutedRgb : palette.textStrongRgb }}>
                          {spec.pctText}
                        </span>
                      </span>
                    ) : (
                      <span className="ctx-tile-compact-icon" style={{ opacity: contentOpacity }}>
                        <CategoryIcon id={spec.isSmall ? "baseline" : (spec.item.cat as ContextCategory)} size={14} style={{ color: iconColor }} />
                      </span>
                    ))}
                  {spec.showName && (
                    <span
                      className="ctx-tile-body"
                      data-tall={spec.tall || undefined}
                      style={{
                        insetInlineStart: spec.tall ? 9 : 6,
                        insetBlockStart: spec.tall ? 7 : 5,
                        insetInlineEnd: spec.tall ? 8 : 5,
                        insetBlockEnd: spec.tall ? 7 : 4,
                        opacity: contentOpacity,
                      }}
                    >
                      <span className="ctx-tile-name-row">
                        <CategoryIcon id={spec.isSmall ? "baseline" : (spec.item.cat as ContextCategory)} size={12} style={{ color: iconColor }} />
                        <span className="ctx-tile-name" style={{ color: palette.textStrongRgb }}>
                          {spec.label}
                        </span>
                      </span>
                      {spec.showVal && (
                        <span className="ctx-tile-val-row">
                          <span className="ctx-tile-pct" data-tall={spec.tall || undefined} style={{ color: spec.tall ? palette.textStrongRgb : palette.textMutedRgb }}>
                            {spec.pctText}
                          </span>
                          {spec.tall && (
                            <span className="ctx-tile-tok" style={{ color: palette.textFaintRgb }}>
                              {spec.tokText}
                            </span>
                          )}
                        </span>
                      )}
                    </span>
                  )}
                </button>
              </div>
            );
          })}
        </div>
      </div>
    </section>
  );
}
