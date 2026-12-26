// Per-project prompt history for the composer (ArrowUp / ArrowDown), with
// consecutive deduplication, bounded storage, and draft preservation.

export const PROMPT_HISTORY_MAX = 50;

function storageKey(project: string): string {
  return `atlas:prompt-history:${(project || "default").toLowerCase()}`;
}

export class PromptHistory {
  private entries: string[];
  /** -1 means currently on the live draft (not browsing history). */
  private cursor = -1;
  private draft = "";
  private readonly key: string;
  private readonly max: number;

  constructor(project: string, max = PROMPT_HISTORY_MAX) {
    this.key = storageKey(project);
    this.max = max;
    this.entries = this.load();
  }

  private load(): string[] {
    if (typeof localStorage === "undefined") return [];
    try {
      const raw = localStorage.getItem(this.key);
      if (!raw) return [];
      const parsed = JSON.parse(raw);
      if (!Array.isArray(parsed)) return [];
      return parsed.filter((v): v is string => typeof v === "string" && v.trim().length > 0).slice(-this.max);
    } catch {
      return [];
    }
  }

  private save() {
    if (typeof localStorage === "undefined") return;
    try {
      localStorage.setItem(this.key, JSON.stringify(this.entries));
    } catch {
      // Ignore storage failures in restricted contexts.
    }
  }

  get all(): readonly string[] {
    return this.entries;
  }

  get browsing(): boolean {
    return this.cursor >= 0;
  }

  push(text: string) {
    const trimmed = text.trim();
    if (!trimmed) return;
    if (this.entries[this.entries.length - 1] !== text) {
      this.entries.push(text);
      if (this.entries.length > this.max) {
        this.entries = this.entries.slice(this.entries.length - this.max);
      }
      this.save();
    }
    this.reset();
  }

  reset() {
    this.cursor = -1;
    this.draft = "";
  }

  /** Step backward to an older prompt; returns null if already at the oldest or empty. */
  prev(currentText: string): string | null {
    if (this.entries.length === 0) return null;
    if (this.cursor === -1) {
      this.draft = currentText;
      this.cursor = this.entries.length - 1;
      return this.entries[this.cursor] ?? null;
    }
    if (this.cursor === 0) return null;
    this.cursor -= 1;
    return this.entries[this.cursor] ?? null;
  }

  /** Step forward toward newer prompts; restores the saved draft past the newest entry. */
  next(): string | null {
    if (this.cursor === -1) return null;
    if (this.cursor < this.entries.length - 1) {
      this.cursor += 1;
      return this.entries[this.cursor] ?? null;
    }
    const restored = this.draft;
    this.reset();
    return restored;
  }
}
