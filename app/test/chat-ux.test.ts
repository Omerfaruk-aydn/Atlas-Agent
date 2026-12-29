// Unit tests for OpenCode/Codex-grade chat UI/UX helpers and stores.

import { describe, expect, test, vi, beforeEach } from "vitest";
import type { Message } from "../renderer/src/api/types";

function makeMemoryStorage() {
  const data = new Map<string, string>();
  return {
    getItem: (key: string) => data.get(key) ?? null,
    setItem: (key: string, value: string) => {
      data.set(key, value);
    },
    removeItem: (key: string) => {
      data.delete(key);
    },
    clear: () => {
      data.clear();
    },
  };
}

const memLocal = makeMemoryStorage();
const memSession = makeMemoryStorage();

vi.stubGlobal("window", { __atlasBoot: { ui: { lang: "en" } } });
vi.stubGlobal("document", { documentElement: { dataset: {}, lang: "" } });
vi.stubGlobal("navigator", { language: "en" });
vi.stubGlobal("location", { search: "" });
vi.stubGlobal("localStorage", memLocal);
vi.stubGlobal("sessionStorage", memSession);

const { useDiffComments, formatDiffCommentsPrompt } = await import("../renderer/src/stores/diffComments");
const { useSessionTabs } = await import("../renderer/src/stores/sessionTabs");
const { findInTurns } = await import("../renderer/src/lib/thread-search");
const { PromptHistory } = await import("../renderer/src/lib/composer-history");
const { sessionDiffStats } = await import("../renderer/src/lib/changes");
const { exportSessionMarkdown, safeExportFilename } = await import("../renderer/src/lib/export");
const { buildTurns } = await import("../renderer/src/lib/turns");

function makeMsg(overrides: Partial<Message> & Pick<Message, "id" | "role" | "parts">): Message {
  return {
    session_id: "s1",
    model: "gpt-test",
    provider: "openai",
    created_at: 1_700_000_000,
    updated_at: 1_700_000_010,
    ...overrides,
  };
}

beforeEach(() => {
  memLocal.clear();
  memSession.clear();
  useDiffComments.setState({ workspace: "", comments: [] });
  useSessionTabs.setState({ tabsByProject: {} });
});

describe("diffComments store & formatter", () => {
  test("CRUD operations and persistence", () => {
    const store = useDiffComments.getState();
    store.hydrate("d:/repo");
    const c1 = store.add({ path: "src/a.ts", side: "new", line: 12, code: "const x = 1;", text: "Rename x" });
    expect(useDiffComments.getState().comments).toHaveLength(1);

    store.update(c1.id, "Rename x to count");
    expect(useDiffComments.getState().comments[0]?.text).toBe("Rename x to count");

    const c2 = store.add({ path: "src/b.ts", side: "old", line: 5, code: "old()", text: "Keep this fallback" });
    expect(useDiffComments.getState().comments).toHaveLength(2);

    store.remove(c1.id);
    expect(useDiffComments.getState().comments.map((c) => c.id)).toEqual([c2.id]);

    // Verify re-hydration reads from sessionStorage.
    useDiffComments.setState({ workspace: "", comments: [] });
    useDiffComments.getState().hydrate("d:/repo");
    expect(useDiffComments.getState().comments).toHaveLength(1);

    useDiffComments.getState().clear("src/b.ts");
    expect(useDiffComments.getState().comments).toHaveLength(0);
  });

  test("formatDiffCommentsPrompt groups by file and sorts lines", () => {
    const prompt = formatDiffCommentsPrompt([
      { id: "1", path: "src/a.ts", side: "new", line: 20, code: "return b;", text: "Check null", createdAt: 1 },
      { id: "2", path: "src/a.ts", side: "old", line: 4, code: "const a = 0;", text: "Avoid magic zero", createdAt: 2 },
      { id: "3", path: "src/b.ts", side: "new", line: 9, code: "export {}", text: "Remove unused", createdAt: 3 },
    ]);
    expect(prompt).toContain("Please address these 3 diff review comments:");
    expect(prompt).toContain("### `src/a.ts`");
    expect(prompt.indexOf("`src/a.ts:4` (old line)")).toBeLessThan(prompt.indexOf("`src/a.ts:20`"));
    expect(prompt).toContain("```");
    expect(prompt).toContain("Avoid magic zero");
    expect(prompt).toContain("### `src/b.ts`");
  });
});

describe("sessionTabs store", () => {
  test("opens, deduplicates, closes with neighbor fallback, and syncs", () => {
    const store = useSessionTabs.getState();
    store.open("proj", "a");
    store.open("proj", "b");
    store.open("proj", "c");
    store.open("proj", "b");
    expect(useSessionTabs.getState().getTabs("proj")).toEqual(["a", "b", "c"]);

    const afterClose = store.close("proj", "b");
    expect(afterClose).toBe("c");
    expect(useSessionTabs.getState().getTabs("proj")).toEqual(["a", "c"]);

    store.sync("proj", new Set(["c"]));
    expect(useSessionTabs.getState().getTabs("proj")).toEqual(["c"]);

    const last = store.close("proj", "c");
    expect(last).toBeNull();
  });
});

