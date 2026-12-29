// Choosing a model: search across providers, see context size and price, set
// the reasoning effort. A model with effort levels offers them right on its row.

import fuzzysort from "fuzzysort";
import { Popover } from "radix-ui";
import { useEffect, useMemo, useRef, useState, type ReactElement } from "react";
import type { ModelView, ProviderView } from "../../api/types";
import { t } from "../../lib/i18n";
import { IconCheck, IconSearch } from "../../primitives/icons";
import { useApp } from "../../stores/app";
import { ProviderLogo } from "./ProviderLogo";

interface Row {
  provider: ProviderView;
  model: ModelView;
  search: string;
}

function contextLabel(tokens?: number): string {
  if (!tokens) return "";
  return tokens >= 1_000_000 ? `${(tokens / 1_000_000).toFixed(tokens % 1_000_000 ? 1 : 0)}M` : `${Math.round(tokens / 1000)}k`;
}

function priceLabel(m: ModelView): string {
  if (!m.cost_per_1m_in && !m.cost_per_1m_out) return "";
  return `$${m.cost_per_1m_in ?? 0} / $${m.cost_per_1m_out ?? 0}`;
}

function Effort({ model, value, onPick }: { model: ModelView; value: string; onPick(effort: string): void }) {
  const levels = model.reasoning_levels ?? [];
  if (!model.can_reason || levels.length === 0) return null;
  return (
    <div className="effort" role="radiogroup" aria-label={t("models.effort")}>
      <button
        type="button"
        role="radio"
        aria-checked={value === "auto"}
        title={t("models.effortAutoHint")}
        onClick={(e) => {
          e.stopPropagation();
          onPick("auto");
        }}
      >
        {t("models.effortAuto")}
      </button>
      {levels.map((level) => (
        <button
          key={level}
          type="button"
          role="radio"
          aria-checked={level === value}
          onClick={(e) => {
            e.stopPropagation();
            onPick(level);
          }}
        >
          {level}
        </button>
      ))}
    </div>
  );
}

