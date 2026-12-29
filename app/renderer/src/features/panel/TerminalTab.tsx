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

  const sendToChat = () => {
    const live = entry.term;
    if (!live) return;
    let text = live.getSelection().trim();
    if (!text) {
      const buf = live.buffer.active;
      const lines: string[] = [];
      const start = Math.max(0, buf.length - 80);
      for (let i = start; i < buf.length; i++) {
        lines.push(buf.getLine(i)?.translateToString(true) ?? "");
      }
      while (lines.length > 0 && !lines[lines.length - 1]!.trim()) lines.pop();
      text = lines.slice(-40).join("\n").trim();
    }
    if (!text) {
      useApp.getState().toast(t("terminal.emptyOutput"), "danger");
      return;
    }
    const clipped = text.length > 3500 ? text.slice(-3500) : text;
    useApp.getState().insertInComposer(`\`\`\`terminal\n${clipped}\n\`\`\`\n`);
    useApp.getState().toast(t("terminal.sentToChat"));
  };

  return (
    <div className="terminal-tab" onMouseDown={() => term?.focus()}>
      <button
        type="button"
        className="terminal-ask-btn"
        title={t("terminal.sendToChat")}
        onMouseDown={(e) => e.stopPropagation()}
        onClick={sendToChat}
      >
        {t("terminal.sendToChat")}
      </button>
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
