// Shared building blocks for the settings pages: the bordered cards, section
// headings, rows and small formatting helpers every page uses.

import { useEffect, useRef, useState, type ReactNode } from "react";
import { t } from "../../lib/i18n";
import { reducedMotion } from "../../lib/motion";
import { useApp } from "../../stores/app";

export const workspaceId = (): string => useApp.getState().workspace?.id ?? "";

export const useWorkspaceId = (): string => useApp((s) => s.workspace?.id ?? "");

export const wsApi = (suffix: string, wsId?: string): string => `/api/workspaces/${encodeURIComponent(wsId ?? workspaceId())}${suffix}`;

export function Card({ children, role, ariaLabel, className }: { children: ReactNode; role?: string; ariaLabel?: string; className?: string }) {
  return (
    <div className={className ? `settings-card ${className}` : "settings-card"} role={role} aria-label={ariaLabel}>
      {children}
    </div>
  );
}

export function Section({ title, hint, action, children }: { title: string; hint?: string; action?: ReactNode; children: ReactNode }) {
  return (
    <section className="settings-section">
      <div className="settings-section-head">
        <div className="settings-section-head-row">
          <div className="settings-section-head-text">
            <h3>{title}</h3>
            {hint && <p>{hint}</p>}
          </div>
          {action && <div className="settings-section-action">{action}</div>}
        </div>
      </div>
      {children}
    </section>
  );
}

export function Row({ title, hint, children }: { title: string; hint?: string; children: ReactNode }) {
  return (
    <div className="setting">
      <div className="setting-text">
        <div>{title}</div>
        {hint && <div className="setting-hint">{hint}</div>}
      </div>
      <div className="setting-control">{children}</div>
    </div>
  );
}

export function State({ value, error, tone }: { value: string; error?: string; tone?: "success" | "danger" | "warning" | "info" }) {
  const good = /ready|connected|loaded|enabled|saved|active|approved|verified|running|clean|succeeded|done|açık|evet|var/i.test(value);
  const bad = /error|failed|blocked|unavailable|missing|cancelled|interrupted|critical|high|kapalı|hayır/i.test(value) || !!error;
  const resolved = tone ?? (bad ? "danger" : good ? "success" : undefined);
  return (
    <span className="chip" data-tone={resolved} title={error}>
      {value}
    </span>
  );
}

/** Two-step inline confirmation button that auto-disarms after 5s, Escape, or blur. */
export function ConfirmButton({
  label,
  confirmLabel,
  disabled,
  size,
  variant,
  ariaLabel,
  onConfirm,
}: {
  label: string;
  confirmLabel: string;
  disabled?: boolean;
  size?: "sm" | "xs";
  variant?: "ghost" | "primary" | "danger";
  ariaLabel?: string;
  onConfirm(): void | Promise<void>;
}) {
  const [armed, setArmed] = useState(false);
  const timerRef = useRef<number | null>(null);

  const clear = () => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  };

  useEffect(() => clear, []);

  useEffect(() => {
    if (disabled && armed) {
      clear();
      setArmed(false);
    }
  }, [disabled, armed]);

  const arm = () => {
    clear();
    setArmed(true);
    timerRef.current = window.setTimeout(() => {
      setArmed(false);
      timerRef.current = null;
    }, 5000);
  };

  const disarm = () => {
    clear();
    setArmed(false);
  };

  if (!armed) {
    return (
      <button
        type="button"
        className="button"
        data-variant={variant}
        data-size={size}
        aria-label={ariaLabel}
        disabled={disabled}
        onClick={arm}
      >
        {label}
      </button>
    );
  }

  return (
    <span
      className="confirm-group"
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          e.preventDefault();
          e.stopPropagation();
          disarm();
        }
      }}
    >
      <button
        type="button"
        className="button"
        data-variant="danger"
        data-size={size}
        aria-label={ariaLabel ? `${confirmLabel}: ${ariaLabel}` : undefined}
        disabled={disabled}
        onClick={() => {
          disarm();
          void onConfirm();
        }}
      >
        {confirmLabel}
      </button>
      <button type="button" className="button" data-variant="ghost" data-size={size} disabled={disabled} onClick={disarm}>
        {t("common.cancel")}
      </button>
    </span>
  );
}

export function Empty({ children }: { children: ReactNode }) {
  return <p className="settings-empty">{children}</p>;
}

export function Note({ children, tone }: { children: ReactNode; tone?: "danger" | "warning" | "success" }) {
  return (
    <p className="settings-inline-note" data-tone={tone}>
      {children}
    </p>
  );
}

export function Spinner() {
  return <span className="spinner" aria-hidden="true" />;
}

export function formatDateTime(at?: number): string {
  if (!at) return "";
  const ms = at < 1e12 ? at * 1000 : at;
  return new Date(ms).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
}

export function formatNumber(value: number): string {
  return new Intl.NumberFormat().format(Math.round(value || 0));
}

export function formatCost(value: number): string {
  if (!Number.isFinite(value) || value === 0) return "$0.00";
  const sign = value < 0 ? "-" : "";
  const abs = Math.abs(value);
  if (abs < 0.01) return `${sign}$${abs.toFixed(4)}`;
  return `${sign}$${abs.toFixed(2)}`;
}

export function formatBytes(value: number): string {
  if (!Number.isFinite(value) || value <= 0) return "0 B";
  if (value < 1024) return `${value} B`;
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KB`;
  return `${(value / (1024 * 1024)).toFixed(1)} MB`;
}

export function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

/** Brings a freshly opened form into view without motion when reduced. */
export function reveal(element: HTMLElement | null): void {
  if (!element) return;
  element.scrollIntoView({ block: "start", behavior: reducedMotion() ? "auto" : "smooth" });
}
