// When a browser guest may be suspended. A guest is a whole renderer process
// plus GPU and media services; tabs parked in the background must not keep
// that memory alive for the life of the app.
//
// The policy is pure so it can be tested without a DOM or Electron: hidden
// guests older than `hiddenGraceMs` are suspended, and when more than
// `maxLive` guests exist the least recently visible hidden ones go first.
// Visible guests are never picked.

export interface GuestLimits {
  /** How long a hidden guest may stay alive before it is suspended. */
  hiddenGraceMs: number;
  /** Most guests (visible + hidden) allowed to be alive at once. */
  maxLive: number;
}

export interface GuestState {
  id: string;
  /** When the guest was last drawn in a connected region. */
  lastVisibleAt: number;
  /** Whether a connected region is showing the guest right now. */
  visible: boolean;
}

export const DEFAULT_GUEST_LIMITS: GuestLimits = {
  hiddenGraceMs: 30_000,
  maxLive: 2,
};

/** The guest ids to suspend, in the order they should go. */
export function guestsToSuspend(guests: readonly GuestState[], limits: GuestLimits, now: number): string[] {
  const suspend = new Set<string>();
  for (const guest of guests) {
    if (!guest.visible && now - guest.lastVisibleAt >= limits.hiddenGraceMs) suspend.add(guest.id);
  }

  const remaining = guests.filter((guest) => !suspend.has(guest.id));
  let over = remaining.length - Math.max(0, limits.maxLive);
  if (over <= 0) return [...suspend];

  const hidden = remaining.filter((guest) => !guest.visible).sort((a, b) => a.lastVisibleAt - b.lastVisibleAt);
  for (const guest of hidden) {
    if (over <= 0) break;
    suspend.add(guest.id);
    over--;
  }
  return guests.map((guest) => guest.id).filter((id) => suspend.has(id));
}
