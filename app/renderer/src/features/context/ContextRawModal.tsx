// The Raw context dialog: wire-order tape, filterable parts rail and a reader
// for the exact text or media sent for the selected part.

import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import type { Message } from "../../api/types";
import {
  fmtBytes,
  fmtTok,
  itemLabel,
  resolveContextPart,
  toolViewOf,
  type ContextItem,
  type ContextPartMediaPreview,
  type ContextRawItem,
  type ContextSnapshot,
  type ContextToolView,
  type ResolvedContextPart,
} from "../../lib/context";
import { catStyle, type ContextPalette } from "../../lib/context-palette";
import { t } from "../../lib/i18n";
import { IconClose, IconCopy } from "../../primitives/icons";
import { Modal } from "../../primitives/ui";
import { useApp } from "../../stores/app";
import { CategoryIcon } from "./ContextIcons";
import { useDelayedHover } from "./useDelayedHover";

type RawFilter = "all" | "system" | "tools" | "messages";
type ToolTab = "all" | "input" | "output" | "error";

interface RailEntry {
  kind: "header" | "item";
  key: string;
  slot?: "system" | "tools" | "messages";
  first?: boolean;
  count?: number;
  tokens?: number;
  item?: ContextRawItem;
}

interface TapeBin {
  slot: string;
  weight: number;
  maxW: number;
  start: number;
  end: number;
  rep: ContextRawItem;
  hasSel: boolean;
}

function buildRailEntries(allItems: ContextRawItem[], filter: RawFilter): RailEntry[] {
  const visible = allItems.filter((it) => filter === "all" || it.slot === filter);
  const slotCount: Record<string, number> = { system: 0, tools: 0, messages: 0 };
  const slotTok: Record<string, number> = { system: 0, tools: 0, messages: 0 };
  for (const it of allItems) {
    if (slotCount[it.slot] !== undefined) {
      slotCount[it.slot]! += 1;
      slotTok[it.slot]! += it.tokens || 0;
    }
  }
  const entries: RailEntry[] = [];
  let lastSlot: string | null = null;
  for (let i = 0; i < visible.length; i++) {
    const it = visible[i]!;
    if (it.slot !== lastSlot) {
      lastSlot = it.slot;
      entries.push({ kind: "header", key: `rr-h-${it.slot}`, slot: it.slot, first: i === 0, count: slotCount[it.slot] ?? 0, tokens: slotTok[it.slot] ?? 0 });
    }
    entries.push({ kind: "item", key: `rr-i-${it.idx}`, item: it });
  }
  return entries;
}

function buildTapeBins(allItems: ContextRawItem[], selectedId: string | null, safeTot: number): TapeBin[] {
  const selectedIdx = allItems.findIndex((x) => x.id === selectedId);
  const minShare = allItems.length > 180 ? 0.011 : allItems.length > 80 ? 0.006 : 0.003;
  const bins: TapeBin[] = [];
  for (const it of allItems) {
    const w = Math.max(1, it.tokens || 0);
    const isSel = it.idx === selectedIdx;
    const prev = bins.length > 0 ? bins[bins.length - 1] : null;
    if (!isSel && prev && !prev.hasSel && prev.slot === it.slot && w / safeTot < minShare && prev.weight / safeTot < minShare * 2.4) {
      prev.weight += w;
      prev.end = it.idx;
      if (w > prev.maxW) {
        prev.maxW = w;
        prev.rep = it;
      }
    } else {
      bins.push({ slot: it.slot, weight: w, maxW: w, start: it.idx, end: it.idx, rep: it, hasSel: isSel });
    }
  }
  return bins;
}

