// Context panel view state that survives tab switches: the chosen temporal
// mode, the pinned category and expanded ledger buckets.

import { create } from "zustand";
import type { ContextFocus } from "../lib/context";

export type ContextTimeMode = "added" | "total" | "cache";

interface ContextViewState {
  timeMode: ContextTimeMode;
  selectedCat: ContextFocus;
  showAll: Record<string, boolean>;
  setTimeMode(mode: ContextTimeMode): void;
  toggleSelected(cat: string): void;
  clearSelected(): void;
  showAllItems(bucketId: string): void;
  resetForSession(): void;
}

export const useContextView = create<ContextViewState>((set, get) => ({
  timeMode: "added",
  selectedCat: null,
  showAll: {},
  setTimeMode(mode) {
    set({ timeMode: mode });
  },
  toggleSelected(cat) {
    set((s) => ({ selectedCat: s.selectedCat === cat ? null : (cat as ContextFocus) }));
  },
  clearSelected() {
    set({ selectedCat: null });
  },
  showAllItems(bucketId) {
    set((s) => ({ showAll: { ...s.showAll, [bucketId]: true } }));
  },
  resetForSession() {
    const { selectedCat } = get();
    if (selectedCat !== null || Object.keys(get().showAll).length > 0) set({ selectedCat: null, showAll: {} });
  },
}));
