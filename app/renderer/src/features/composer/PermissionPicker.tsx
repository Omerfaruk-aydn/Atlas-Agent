// The permission mode picker in the composer footer: a quiet monochrome trigger
// matching the branch and environment pickers, opening a compact popover with
// a gliding row highlight and subtle danger accent on Full access only.

import { Popover } from "radix-ui";
import { useEffect, useRef, useState, type ComponentType, type SVGProps } from "react";
import type { PermissionMode } from "../../api/types";
import { t, type Key } from "../../lib/i18n";
import { useKeys } from "../../lib/shortcuts";
import { IconAlert, IconCheck, IconChevronDown, IconPencil, IconPlan, IconShield } from "../../primitives/icons";
import { Kbd } from "../../primitives/ui";
import { useApp } from "../../stores/app";

type IconType = ComponentType<SVGProps<SVGSVGElement>>;

interface ModeSpec {
  id: PermissionMode;
  label: Key;
  hint: Key;
  icon: IconType;
}

const MODES: ModeSpec[] = [
  { id: "manual", label: "mode.manual", hint: "mode.manual.hint", icon: IconShield },
  { id: "auto_accept_edits", label: "mode.autoEdits", hint: "mode.autoEdits.hint", icon: IconPencil },
  { id: "plan", label: "mode.plan", hint: "mode.plan.hint", icon: IconPlan },
  { id: "bypass", label: "mode.bypass", hint: "mode.bypass.hint", icon: IconAlert },
];

const byId = new Map(MODES.map((m) => [m.id, m]));

export function PermissionPicker() {
  const mode = useApp((s) => s.settings?.permission_mode ?? "manual");
  const setMode = useApp((s) => s.setPermissionMode);
  const keys = useKeys("mode");
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);
  const list = useRef<HTMLDivElement>(null);
  const [glide, setGlide] = useState({ top: 0, height: 0, on: false });
  const current = byId.get(mode) ?? MODES[0]!;
  const CurrentIcon = current.icon;
  const danger = mode === "bypass";

  useEffect(() => {
    if (open) setActive(Math.max(0, MODES.findIndex((m) => m.id === mode)));
  }, [open, mode]);

  useEffect(() => {
    if (!open) {
      setGlide((g) => (g.on ? { ...g, on: false } : g));
      return;
    }
    const id = requestAnimationFrame(() => {
      const row = list.current?.querySelector<HTMLElement>(`[data-index="${active}"]`);
      if (row) setGlide({ top: row.offsetTop, height: row.offsetHeight, on: true });
    });
    return () => cancelAnimationFrame(id);
  }, [open, active]);

  const choose = (m: ModeSpec) => {
    void setMode(m.id);
    setOpen(false);
  };

  const onKey = (e: React.KeyboardEvent) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setActive((i) => (i + 1) % MODES.length);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActive((i) => (i - 1 + MODES.length) % MODES.length);
    } else if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      choose(MODES[active]!);
    }
  };

  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger asChild>
        <button
          type="button"
          className="composer-meta-project perm-trigger"
          data-danger={danger || undefined}
          data-open={open || undefined}
          title={t("mode.title")}
          aria-label={`${t("mode.title")}: ${t(current.label)}`}
        >
          <CurrentIcon />
          <span>{t(current.label)}</span>
          <IconChevronDown className="perm-chev" />
        </button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content className="pop perm-pop" side="top" align="start" sideOffset={8} collisionPadding={8} onKeyDown={onKey}>
          <div className="perm-head">
            <span>{t("mode.title")}</span>
            {keys && <Kbd keys={keys} />}
          </div>
          <div
            className="perm-list"
            ref={list}
            role="listbox"
            aria-label={t("mode.title")}
            onMouseLeave={() => setActive(Math.max(0, MODES.findIndex((m) => m.id === mode)))}
          >
            <span
              className="perm-highlight"
              aria-hidden="true"
              data-on={glide.on || undefined}
              style={{ transform: `translateY(${glide.top}px)`, blockSize: glide.height }}
            />
            {MODES.map((m, i) => {
              const Icon = m.icon;
              const selected = m.id === mode;
              const isDanger = m.id === "bypass";
              return (
                <div key={m.id}>
                  {isDanger && <div className="perm-sep" aria-hidden="true" />}
                  <button
                    type="button"
                    role="option"
                    aria-selected={selected}
                    className="perm-row"
                    data-index={i}
                    data-danger={isDanger || undefined}
                    data-selected={selected || undefined}
                    onMouseEnter={() => setActive(i)}
                    onFocus={() => setActive(i)}
                    onClick={() => choose(m)}
                  >
                    <Icon className="perm-ico" />
                    <span className="perm-text">
                      <span className="perm-name">{t(m.label)}</span>
                      <span className="perm-hint">{t(m.hint)}</span>
                    </span>
                    {selected && <IconCheck className="perm-check" />}
                  </button>
                </div>
              );
            })}
          </div>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