export function ModelPicker({ trigger }: { trigger: ReactElement }) {
  const open = useApp((s) => s.dialog === "models");
  const close = useApp((s) => s.openDialog);
  const catalog = useApp((s) => s.catalog);
  const selectModel = useApp((s) => s.selectModel);
  const openSettings = useApp((s) => s.openSettings);
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState(0);
  const list = useRef<HTMLDivElement>(null);
  const current = catalog?.active ?? catalog?.selected?.large;
  const recent = useApp((s) => s.ui.recentModels);

  useEffect(() => {
    if (!open) return;
    const dismiss = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      event.stopImmediatePropagation();
      close(null);
    };
    window.addEventListener("keydown", dismiss, true);
    return () => window.removeEventListener("keydown", dismiss, true);
  }, [open, close]);

  useEffect(() => {
    if (open) {
      setQuery("");
      setSelected(0);
    }
  }, [open]);

  const rows = useMemo<Row[]>(() => (catalog?.providers ?? []).flatMap((provider) => provider.models.map((model) => ({ provider, model, search: `${model.name} ${model.id} ${provider.name}${model.free ? " free" : ""}` }))), [catalog]);

  const shown = useMemo(() => {
    const q = query.trim();
    if (!q) {
      // The current model and its provider come first.
      const rank = (row: Row) => {
        if (row.provider.id === current?.provider && row.model.id === current?.model) return -2;
        const at = recent.indexOf(`${row.provider.id}:${row.model.id}`);
        return at < 0 ? 100 : at;
      };
      return [...rows].sort((a, b) => rank(a) - rank(b));
    }
    // Deterministic provider/free filters first, fuzzy only as fallback:
    // a provider-name query must surface ALL of that provider's models
    // (incl. :free) — fuzzysort scores the shared provider suffix low and
    // a cap/threshold silently drops most of the provider. "free" matches
    // every free model via the search text above.
    const needle = q.toLocaleLowerCase();
    const byProvider = rows.filter((r) => r.provider.name.toLocaleLowerCase().includes(needle) || r.provider.id.toLocaleLowerCase().includes(needle));
    if (byProvider.length > 0) return byProvider;
    if (needle === "free") {
      const freeRows = rows.filter((r) => r.model.free);
      if (freeRows.length > 0) return freeRows;
    }
    return fuzzysort.go(q, rows, { key: "search", threshold: 0.2 }).map((hit) => hit.obj);
  }, [rows, query, current?.provider, current?.model, recent]);

  // Start on the current model; typing starts over at the best match.
  useEffect(() => {
    if (!open) return;
    const at = query.trim() ? 0 : shown.findIndex((r) => r.provider.id === current?.provider && r.model.id === current?.model);
    setSelected(Math.max(0, at));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query, open]);
  useEffect(() => {
    list.current?.querySelector('[data-selected="true"]')?.scrollIntoView({ block: "nearest" });
  }, [selected]);

  const pick = (row: Row | undefined, effort?: string) => {
    if (!row) return;
    const isSame = row.provider.id === current?.provider && row.model.id === current?.model;
    const fallbackLevel = current?.reasoning_effort === "auto" ? "auto" : row.model.default_reasoning_effort;
    const level = effort ?? (isSame ? current?.reasoning_effort : fallbackLevel);
    close(null);
    void selectModel(row.provider.id, row.model.id, { effort: row.model.reasoning_levels?.length ? level : undefined, think: row.model.can_reason && !row.model.reasoning_levels?.length ? current?.think : undefined });
  };

  let lastProvider = "";

  return (
    <Popover.Root open={open} onOpenChange={(value) => close(value ? "models" : null)}>
    <Popover.Trigger asChild>{trigger}</Popover.Trigger>
    <Popover.Portal><Popover.Content className="palette model-menu composer-menu" side="top" align="end" sideOffset={12} collisionPadding={{ top: 48, bottom: 12, left: 12, right: 12 }} aria-label={t("composer.model")}>
      <label className="palette-input">
        <IconSearch />
        <input
          autoFocus
          value={query}
          placeholder={t("models.search")}
          aria-label={t("models.search")}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "ArrowDown" || e.key === "ArrowUp") {
              e.preventDefault();
              const step = e.key === "ArrowDown" ? 1 : -1;
              if (shown.length) setSelected((selected + step + shown.length) % shown.length);
            } else if ((e.key === "ArrowLeft" || e.key === "ArrowRight") && !e.shiftKey) {
              const row = shown[selected];
              const levels = row?.model.reasoning_levels ?? [];
              if (row && row.model.can_reason && levels.length > 0 && row.provider.id === current?.provider && row.model.id === current?.model) {
                e.preventDefault();
                const all = ["auto", ...levels];
                const cur = current?.reasoning_effort || row.model.default_reasoning_effort || "auto";
                const idx = Math.max(0, all.indexOf(cur));
                const next = all[(idx + (e.key === "ArrowRight" ? 1 : -1) + all.length) % all.length]!;
                void selectModel(row.provider.id, row.model.id, { effort: next });
              }
            } else if (e.key === "Enter") {
              e.preventDefault();
              pick(shown[selected]);
            }
          }}
        />
      </label>
      <div className="palette-list" role="listbox" ref={list}>
        {shown.map((row, i) => {
          const heading = query && row.provider.id !== lastProvider ? row.provider.name : "";
          lastProvider = row.provider.id;
          const isCurrent = row.provider.id === current?.provider && row.model.id === current?.model;
          return (
            <div key={`${row.provider.id}:${row.model.id}`}>
              {heading && (
                <div className="palette-group model-group">
                  <ProviderLogo id={row.provider.id} size={14} />
                  {heading}
                </div>
              )}
              <div
                role="option"
                aria-selected={i === selected}
                data-selected={i === selected}
                className="palette-row model-row"
                title={[row.provider.name, contextLabel(row.model.context_window), priceLabel(row.model)].filter(Boolean).join(" · ")}
                onMouseMove={() => setSelected(i)}
                onClick={() => pick(row)}
              >
                <ProviderLogo id={row.provider.id} size={14} />
                <span className="palette-title">{row.model.name}</span>
                {isCurrent && <Effort model={row.model} value={current?.reasoning_effort || row.model.default_reasoning_effort || ""} onPick={(e) => pick(row, e)} />}
                <span className="palette-hint model-facts" title={[contextLabel(row.model.context_window), priceLabel(row.model)].filter(Boolean).join(" · ")}>
                  {row.model.supports_images && <span>{t("models.images")}</span>}
                  {contextLabel(row.model.context_window) && <span>{contextLabel(row.model.context_window)}</span>}
                  {priceLabel(row.model) && <span>{priceLabel(row.model)}</span>}
                </span>
                {isCurrent && <IconCheck />}
              </div>
            </div>
          );
        })}
        {shown.length === 0 && <div className="palette-empty">{rows.length === 0 ? t("models.none") : t("palette.empty")}</div>}
      </div>
      <div className="palette-foot">
        <button type="button" className="link-button" onClick={() => openSettings("models")}>
          {t("compose.addModels")}
        </button>
      </div>
    </Popover.Content></Popover.Portal>
    </Popover.Root>
  );
}
