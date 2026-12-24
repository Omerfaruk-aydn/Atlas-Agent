// The small pieces both work panels share: the filter field, the source
// picker, the Open-in split button, the icon segmented control, the counts,
// the tooltip, and the centred messages a panel shows when it has no rows.

import { DropdownMenu, Tooltip as RadixTooltip } from "radix-ui";
import { useRef, type ReactElement, type ReactNode } from "react";
import { t } from "../../../lib/i18n";
import type { ReviewSource } from "../../../lib/changes";
import { IconClose } from "../../../primitives/icons";
import { useApp } from "../../../stores/app";
import {
  IconCheckSmall,
  IconChevronSmall,
  IconCopyStroke,
  IconFolderColor,
  IconOpenExternal,
  IconSearchSmall,
} from "./icons";

export function WorkTip({ label, children, side = "bottom" }: { label: string; children: ReactElement; side?: "top" | "bottom" | "left" | "right" }) {
  return (
    <RadixTooltip.Root>
      <RadixTooltip.Trigger asChild>{children}</RadixTooltip.Trigger>
      <RadixTooltip.Portal>
        <RadixTooltip.Content className="rw-tip" side={side} sideOffset={6} collisionPadding={8}>
          {label}
        </RadixTooltip.Content>
      </RadixTooltip.Portal>
    </RadixTooltip.Root>
  );
}

export function FileCounts({ additions, removals }: { additions: number; removals: number }) {
  if (additions + removals === 0) return null;
  return (
    <span className="rw-counts">
      <span className="add">+{additions}</span>
      <span className="del">-{removals}</span>
    </span>
  );
}

export function FilterField({
  value,
  onChange,
  onSubmit,
  placeholder,
}: {
  value: string;
  onChange(value: string): void;
  onSubmit?(): void;
  placeholder: string;
}) {
  const ref = useRef<HTMLInputElement>(null);
  return (
    <label className="rw-filter">
      <IconSearchSmall />
      <input
        ref={ref}
        value={value}
        placeholder={placeholder}
        aria-label={placeholder}
        spellCheck={false}
        autoComplete="off"
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            onSubmit?.();
          } else if (e.key === "Escape" && value) {
            e.stopPropagation();
            onChange("");
          }
        }}
      />
      {value !== "" && (
        <button
          type="button"
          className="rw-filter-clear"
          aria-label={t("rv.filterClear")}
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => {
            onChange("");
            ref.current?.focus();
          }}
        >
          <IconClose />
        </button>
      )}
    </label>
  );
}

const SOURCES: ReviewSource[] = ["turn", "git"];

export function SourcePicker({ value, onChange }: { value: ReviewSource; onChange(value: ReviewSource): void }) {
  const current = value === "git" ? t("rv.source.git") : t("rv.source.turn");
  return (
    <DropdownMenu.Root modal={false}>
      <DropdownMenu.Trigger asChild>
        <button type="button" className="rw-source" aria-label={`${current}, ${t("rv.source.change")}`}>
          <span className="rw-source-label">{current}</span>
          <IconChevronSmall className="rw-source-chev" />
        </button>
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content className="rw-menu" align="start" side="bottom" sideOffset={4} collisionPadding={8}>
          <DropdownMenu.RadioGroup value={value} onValueChange={(next) => onChange(next as ReviewSource)}>
            {SOURCES.map((source) => (
              <DropdownMenu.RadioItem key={source} value={source} className="rw-menu-item">
                <span>{source === "git" ? t("rv.source.git") : t("rv.source.turn")}</span>
                <DropdownMenu.ItemIndicator className="rw-menu-check">
                  <IconCheckSmall />
                </DropdownMenu.ItemIndicator>
              </DropdownMenu.RadioItem>
            ))}
          </DropdownMenu.RadioGroup>
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}

/** Opens a path (or the project root) in the file manager; its chevron offers Copy path too. */
export function OpenInButton({ path }: { path?: string }) {
  const workspace = useApp((s) => s.workspace);
  const toast = useApp((s) => s.toast);
  const absolute = () => {
    const root = (workspace?.path ?? "").replace(/[\\/]+$/, "");
    if (!path) return workspace?.path ?? "";
    return `${root}/${path.replaceAll("\\", "/")}`.replaceAll("/", "\\");
  };
  const run = () => {
    if (workspace) void window.atlas?.reveal(absolute());
  };
  const copy = () => {
    const root = (workspace?.path ?? "").replace(/[\\/]+$/, "");
    const target = path ? `${root}\\${path.replaceAll("/", "\\")}` : (workspace?.path ?? "");
    void navigator.clipboard?.writeText(target).then(() => toast(t("panel.copied")));
  };
  return (
    <div className="rw-openin">
      <WorkTip label={t("rv.openIn.explorer")}>
        <button type="button" className="rw-openin-run" aria-label={t("rv.openIn.explorer")} onClick={run}>
          <IconFolderColor />
        </button>
      </WorkTip>
      <DropdownMenu.Root modal={false}>
        <DropdownMenu.Trigger asChild>
          <button type="button" className="rw-openin-menu" aria-label={t("rv.openIn.more")}>
            <IconChevronSmall />
          </button>
        </DropdownMenu.Trigger>
        <DropdownMenu.Portal>
          <DropdownMenu.Content className="rw-menu" side="bottom" align="end" sideOffset={4} collisionPadding={8}>
            <DropdownMenu.Item className="rw-menu-item" onSelect={run}>
              <IconOpenExternal />
              <span>{t("rv.openIn.explorer")}</span>
            </DropdownMenu.Item>
            <DropdownMenu.Item className="rw-menu-item" onSelect={copy}>
              <IconCopyStroke />
              <span>{t("rv.openIn.copyPath")}</span>
            </DropdownMenu.Item>
          </DropdownMenu.Content>
        </DropdownMenu.Portal>
      </DropdownMenu.Root>
    </div>
  );
}

export interface SegmentOption<T extends string> {
  id: T;
  label: string;
  icon: ReactNode;
}

export function IconSegments<T extends string>({ value, options, onChange }: { value: T; options: SegmentOption<T>[]; onChange(value: T): void }) {
  return (
    <div className="rw-seg" role="group">
      {options.map((option) => (
        <WorkTip key={option.id} label={option.label}>
          <button
            type="button"
            className="rw-seg-btn"
            aria-pressed={value === option.id}
            aria-label={option.label}
            onClick={() => onChange(option.id)}
          >
            {option.icon}
          </button>
        </WorkTip>
      ))}
    </div>
  );
}

/** A centred state of a work panel: an icon, a title, a line of help and optional actions. */
export function ReviewMessage({
  icon,
  title,
  description,
  wide,
  top,
  children,
}: {
  icon: ReactNode;
  title: string;
  description?: string;
  wide?: boolean;
  top?: boolean;
  children?: ReactNode;
}) {
  return (
    <div className={`rw-empty${top ? " rw-empty-top" : ""}`} role="status">
      {icon}
      <strong className="rw-empty-title">{title}</strong>
      {description && <span className="rw-empty-text" style={wide ? { maxWidth: 360 } : undefined}>{description}</span>}
      {children}
    </div>
  );
}

export function SidebarMessage({ text, status }: { text: string; status?: boolean }) {
  return (
    <div className="rw-side-message" role={status ? "status" : undefined}>
      {text}
    </div>
  );
}
