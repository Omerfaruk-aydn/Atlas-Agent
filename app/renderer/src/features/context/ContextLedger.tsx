// The granular ledger: Session content and Setup & rules, with inline
// drilldown into the largest items of each bucket.

import { fmtBytes, fmtPct, fmtTok, focusMatches, itemLabel, bucketLabel, SMALL_KEY, type ContextBucket, type ContextDerived, type ContextFocus, type ContextItem, type ContextSnapshot } from "../../lib/context";
import { catStyle, type ContextPalette } from "../../lib/context-palette";
import { t, type Key } from "../../lib/i18n";
import { useContextView } from "../../stores/context";
import { CategoryIcon, GlyphIcon } from "./ContextIcons";

function cornersOf(first: boolean, last: boolean): string | undefined {
  if (first && last) return "5.5px";
  if (first) return "5.5px 5.5px 0 0";
  if (last) return "0 0 5.5px 5.5px";
  return undefined;
}

export function ContextLedger({
  snapshot,
  derived,
  palette,
  innerW,
  selectedCat,
  hoverId,
  onSelect,
  onHoverEnter,
  onHoverLeave,
  onOpenRaw,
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
  onOpenRaw(item?: ContextItem): void;
}) {
  const showAll = useContextView((s) => s.showAll);
  const showAllItems = useContextView((s) => s.showAllItems);
  const { denom, suppressed, smallSet, useDisp, isEst } = derived;
  const wide = innerW >= 420;
  const barW = Math.max(44, Math.min(116, Math.round(innerW * (wide ? 0.22 : 0.16))));
  const focus: ContextFocus = (hoverId as ContextFocus) ?? selectedCat;

  const renderSection = (key: string, titleKey: Key, buckets: ContextBucket[], sum: number, includeFooter: boolean) => {
    if (buckets.length === 0) return null;
    return (
      <section key={key} className="ctx-section" aria-label={t(titleKey)}>
        <div className="ctx-section-hdr">
          <span className="ctx-sub">{t(titleKey)}</span>
          <span className="ctx-micro ctx-faint ctx-num">
            {isEst ? "~" : ""}
            {fmtTok(sum)}
          </span>
        </div>
        <div className="ctx-ledger-card">
          {buckets.map((b, bi) => {
            const isFirstRow = bi === 0;
            const hasTopLine = bi > 0;
            const isSel = selectedCat === b.id;
            const isSelGroup = selectedCat === SMALL_KEY && smallSet.has(b.id);
            const isFocus = focusMatches(focus, b.id, smallSet);
            const isDim = focus != null && !isFocus;
            const dimKind = !isDim ? 0 : hoverId ? 2 : 1;
            const dimAlpha = dimKind === 2 ? 0.7 : dimKind === 1 ? 0.54 : 1;
            const canOpen = b.items.length > 0;
            const isLastRow = bi === buckets.length - 1 && !(isSel && canOpen);
            const st = catStyle(palette, b.id);
            const ratio = suppressed ? 0 : Math.max(0, Math.min(1, b.displayTok / Math.max(1, denom)));
            const fillW = Math.round(ratio * barW);
            const trackFill = dimKind === 2 ? palette.trackDimHoverHex : dimKind === 1 ? palette.trackDimSelHex : palette.layer3Rgb;
            const label = bucketLabel(b, snapshot.media);
            let hint: string | null = null;
            if (wide) {
              if (b.id === "codemode" && (b.inTok ?? 0) + (b.outTok ?? 0) > 0) {
                const inP = Math.round(((b.inTok ?? 0) / ((b.inTok ?? 0) + (b.outTok ?? 0))) * 100);
                hint = t("ledger.inPct").replace("{pct}", String(inP));
              } else if (b.id === "media" && snapshot.media.count > 0) {
                hint = `${snapshot.media.count}${snapshot.media.bytes > 0 ? ` · ${fmtBytes(snapshot.media.bytes)}` : ""}`;
              }
            }
            const expanded = isSel && canOpen;
            const visible = showAll[b.id] ? b.items : b.items.slice(0, 8);
            const extraCount = Math.max(0, b.items.length - visible.length);
            const drillLast = bi === buckets.length - 1 && !includeFooter;
            return (
              <div key={b.id} className="ctx-ledger-group">
                <button
                  type="button"
                  className="ctx-row"
                  data-open={canOpen || undefined}
                  data-focused={isFocus || undefined}
                  data-selected={isSel || isSelGroup || undefined}
                  aria-expanded={canOpen ? expanded : undefined}
                  style={{
                    borderRadius: cornersOf(isFirstRow, isLastRow),
                    backgroundColor: isSel || isSelGroup ? palette.layer1Rgb : undefined,
                  }}
                  onPointerEnter={() => onHoverEnter(b.id)}
                  onPointerLeave={() => onHoverLeave(b.id)}
                  onFocus={() => onHoverEnter(b.id)}
                  onBlur={() => onHoverLeave(b.id)}
                  onClick={canOpen ? () => onSelect(b.id) : undefined}
                >
                  {hasTopLine && <span className="ctx-row-line" aria-hidden="true" style={{ backgroundColor: palette.borderWeakRgb }} />}
                  <span className="ctx-row-inner" style={{ opacity: dimAlpha }}>
                    <CategoryIcon id={b.id} size={13} style={{ color: isFocus ? palette.textStrongRgb : st.iconHex, flex: "none" }} />
                    <span className="ctx-row-label" data-medium={(isSel || isSelGroup) || undefined} style={{ color: palette.textStrongRgb }}>
                      {label}
                    </span>
                    {hint && <span className="ctx-row-hint">{hint}</span>}
                    {!suppressed && (
                      <span className="ctx-bar-track" style={{ width: barW, backgroundColor: trackFill }}>
                        {fillW > 0 && (
                          <span
                            className="ctx-bar-fill"
                            style={{
                              width: Math.min(barW, Math.max(2, fillW)),
                              backgroundColor: isFocus ? palette.textStrongRgb : st.dotHex,
                            }}
                          />
                        )}
                      </span>
                    )}
                    <span className="ctx-row-tok ctx-num" style={{ color: palette.textStrongRgb }}>
                      {fmtTok(useDisp ? b.displayTok : b.estTok)}
                    </span>
                    <span className="ctx-row-pct ctx-num ctx-faint">{suppressed ? "—" : fmtPct(b.shareUsed)}</span>
                  </span>
                </button>
                {expanded && (
                  <div
                    className="ctx-drilldown"
                    style={{
                      backgroundColor: palette.layer1Rgb,
                      borderBottomLeftRadius: drillLast ? 5.5 : undefined,
                      borderBottomRightRadius: drillLast ? 5.5 : undefined,
                    }}
                  >
                    {visible.map((it, idx) => {
                      const clickable = !!it.ref;
                      const textLabel = itemLabel(it);
                      return (
                        <button
                          key={`${it.id}-${idx}`}
                          type="button"
                          className="ctx-drill-row"
                          data-clickable={clickable || undefined}
                          disabled={!clickable}
                          title={clickable ? t("ledger.inspectItem").replace("{label}", textLabel) : undefined}
                          onClick={clickable ? () => onOpenRaw(it) : undefined}
                        >
                          <span className="ctx-drill-label">{textLabel}</span>
                          {clickable && <GlyphIcon name="chevron" size={12} className="ctx-drill-chevron" style={{ color: palette.textFaintRgb }} />}
                          <span className="ctx-drill-tok ctx-num">{fmtTok(it.tokens)}</span>
                        </button>
                      );
                    })}
                    {extraCount > 0 && (
                      <button type="button" className="ctx-drill-more" onClick={() => showAllItems(b.id)}>
                        {t("ledger.showMore").replace("{count}", String(extraCount))}
                      </button>
                    )}
                    {b.count > b.items.length && b.items.length > 0 && (
                      <button
                        type="button"
                        className="ctx-drill-more"
                        title={t("ledger.viewAllInRaw").replace("{count}", String(b.count))}
                        onClick={() => onOpenRaw()}
                      >
                        {t("ledger.largestOf").replace("{shown}", String(b.items.length)).replace("{total}", String(b.count))}
                      </button>
                    )}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      </section>
    );
  };

  return (
    <>
      {renderSection("sec-sess", "stats.session", derived.sessionBuckets, derived.sessionSum, derived.setupBuckets.length === 0)}
      {renderSection("sec-setup", "ledger.setupAndRules", derived.setupBuckets, derived.setupSum, true)}
    </>
  );
}
