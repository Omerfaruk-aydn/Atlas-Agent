import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { http } from "../../../api/http";
import type { ChatImportResult, ChatImportSource, ChatImportSummary } from "../../../api/types";
import { t, type Key } from "../../../lib/i18n";
import { IconCheck, IconDownload, IconImport, IconSearch } from "../../../primitives/icons";
import { useApp } from "../../../stores/app";
import { Card, Empty, Note, Section, State, errorText, formatDateTime, useWorkspaceId, wsApi } from "../common";

const SOURCE_DESC: Record<string, Key> = {
  "claude-code": "import.source.claudeCode",
  codex: "import.source.codex",
  gemini: "import.source.gemini",
  "claude-export": "import.source.claudeExport",
  "chatgpt-export": "import.source.chatgptExport",
  "atlas-export": "import.source.atlasExport",
};

const SOURCE_ICON: Record<string, string> = {
  "claude-code": "CC",
  codex: "CX",
  gemini: "GM",
  "claude-export": "CL",
  "chatgpt-export": "GPT",
  "atlas-export": "AT",
};

function sourceDescription(source: ChatImportSource): string {
  const key = SOURCE_DESC[source.id];
  return key ? t(key) : source.description;
}

export function ImportPage() {
  const wsId = useWorkspaceId();
  const toast = useApp((s) => s.toast);
  const [sources, setSources] = useState<ChatImportSource[] | null>(null);
  const [sourceError, setSourceError] = useState("");
  const [active, setActive] = useState("");
  const [conversations, setConversations] = useState<ChatImportSummary[] | null>(null);
  const [listError, setListError] = useState("");
  const [loadingList, setLoadingList] = useState(false);
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState<Set<string>>(() => new Set());
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<ChatImportResult | null>(null);
  const [resultError, setResultError] = useState("");
  const listReqRef = useRef(0);

  const loadSources = useCallback(async (isCancelled?: () => boolean) => {
    if (!wsId) return;
    setSourceError("");
    try {
      const list = await http.get<ChatImportSource[]>(wsApi("/import/sources", wsId));
      if (!isCancelled?.()) setSources(list ?? []);
    } catch (err) {
      if (!isCancelled?.()) setSourceError(errorText(err));
    }
  }, [wsId]);

  useEffect(() => {
    let cancelled = false;
    void loadSources(() => cancelled);
    return () => {
      cancelled = true;
    };
  }, [loadSources]);

  const loadConversations = useCallback(async (sourceId: string) => {
    if (!wsId) return;
    const reqId = ++listReqRef.current;
    setActive(sourceId);
    setConversations(null);
    setSelected(new Set());
    setListError("");
    setQuery("");
    setLoadingList(true);
    try {
      const list = await http.get<ChatImportSummary[]>(wsApi(`/import/conversations?source=${encodeURIComponent(sourceId)}`, wsId));
      if (reqId === listReqRef.current) setConversations(list ?? []);
    } catch (err) {
      if (reqId === listReqRef.current) setListError(errorText(err));
    } finally {
      if (reqId === listReqRef.current) setLoadingList(false);
    }
  }, [wsId]);

  const filtered = useMemo(() => {
    const q = query.trim().toLocaleLowerCase();
    const list = conversations ?? [];
    if (!q) return list;
    return list.filter((item) => `${item.title} ${item.project ?? ""} ${item.cwd ?? ""} ${item.preview ?? ""}`.toLocaleLowerCase().includes(q));
  }, [conversations, query]);

  const toggle = (id: string) => {
    setSelected((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const toggleAll = () => {
    setSelected((current) => {
      if (filtered.length > 0 && filtered.every((item) => current.has(item.id))) return new Set();
      return new Set(filtered.map((item) => item.id));
    });
  };

  const importSelected = async () => {
    if (!active || selected.size === 0 || !wsId) return;
    setBusy(true);
    setResultError("");
    try {
      const next = await http.post<ChatImportResult>(wsApi("/import", wsId), { source: active, ids: [...selected] });
      const imported = next.imported ?? [];
      setResult(next);
      setSelected(new Set());
      void loadSources();
      if (imported.length > 0) toast(t("import.doneToast").replace("{count}", String(imported.length)));
    } catch (err) {
      setResultError(errorText(err));
      toast(errorText(err), "danger");
    } finally {
      setBusy(false);
    }
  };

  const importFile = async () => {
    if (!wsId) return;
    setBusy(true);
    setResultError("");
    try {
      const picked = await window.atlas?.pickFile({ title: t("import.chooseFile"), extensions: ["json", "jsonl"] });
      if (!picked) return;
      if ("error" in picked) {
        const message = picked.error === "too-big" ? t("import.tooBig") : picked.error === "unreadable" ? t("import.unreadable") : picked.error;
        setResultError(message);
        toast(message, "danger");
        return;
      }
      const next = await http.post<ChatImportResult>(wsApi("/import/upload", wsId), { filename: picked.name, content: picked.content });
      const imported = next.imported ?? [];
      setResult(next);
      if (imported.length > 0) toast(t("import.doneToast").replace("{count}", String(imported.length)));
      else if (next.errors?.length) toast(next.errors[0]!.error, "danger");
    } catch (err) {
      setResultError(errorText(err));
      toast(errorText(err), "danger");
    } finally {
      setBusy(false);
    }
  };

  const openSession = async (id: string) => {
    const app = useApp.getState();
    try {
      await app.selectSession(id);
      app.openDialog(null);
    } catch (err) {
      toast(errorText(err), "danger");
    }
  };

  const localSources = (sources ?? []).filter((src) => src.kind === "local");
  const fileSources = (sources ?? []).filter((src) => src.kind === "file");
  const activeSource = (sources ?? []).find((src) => src.id === active);

  return (
    <>
      <Section title={t("import.sectionLocal")} hint={t("import.sectionLocalHint")}>
        {sourceError ? (
          <Note tone="danger">{sourceError}</Note>
        ) : sources === null ? (
          <Empty>{t("settings.loading")}</Empty>
        ) : localSources.length === 0 ? (
          <Empty>{t("import.empty")}</Empty>
        ) : (
          <Card>
            {localSources.map((source) => {
              const isActive = active === source.id;
              return (
                <button
                  key={source.id}
                  type="button"
                  className="import-source"
                  data-active={isActive || undefined}
                  disabled={!source.available || source.conversations === 0}
                  onClick={() => void loadConversations(source.id)}
                >
                  <span className="import-source-mark" aria-hidden="true">
                    {SOURCE_ICON[source.id] ?? source.name.slice(0, 2)}
                  </span>
                  <span className="import-source-text">
                    <span className="import-source-name">{source.name}</span>
                    <span className="setting-hint">{sourceDescription(source)}</span>
                  </span>
                  <State
                    value={source.available ? (source.conversations > 0 ? `${source.conversations} ${t("import.chats")}` : t("import.notFound")) : "unavailable"}
                    tone={source.available ? (source.conversations > 0 ? "success" : undefined) : "danger"}
                    error={source.error}
                  />
                </button>
              );
            })}
          </Card>
        )}
      </Section>

      {active && activeSource && (
        <Section
          title={t("import.sectionPick").replace("{source}", activeSource.name)}
          hint={conversations ? t("import.sectionPickHint").replace("{count}", String(conversations.length)) : undefined}
          action={
            conversations && conversations.length > 0 ? (
              <button type="button" className="button" onClick={toggleAll}>
                {filtered.length > 0 && filtered.every((item) => selected.has(item.id)) ? t("import.clearAll") : t("import.selectAll")}
              </button>
            ) : undefined
          }
        >
          {loadingList ? (
            <Empty>{t("settings.loading")}</Empty>
          ) : listError ? (
            <Note tone="danger">{listError}</Note>
          ) : conversations && conversations.length === 0 ? (
            <Empty>{t("import.empty")}</Empty>
          ) : (
            <>
              <label className="search search-boxed settings-list-search">
                <IconSearch />
                <input value={query} placeholder={t("import.search")} aria-label={t("import.search")} onChange={(e) => setQuery(e.target.value)} />
              </label>
              <div className="import-list" role="listbox" aria-multiselectable="true" aria-label={t("import.sectionPick").replace("{source}", activeSource.name)}>
                {filtered.length === 0 ? (
                  <Empty>{t("import.noMatch")}</Empty>
                ) : (
                  filtered.map((item) => {
                    const checked = selected.has(item.id);
                    return (
                      <button key={item.id} type="button" role="option" aria-selected={checked} className="import-chat" data-selected={checked || undefined} onClick={() => toggle(item.id)}>
                        <span className="import-check">{checked && <IconCheck />}</span>
                        <span className="import-chat-text">
                          <span className="import-chat-title">{item.title}</span>
                          {item.preview && <span className="setting-hint import-chat-preview">{item.preview}</span>}
                          <span className="import-chat-meta">
                            {item.project && <span>{item.project}</span>}
                            <span>{item.message_count} {t("import.messages")}</span>
                            {(item.updated_at ?? item.created_at) ? <span>{formatDateTime(item.updated_at ?? item.created_at)}</span> : null}
                          </span>
                        </span>
                      </button>
                    );
                  })
                )}
              </div>
              <div className="settings-actions settings-actions-split">
                <span className="setting-hint">{t("import.selectedCount").replace("{count}", String(selected.size))}</span>
                <button type="button" className="button" data-variant="primary" disabled={busy || selected.size === 0} onClick={() => void importSelected()}>
                  <IconImport />
                  {busy ? t("import.importing") : t("import.action").replace("{count}", String(selected.size))}
                </button>
              </div>
            </>
          )}
        </Section>
      )}

      <Section title={t("import.sectionFiles")} hint={t("import.sectionFilesHint")}>
        <Card>
          {fileSources.map((source) => (
            <div key={source.id} className="import-source import-source-static">
              <span className="import-source-mark" aria-hidden="true">
                {SOURCE_ICON[source.id] ?? source.name.slice(0, 2)}
              </span>
              <span className="import-source-text">
                <span className="import-source-name">{source.name}</span>
                <span className="setting-hint">{sourceDescription(source)}</span>
              </span>
              <button type="button" className="button" disabled={busy} onClick={() => void importFile()}>
                <IconDownload />
                {t("import.chooseFile")}
              </button>
            </div>
          ))}
        </Card>
        <Note>{t("import.privacyNote")}</Note>
      </Section>

      {resultError && <Note tone="danger">{resultError}</Note>}

      {result && ((result.imported ?? []).length > 0 || (result.errors?.length ?? 0) > 0) && (
        <Section title={t("import.resultTitle")} hint={t("import.resultHint")}>
          <Card>
            {(result.imported ?? []).map((item) => (
              <div key={item.id} className="status-row">
                <span>{item.title}</span>
                <span className="setting-hint">{item.messages} {t("import.messages")}</span>
                <button type="button" className="button" onClick={() => void openSession(item.id)}>
                  {t("import.open")}
                </button>
              </div>
            ))}
            {(result.errors ?? []).map((failure, index) => (
              <div key={`${failure.source_id ?? "err"}:${index}`} className="status-row status-row-top">
                <span>{failure.title ?? t("import.errorRow")}</span>
                <span className="setting-hint import-error-text">{failure.error}</span>
              </div>
            ))}
          </Card>
        </Section>
      )}
    </>
  );
}
