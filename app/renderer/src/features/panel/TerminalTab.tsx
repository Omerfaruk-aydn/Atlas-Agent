// A terminal tab: a real shell in the project folder, drawn by xterm.

import { useEffect, useLayoutEffect, useRef, useSyncExternalStore } from "react";
import { t } from "../../lib/i18n";
import type { PanelTab } from "../../lib/panel";
import { useBrowserUI } from "../../stores/browserui";
import { usePanel } from "../../stores/panel";
import { useApp } from "../../stores/app";
import { flushRestore, hideTerminal, startShell, terminalFor, termTheme } from "./terminals";

export function TerminalTab({ tab, active }: { tab: PanelTab; active: boolean }) {
  const host = useRef<HTMLDivElement>(null);
  const entry = terminalFor(tab.id);
  const term = entry.term;
  const scheme = useApp((s) => s.scheme);
  useSyncExternalStore(
    (fn) => {
      entry.subscribers.add(fn);
      return () => entry.subscribers.delete(fn);
    },
    () => `${entry.status}:${entry.detail}`,
  );

  // The xterm instance is moved into this tab's box, and fitted to it.
  useLayoutEffect(() => {
    const el = host.current;
    if (!el) return;
    const { term: live, fit } = entry;
    if (live && fit) {
      if (!entry.opened) {
        live.open(el);
        entry.opened = true;
        flushRestore(entry);
      } else if (live.element && live.element.parentElement !== el) {
        el.appendChild(live.element);
      }
    }
    let frame = 0;
    const refit = () => {
      frame = 0;
      if (el.clientWidth > 0 && el.clientHeight > 0) fit?.fit();
    };
    // Not while the panel is moving or being dragged: one refit when it has settled.
    const busy = () => useBrowserUI.getState().moving || document.documentElement.dataset.resizing !== undefined;
    const settled = () => {
      if (!frame) frame = requestAnimationFrame(refit);
    };
    window.addEventListener("atlas:panel-settled", settled);
    const stop = useBrowserUI.subscribe((state, before) => {
      if (before.moving && !state.moving) settled();
    });
    refit();
    if (!entry.started) {
      entry.started = true;
      // The tab is named after the shell it runs, as the reference does.
      void startShell(entry).then(() => entry.status === "running" && usePanel.getState().setTabTitle(tab.id, entry.detail));
    }
    const observer = new ResizeObserver(() => {
      if (!busy() && !frame) frame = requestAnimationFrame(refit);
    });
    observer.observe(el);
    return () => {
      window.removeEventListener("atlas:panel-settled", settled);
      stop();
      observer.disconnect();
      if (frame) cancelAnimationFrame(frame);
    };
  }, [entry]);

  useEffect(() => {
    if (active) entry.term?.focus();
  }, [active, entry]);

  useEffect(() => {
    if (entry.term) entry.term.options.theme = termTheme();
  }, [entry, scheme]);

  // Leaving the tab lets its xterm hibernate after a grace period; the shell
  // keeps running in the main process.
  useEffect(() => {
    return () => hideTerminal(tab.id);
  }, [tab.id]);

  return (
    <div className="terminal-tab" onMouseDown={() => term?.focus()}>
      <div className="terminal-host" ref={host} />
      {entry.status === "failed" && (
        <div className="terminal-note" role="alert">
          <span>
            {t("panel.terminalFailed")}
            {entry.detail ? `: ${entry.detail}` : ""}
          </span>
        </div>
      )}
      {entry.status === "exited" && (
        <div className="terminal-note" role="status">
          <span>
            {t("panel.terminalExited")} {entry.detail}
          </span>
          <button
            type="button"
            className="button"
            onClick={() => {
              term?.reset();
              void startShell(entry).then(() => entry.status === "running" && usePanel.getState().setTabTitle(tab.id, entry.detail));
            }}
          >
            {t("panel.terminalRestart")}
          </button>
        </div>
      )}
    </div>
  );
}
