// Pure helpers for command palette prefix scoping and branch lineage lookup.

import type { Session } from "../api/types";

export type PaletteScope = "all" | "actions" | "files" | "models";

export interface ParsedPaletteQuery {
  scope: PaletteScope;
  query: string;
}

export function parsePaletteQuery(raw: string): ParsedPaletteQuery {
  const trimmed = raw.trimStart();
  if (trimmed.startsWith(">")) return { scope: "actions", query: trimmed.slice(1).trim() };
  if (trimmed.startsWith("@")) return { scope: "files", query: trimmed.slice(1).trim() };
  if (trimmed.startsWith(":")) return { scope: "models", query: trimmed.slice(1).trim() };
  return { scope: "all", query: trimmed.trim() };
}

export interface BranchLineage {
  parent?: Session;
  siblings: Session[];
  index: number;
}

export function resolveBranchLineage(sessions: Session[], current: Session | undefined): BranchLineage {
  if (!current?.parent_session_id) return { siblings: [], index: -1 };
  const parent = sessions.find((s) => s.id === current.parent_session_id);
  const siblings = sessions
    .filter((s) => s.parent_session_id === current.parent_session_id)
    .sort((a, b) => a.created_at - b.created_at || a.id.localeCompare(b.id));
  const index = siblings.findIndex((s) => s.id === current.id);
  return { parent, siblings, index };
}