describe("findInTurns", () => {
  const sampleMessages: Message[] = [
    makeMsg({ id: "m1", role: "user", parts: [{ type: "text", data: { text: "Fix the RetryHandler timeout" } }] }),
    makeMsg({
      id: "m2",
      role: "assistant",
      parts: [
        { type: "reasoning", data: { thinking: "Checking retryHandler backoff logic", started_at: 1, finished_at: 2 } },
        { type: "tool_call", data: { id: "tc1", name: "grep", input: JSON.stringify({ pattern: "RetryHandler" }) } },
        { type: "tool_result", data: { tool_call_id: "tc1", name: "grep", content: "src/retry.ts:42 RetryHandler", metadata: "", is_error: false } },
        { type: "text", data: { text: "Updated RetryHandler to use exponential backoff." } },
      ],
    }),
  ];
  const turns = buildTurns(sampleMessages);

  test("finds across user, thinking, tool, and assistant (case-insensitive)", () => {
    const hits = findInTurns(turns, "retryhandler", false);
    const sources = new Set(hits.map((h) => h.source));
    expect(sources.has("user")).toBe(true);
    expect(sources.has("thinking")).toBe(true);
    expect(sources.has("tool")).toBe(true);
    expect(sources.has("assistant")).toBe(true);
  });

  test("respects caseSensitive flag", () => {
    const hits = findInTurns(turns, "retryHandler", true);
    expect(hits.length).toBe(1);
    expect(hits[0]?.source).toBe("thinking");
  });

  test("returns empty for blank query", () => {
    expect(findInTurns(turns, "   ")).toEqual([]);
  });
});

describe("PromptHistory", () => {
  test("dedups consecutive entries, preserves draft, and bounds max size", () => {
    const history = new PromptHistory("test-proj", 3);
    history.push("first");
    history.push("first");
    history.push("second");
    history.push("third");
    history.push("fourth");
    expect(history.all).toEqual(["second", "third", "fourth"]);

    expect(history.prev("live draft")).toBe("fourth");
    expect(history.prev("fourth")).toBe("third");
    expect(history.prev("third")).toBe("second");
    expect(history.prev("second")).toBeNull();
    expect(history.next()).toBe("third");
    expect(history.next()).toBe("fourth");
    expect(history.next()).toBe("live draft");
    expect(history.browsing).toBe(false);
  });
});

describe("sessionDiffStats", () => {
  test("aggregates additions, removals, and unique edited files", () => {
    const messages: Message[] = [
      makeMsg({
        id: "m1",
        role: "assistant",
        parts: [
          { type: "tool_call", data: { id: "c1", name: "edit", input: JSON.stringify({ file_path: "src/a.ts" }) } },
          { type: "tool_call", data: { id: "c2", name: "write", input: JSON.stringify({ file_path: "src/b.ts" }) } },
          { type: "tool_call", data: { id: "c3", name: "edit", input: JSON.stringify({ file_path: "src/a.ts" }) } },
        ],
      }),
      makeMsg({
        id: "m2",
        role: "tool",
        parts: [
          {
            type: "tool_result",
            data: { tool_call_id: "c1", name: "edit", content: "ok", metadata: JSON.stringify({ additions: 10, removals: 3 }), is_error: false },
          },
          {
            type: "tool_result",
            data: { tool_call_id: "c2", name: "write", content: "ok", metadata: JSON.stringify({ old_content: "", new_content: "a\nb\nc\n" }), is_error: false },
          },
          {
            type: "tool_result",
            data: { tool_call_id: "c3", name: "edit", content: "failed", metadata: JSON.stringify({ additions: 99, removals: 99 }), is_error: true },
          },
        ],
      }),
    ];
    expect(sessionDiffStats(messages)).toEqual({ files: 2, additions: 13, removals: 3 });
  });
});

describe("exportSessionMarkdown", () => {
  test("formats title, metadata, user, thinking, tools, and code blocks", () => {
    const md = exportSessionMarkdown(
      { title: "Fix Login Bug!", created_at: 1_700_000_000, updated_at: 1_700_000_120 },
      [
        makeMsg({ id: "u1", role: "user", parts: [{ type: "text", data: { text: "Please fix login." } }] }),
        makeMsg({
          id: "a1",
          role: "assistant",
          parts: [
            { type: "reasoning", data: { thinking: "Checking token expiry." } },
            { type: "tool_call", data: { id: "t1", name: "bash", input: JSON.stringify({ command: "npm test" }) } },
            { type: "tool_result", data: { tool_call_id: "t1", name: "bash", content: "PASS", metadata: "", is_error: false } },
            { type: "text", data: { text: "Fixed it!\n\n```ts\nconst ok = true;\n```" } },
          ],
        }),
      ],
    );
    expect(md).toContain("# Fix Login Bug!");
    expect(md).toContain("## User");
    expect(md).toContain("Please fix login.");
    expect(md).toContain("<summary>Thinking</summary>");
    expect(md).toContain("`bash`: `npm test`");
    expect(md).toContain("```ts\nconst ok = true;\n```");
    expect(safeExportFilename("Fix Login Bug!")).toBe("fix-login-bug.md");
  });
});

