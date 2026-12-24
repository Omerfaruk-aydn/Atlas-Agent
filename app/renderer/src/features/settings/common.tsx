// Shared building blocks for the settings pages: the bordered cards, section
// headings, rows and small formatting helpers every page uses.

import type { ReactNode } from "react";
import { reducedMotion } from "../../lib/motion";
import { useApp } from "../../stores/app";

export const workspaceId = (): string => useApp.getState().workspace?.id ?? "";

export const wsApi = (suffix: string): string => `/api/workspaces/${encodeURIComponent(workspaceId())}${suffix}`;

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

export function State({ value, error }: { value: string; error?: string }) {
  const good = /ready|connected|loaded|enabled|saved|active|approved|verified|running/i.test(value);
  const bad = /error|failed|blocked|unavailable|missing/i.test(value) || !!error;
  return (
    <span className="chip" data-tone={bad ? "danger" : good ? "success" : undefined} title={error}>
      {value}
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
  if (!value) return "$0.00";
  if (value < 0.01) return `$${value.toFixed(4)}`;
  return `$${value.toFixed(2)}`;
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