function MediaCards({ images, metaColor }: { images: ContextPartMediaPreview[]; metaColor: string }) {
  if (images.length === 0) return null;
  return (
    <div className="ctx-raw-media-list">
      {images.map((im, i) => {
        if (im.nonImage) {
          const label = im.modality === "pdf" ? t("rawModal.media.pdf") : im.modality === "audio" ? t("rawModal.media.audio") : im.modality === "video" ? t("rawModal.media.video") : t("rawModal.media.binary");
          const sub = [im.mime, im.bytes > 0 ? fmtBytes(im.bytes) : "", t("rawModal.media.sentBinary")].filter(Boolean).join(" · ");
          return (
            <div key={i} className="ctx-raw-media-card">
              <span className="ctx-raw-media-glyph" style={{ color: metaColor }}>
                <CategoryIcon id="files" size={15} />
              </span>
              <span className="ctx-raw-media-info">
                <span className="ctx-raw-media-name">{im.name || label}</span>
                <span className="ctx-raw-media-sub">{sub}</span>
              </span>
            </div>
          );
        }
        const fmt = (im.mime || "image").replace(/^image\//, "").toUpperCase();
        const meta = [im.name, fmt, im.bytes > 0 ? fmtBytes(im.bytes) : ""].filter(Boolean).join(" · ");
        return (
          <div key={i} className="ctx-raw-image-card">
            {im.dataUrl ? (
              <div className="ctx-raw-image-frame">
                <img src={im.dataUrl} alt={im.name || t("context.item.image")} draggable={false} />
              </div>
            ) : (
              <div className="ctx-raw-image-frame ctx-raw-image-missing">
                <span className="ctx-micro ctx-faint">{t("rawModal.media.previewSkipped")}</span>
              </div>
            )}
            <span className="ctx-raw-media-sub">{meta}</span>
          </div>
        );
      })}
    </div>
  );
}

function ToolSectionLabel({ label, danger }: { label: string; danger?: boolean }) {
  return <span className="ctx-raw-tool-label" data-danger={danger || undefined}>{label.toUpperCase()}</span>;
}

function getCopyText(toolView: ContextToolView | null, toolTab: ToolTab, resolved: ResolvedContextPart | null): string {
  if (toolView) {
    if (toolTab === "input") return toolView.inp;
    if (toolTab === "output") return toolView.out;
    if (toolTab === "error") return toolView.err;
    return resolved?.text ?? "";
  }
  return resolved?.text ?? "";
}

function copyLabelKey(toolView: ContextToolView | null, toolTab: ToolTab): "action.copy" | "rawModal.copyInput" | "rawModal.copyOutput" | "rawModal.copyError" | "rawModal.copiedPart" | "rawModal.copiedInput" | "rawModal.copiedOutput" | "rawModal.copiedError" {
  if (!toolView || toolTab === "all") return "action.copy";
  return toolTab === "input" ? "rawModal.copyInput" : toolTab === "output" ? "rawModal.copyOutput" : "rawModal.copyError";
}

export function ContextRawModal({
  open,
  onClose,
  snapshot,
  messages,
  targetItem,
  palette,
}: {
  open: boolean;
  onClose(): void;
  snapshot: ContextSnapshot;
  messages: Message[];
  targetItem?: ContextItem | null;
  palette: ContextPalette;
}) {
  const allItems = snapshot.rawItems;
  const totalTok = snapshot.estTotal;
  const [filter, setFilter] = useState<RawFilter>("all");
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [toolTab, setToolTab] = useState<ToolTab>("all");
  const [toolScrollSec, setToolScrollSec] = useState<ToolTab>("input");
  const railRef = useRef<HTMLDivElement>(null);
  const readerRef = useRef<HTMLDivElement>(null);
  const tapeHover = useDelayedHover(60, open ? selectedId : null);

  useEffect(() => {
    if (!open) return;
    setFilter("all");
    setToolTab("all");
    setToolScrollSec("input");
    const want = (targetItem && allItems.find((x) => x.id === targetItem.id)) || allItems[0];
    setSelectedId(want?.id ?? null);
    // The selection is chosen when the dialog opens or its target changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, targetItem?.id]);

  const selected = useMemo(() => allItems.find((x) => x.id === selectedId) ?? allItems[0] ?? null, [allItems, selectedId]);
  const selectedIdx = selected ? allItems.indexOf(selected) : -1;
  const resolved = useMemo<ResolvedContextPart | null>(() => (selected ? resolveContextPart(selected, messages, snapshot.wire) : null), [selected, messages, snapshot.wire]);
  const toolView = useMemo(() => toolViewOf(resolved?.sections), [resolved]);

  useEffect(() => {
    if (!open || !selected) return;
    const row = railRef.current?.querySelector<HTMLElement>(`[data-raw-idx="${selected.idx}"]`);
    row?.scrollIntoView({ block: "nearest" });
  }, [open, selected?.idx, selected?.id, filter]);

  const entries = useMemo(() => buildRailEntries(allItems, filter), [allItems, filter]);
  const tapeSafeTot = Math.max(1, totalTok);
  const tapeBins = useMemo(() => buildTapeBins(allItems, selected?.id ?? null, tapeSafeTot), [allItems, selected?.id, tapeSafeTot]);
  const hoveredRaw = tapeHover.id != null ? allItems.find((x) => x.id === tapeHover.id) ?? null : null;
  const tapeActive = hoveredRaw ?? selected;
  const tapeActiveCat = tapeActive ? catStyle(palette, tapeActive.cat) : null;
  const tapeOffsetPct = tapeActive && tapeSafeTot > 0 ? Math.round((tapeActive.offsetTok / tapeSafeTot) * 100) : 0;

  const switchFilter = (next: RawFilter) => {
    setFilter(next);
    const visible = allItems.filter((it) => next === "all" || it.slot === next);
    if (selected && visible.some((x) => x.id === selected.id)) return;
    const first = visible[0];
    if (first) setSelectedId(first.id);
  };

  const selectRaw = (item: ContextRawItem, fromNav = false) => {
    if (fromNav && filter !== "all" && filter !== item.slot) {
      setFilter("all");
      tapeHover.clear();
    }
    setSelectedId(item.id);
    setToolTab("all");
    setToolScrollSec("input");
  };

  const stepPart = (delta: number) => {
    const next = allItems[selectedIdx + delta];
    if (next) selectRaw(next, true);
  };

  const tMode: ToolTab = toolView ? toolTab : "all";
  const copyText = getCopyText(toolView, tMode, resolved);
  const copyDisabled = !copyText;
  const copyKey = copyLabelKey(toolView, tMode);
  const copiedKey = copyKey === "action.copy" ? "rawModal.copiedPart" : copyKey === "rawModal.copyInput" ? "rawModal.copiedInput" : copyKey === "rawModal.copyOutput" ? "rawModal.copiedOutput" : copyKey === "rawModal.copyError" ? "rawModal.copiedError" : "rawModal.copiedPart";

  const renderReaderBody = (): ReactNode => {
    if (!selected) {
      return <div className="ctx-raw-empty">{t("rawModal.selectPart")}</div>;
    }
    if (!resolved) {
      return <div className="ctx-raw-empty">{t("rawModal.loading")}</div>;
    }
    const mediaCards = resolved.images?.length ? <MediaCards images={resolved.images} metaColor={palette.textFaintRgb} /> : null;
    if (toolView) {
      const mono = (text: string, danger?: boolean) => (
        <pre className="ctx-raw-mono" data-danger={danger || undefined}>
          {text || t("rawModal.empty")}
        </pre>
      );
      if (tMode === "input") return <div className="ctx-raw-body-inner">{mono(toolView.inp)}</div>;
      if (tMode === "output") {
        return (
          <div className="ctx-raw-body-inner">
            {mono(toolView.out)}
            {mediaCards}
          </div>
        );
      }
      if (tMode === "error" && toolView.err) return <div className="ctx-raw-body-inner">{mono(toolView.err, true)}</div>;
      return (
        <div className="ctx-raw-body-inner">
          <div className="ctx-raw-section-block">
            <ToolSectionLabel label={t("rawModal.section.input")} />
            {mono(toolView.inp)}
          </div>
          <span className="ctx-raw-soft-divider" />
          <div className="ctx-raw-section-block">
            <ToolSectionLabel label={t("rawModal.section.output")} />
            <pre className="ctx-raw-mono ctx-raw-mono-muted">{toolView.out || t("rawModal.empty")}</pre>
          </div>
          {mediaCards}
          {toolView.err && (
            <>
              <span className="ctx-raw-soft-divider" />
              <div className="ctx-raw-section-block">
                <ToolSectionLabel label={t("rawModal.section.error")} danger />
                <pre className="ctx-raw-mono" data-danger="true">
                  {toolView.err}
                </pre>
              </div>
            </>
          )}
        </div>
      );
    }
    const hasText = resolved.text.length > 0;
    return (
      <div className="ctx-raw-body-inner">
        {hasText && <pre className="ctx-raw-mono">{resolved.text}</pre>}
        {!hasText && !mediaCards && <div className="ctx-raw-empty">{t("rawModal.empty")}</div>}
        {mediaCards}
      </div>
    );
  };

  const onReaderScroll = () => {
    if (!toolView || tMode !== "all") return;
    const el = readerRef.current;
    if (!el) return;
    const scrollable = el.scrollHeight - el.clientHeight;
    const fy = scrollable > 0 ? el.scrollTop / scrollable : 0;
    const sec: ToolTab = toolView.err && fy >= Math.max(0.05, toolView.errFrac - 0.04) ? "error" : fy >= Math.max(0.05, toolView.outFrac - 0.04) ? "output" : "input";
    if (sec !== toolScrollSec) setToolScrollSec(sec);
  };

  const filterTab = (id: RawFilter, label: string) => {
    const active = filter === id;
    return (
      <button key={id} type="button" className="ctx-raw-pill" data-active={active || undefined} aria-pressed={active} onClick={() => switchFilter(id)}>
        {label}
      </button>
    );
  };

  const secTab = (id: ToolTab, label: string, tok: number, danger?: boolean) => {
    const active = tMode === id;
    const scrollHere = id !== "all" && tMode === "all" && toolScrollSec === id;
    return (
      <button
        key={id}
        type="button"
        className="ctx-raw-sec-tab"
        data-active={active || undefined}
        data-scroll={scrollHere || undefined}
        data-danger={danger || undefined}
        onClick={() => setToolTab(id === "all" || active ? "all" : id)}
      >
        <span>{label}</span>
        {tok > 0 && <span className="ctx-raw-sec-tok ctx-num">{fmtTok(tok)}</span>}
      </button>
    );
  };

  const hovIdx = tapeHover.id != null ? allItems.findIndex((x) => x.id === tapeHover.id) : -1;
  let hovBinSig = "-1";
  if (hovIdx >= 0) {
    const hits: number[] = [];
    tapeBins.forEach((b, i) => {
      if (hovIdx >= b.start && hovIdx <= b.end) hits.push(i);
    });
    hovBinSig = hits.length ? hits.join(",") : "-2";
  }
  const selBinSet = new Set<number>();
  tapeBins.forEach((b, i) => {
    if (selectedIdx >= b.start && selectedIdx <= b.end) selBinSet.add(i);
  });
  const hovBinSet = new Set<number>();
  tapeBins.forEach((b, i) => {
    if (hovIdx >= b.start && hovIdx <= b.end) hovBinSet.add(i);
  });

  const filterSlots: { id: RawFilter; label: string }[] = [
    { id: "all", label: t("rawModal.filter.all") },
    { id: "system", label: t("category.system") },
    { id: "tools", label: t("rawModal.slot.tools") },
    { id: "messages", label: t("category.messages") },
  ];

  const summaryText = `${t("rawModal.partCount").replace("{count}", String(allItems.length))} · ${snapshot.measured > 0 ? fmtTok(snapshot.measured) : `~${fmtTok(totalTok)}`}`;

  return (
    <Modal open={open} onClose={onClose} title={t("rawModal.title")} hideTitle className="context-raw-modal">
      <div className="ctx-raw-shell">
        <header className="ctx-raw-head">
          <h2 className="ctx-raw-title">{t("rawModal.title")}</h2>
          <button type="button" className="icon-button" aria-label={t("common.close")} onClick={onClose}>
            <IconClose />
          </button>
        </header>
        {allItems.length === 0 ? (
          <div className="ctx-raw-empty ctx-raw-empty-large">{t("rawModal.noParts")}</div>
        ) : (
          <div className="ctx-raw-content">
            <div className="ctx-raw-filterbar">
              <div className="ctx-raw-filters">{filterSlots.map((f) => filterTab(f.id, f.label))}</div>
              <span className="ctx-raw-summary ctx-num">{summaryText}</span>
            </div>
            <div className="ctx-raw-tape-block">
              <div className="ctx-raw-tape-bar">
                <span className="ctx-raw-tape-track" />
                <div className="ctx-raw-tape-segs">
                  {tapeBins.map((bin, i) => {
                    const isSel = selBinSet.has(i);
                    const isHov = hovBinSet.has(i);
                    const prevSlot = i > 0 ? tapeBins[i - 1]!.slot : null;
                    const divider = prevSlot !== null && prevSlot !== bin.slot;
                    const cat = catStyle(palette, bin.rep.cat);
                    const opacity = isSel ? 1 : isHov ? 0.96 : hovIdx >= 0 ? 0.22 : 0.46;
                    const height = isSel ? 12 : isHov ? 10 : 6;
                    return (
                      <span key={`${bin.slot}-${bin.start}`} className="ctx-raw-tape-bin">
                        {divider && <span className="ctx-raw-tape-div" />}
                        <button
                          type="button"
                          className="ctx-raw-tape-seg"
                          style={{ flexGrow: bin.weight, minWidth: isSel ? 3 : 1.5, height, backgroundColor: isSel ? palette.textStrongRgb : cat.dotHex, opacity }}
                          aria-label={itemLabel(bin.rep.item)}
                          title={itemLabel(bin.rep.item)}
                          onPointerEnter={() => tapeHover.enter(bin.rep.id)}
                          onPointerLeave={() => tapeHover.leave(bin.rep.id)}
                          onFocus={() => tapeHover.enter(bin.rep.id)}
                          onBlur={() => tapeHover.leave(bin.rep.id)}
                          onClick={() => selectRaw(bin.rep, true)}
                        />
                      </span>
                    );
                  })}
                </div>
              </div>
              <div className="ctx-raw-tape-readout" data-hov={hovBinSig}>
                {tapeActive ? (
                  <span className="ctx-raw-tape-active">
                    {tapeActiveCat && <span className="ctx-raw-dot" style={{ backgroundColor: tapeActiveCat.dotHex }} />}
                    <span className="ctx-raw-tape-label">{itemLabel(tapeActive.item)}</span>
                    {tapeActive.tokens > 0 && <span className="ctx-raw-tape-tok ctx-num">{fmtTok(tapeActive.tokens)}</span>}
                  </span>
                ) : (
                  <span />
                )}
                <span className="ctx-raw-tape-pct ctx-num" title={tapeActive ? t("rawModal.tape.position").replace("{tokens}", fmtTok(tapeActive.offsetTok)) : undefined}>
                  {tapeActive ? `${tapeOffsetPct}%` : ""}
                </span>
              </div>
            </div>
            <div className="ctx-raw-main">
              <div className="ctx-raw-rail" ref={railRef} role="listbox" aria-label={t("rawModal.title")}>
                {entries.length === 0 ? (
                  <div className="ctx-raw-rail-empty">{t("rawModal.noParts")}</div>
                ) : (
                  entries.map((ent) => {
                    if (ent.kind === "header") {
                      const label = ent.slot === "system" ? t("category.system") : ent.slot === "tools" ? t("rawModal.slot.tools") : t("category.messages");
                      return (
                        <div key={ent.key} className="ctx-raw-rail-hdr" data-first={ent.first || undefined}>
                          <span>
                            {label} <span className="ctx-num">{ent.count}</span>
                          </span>
                          {(ent.tokens ?? 0) > 0 && <span className="ctx-num">{fmtTok(ent.tokens ?? 0)}</span>}
                        </div>
                      );
                    }
                    const it = ent.item!;
                    const isSel = it.id === selected?.id;
                    const isHov = it.id === tapeHover.id;
                    const title = itemLabel(it.item);
                    const cat = catStyle(palette, it.cat);
                    return (
                      <button
                        key={ent.key}
                        type="button"
                        role="option"
                        aria-selected={isSel}
                        data-raw-idx={it.idx}
                        className="ctx-raw-rail-row"
                        data-selected={isSel || undefined}
                        data-hovered={isHov || undefined}
                        title={title}
                        onPointerEnter={() => tapeHover.enter(it.id)}
                        onPointerLeave={() => tapeHover.leave(it.id)}
                        onFocus={() => tapeHover.enter(it.id)}
                        onBlur={() => tapeHover.leave(it.id)}
                        onClick={() => selectRaw(it)}
                      >
                        <span className="ctx-raw-row-dot" style={{ backgroundColor: cat.dotHex, opacity: isSel || isHov ? 1 : 0.52 }} />
                        <span className="ctx-raw-row-title">{title}</span>
                        <span className="ctx-raw-row-tok ctx-num">{it.tokens > 0 ? fmtTok(it.tokens) : "—"}</span>
                      </button>
                    );
                  })
                )}
              </div>
              <div className="ctx-raw-reader">
                {selected && (
                  <>
                    <div className="ctx-raw-reader-head">
                      <div className="ctx-raw-reader-info">
                        <span className="ctx-raw-reader-title-row">
                          <CategoryIcon id={selected.cat} size={13} style={{ color: catStyle(palette, selected.cat).iconHex, flex: "none" }} />
                          <span className="ctx-raw-reader-title">{itemLabel(selected.item)}</span>
                        </span>
                        <span
                          className="ctx-raw-reader-sub ctx-num"
                          title={[
                            (resolved?.text.length ?? 0) > 0 ? t("rawModal.chars").replace("{count}", String(resolved?.text.length ?? 0)) : "",
                            totalTok > 0 ? t("rawModal.offsetTokens").replace("{tokens}", fmtTok(selected.offsetTok)) : "",
                            resolved?.meta ?? "",
                          ]
                            .filter(Boolean)
                            .join(" · ")}
                        >
                          {[selected.wire, selected.tokens > 0 ? t("rawModal.approxTokens").replace("{tokens}", selected.tokens.toLocaleString()) : t("rawModal.requestTime")].filter(Boolean).join(" · ")}
                        </span>
                      </div>
                      <div className="ctx-raw-reader-actions">
                        <button type="button" className="ctx-raw-pill ctx-raw-step" aria-label={t("rawModal.prevPart")} title={t("rawModal.prevPart")} disabled={selectedIdx <= 0} onClick={() => stepPart(-1)}>
                          ‹
                        </button>
                        <button type="button" className="ctx-raw-pill ctx-raw-step" aria-label={t("rawModal.nextPart")} title={t("rawModal.nextPart")} disabled={selectedIdx >= allItems.length - 1} onClick={() => stepPart(1)}>
                          ›
                        </button>
                        <button
                          type="button"
                          className="ctx-raw-pill ctx-raw-copy"
                          disabled={copyDisabled}
                          aria-label={t("action.copy")}
                          onClick={() => {
                            if (!copyText) return;
                            void navigator.clipboard.writeText(copyText).then(() => useApp.getState().toast(t(copiedKey)));
                          }}
                        >
                          <IconCopy />
                          <span>{t("action.copy")}</span>
                        </button>
                      </div>
                    </div>
                    <span className="ctx-raw-divider" />
                  </>
                )}
                {toolView && (
                  <>
                    <div className="ctx-raw-sticky">
                      {secTab("all", t("rawModal.filter.all"), 0)}
                      {secTab("input", t("rawModal.section.input"), toolView.inTok)}
                      {secTab("output", t("rawModal.section.output"), toolView.outTok)}
                      {toolView.err && secTab("error", t("rawModal.section.error"), toolView.errTok, true)}
                    </div>
                    <span className="ctx-raw-divider ctx-raw-divider-soft" />
                  </>
                )}
                <div className="ctx-raw-body" ref={readerRef} onScroll={onReaderScroll}>
                  {renderReaderBody()}
                </div>
              </div>
            </div>
          </div>
        )}
      </div>
    </Modal>
  );
}