describe("palette-filter & branch lineage", () => {
  test("parsePaletteQuery extracts prefix scopes", async () => {
    const { parsePaletteQuery } = await import("../renderer/src/lib/palette-filter");
    expect(parsePaletteQuery(">compact")).toEqual({ scope: "actions", query: "compact" });
    expect(parsePaletteQuery("@app.tsx")).toEqual({ scope: "files", query: "app.tsx" });
    expect(parsePaletteQuery(":login")).toEqual({ scope: "models", query: "login" });
    expect(parsePaletteQuery("hello")).toEqual({ scope: "all", query: "hello" });
  });

  test("resolveBranchLineage returns parent and ordered siblings", async () => {
    const { resolveBranchLineage } = await import("../renderer/src/lib/palette-filter");
    const sessions = [
      { id: "root", title: "Root", parent_session_id: "", created_at: 1, updated_at: 1 },
      { id: "b1", title: "Branch 1", parent_session_id: "root", created_at: 2, updated_at: 2 },
      { id: "b2", title: "Branch 2", parent_session_id: "root", created_at: 3, updated_at: 3 },
    ];
    const lineage = resolveBranchLineage(sessions as never, sessions[2] as never);
    expect(lineage.parent?.id).toBe("root");
    expect(lineage.siblings.map((s) => s.id)).toEqual(["b1", "b2"]);
    expect(lineage.index).toBe(1);
  });
});

describe("sound cues & preview tab", () => {
  test("shouldPlayCue respects enabled and reduced motion", async () => {
    vi.stubGlobal("matchMedia", () => ({ matches: false }));
    const { shouldPlayCue } = await import("../renderer/src/lib/sound");
    document.documentElement.dataset.motion = "full";
    expect(shouldPlayCue({ enabled: true })).toBe(true);
    expect(shouldPlayCue({ enabled: false })).toBe(false);
    document.documentElement.dataset.motion = "reduce";
    expect(shouldPlayCue({ enabled: true })).toBe(false);
    expect(shouldPlayCue({ enabled: true, respectReducedMotion: false })).toBe(true);
    delete document.documentElement.dataset.motion;
  });

  test("clearAllUnread clears unread flags on app store", async () => {
    const { useApp } = await import("../renderer/src/stores/app");
    useApp.setState({ unread: { s1: true, s2: true } });
    useApp.getState().clearAllUnread();
    expect(useApp.getState().unread).toEqual({});
  });
});

describe("tab reorder & bulk close helpers", () => {
  test("sessionTabs reorder, closeOthers, closeRight work cleanly", async () => {
    const { useSessionTabs } = await import("../renderer/src/stores/sessionTabs");
    const project = "proj-tab-craft";
    const s = useSessionTabs.getState();
    s.open(project, "a");
    s.open(project, "b");
    s.open(project, "c");
    s.reorder(project, "c", "a");
    expect(useSessionTabs.getState().getTabs(project)).toEqual(["c", "a", "b"]);
    expect(s.closeRight(project, "a")).toBe("a");
    expect(useSessionTabs.getState().getTabs(project)).toEqual(["c", "a"]);
    s.closeOthers(project, "a");
    expect(useSessionTabs.getState().getTabs(project)).toEqual(["a"]);
  });

  test("panel reorderTab, closeOtherTabs, closeTabsToRight work cleanly", async () => {
    const { usePanel } = await import("../renderer/src/stores/panel");
    const p = usePanel.getState();
    const t1 = p.addTab({ kind: "terminal", title: "1" });
    const t2 = p.addTab({ kind: "files", title: "2" });
    const t3 = p.addTab({ kind: "jobs", title: "3" });
    p.reorderTab(t3, t1);
    const ids = () => {
      const panels = usePanel.getState().panels;
      const k = Object.keys(panels)[0]!;
      return panels[k]!.tabs.map((x) => x.id);
    };
    expect(ids()).toEqual([t3, t1, t2]);
    p.closeTabsToRight(t1);
    expect(ids()).toEqual([t3, t1]);
    p.closeOtherTabs(t1);
    expect(ids()).toEqual([t1]);
  });
});

describe("miniDiffLines", () => {
  test("computes compact contextual diff and respects maxLines cap", async () => {
    const { miniDiffLines } = await import("../renderer/src/features/thread/EditCard");
    const res = miniDiffLines("a\nb\nc\nd\ne", "a\nb\nX\nY\nd\ne");
    expect(res.truncated).toBe(0);
    expect(res.lines).toEqual([
      { kind: "gap", text: "…" },
      { kind: "ctx", text: "b" },
      { kind: "del", text: "c" },
      { kind: "add", text: "X" },
      { kind: "add", text: "Y" },
      { kind: "ctx", text: "d" },
      { kind: "gap", text: "…" },
    ]);
    const big = miniDiffLines("", Array.from({ length: 40 }, (_, i) => `line ${i}`).join("\n"), 10);
    expect(big.lines).toHaveLength(10);
    expect(big.truncated).toBe(30);
  });
});
