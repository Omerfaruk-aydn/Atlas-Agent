// The renderer keeps loaded conversations for recently visited chats. A long
// session can hold thousands of messages (and base64 images), so only the
// active chat and a few recent ones stay in memory; the rest are read again
// from the server when opened.
//
// Sub-agent chats are cached under "<rootSessionID>$$<callID>" and belong
// to their root session: keeping a root keeps its sub-agent feeds too.

export const MAX_CACHED_SESSIONS = 4;

/** The root chat a cache key belongs to (a sub-agent key includes "$$"). */
export function rootOf(sessionId: string): string {
  const at = sessionId.indexOf("$$");
  return at > 0 ? sessionId.slice(0, at) : sessionId;
}

/** Moves a chat to the front of the most-recently-used list. */
export function touchRecent(order: readonly string[], sessionId: string, max = MAX_CACHED_SESSIONS): string[] {
  const root = rootOf(sessionId);
  if (!root) return [...order];
  const next = [root, ...order.filter((id) => id !== root)];
  return next.slice(0, Math.max(1, max));
}

/**
 * Keeps messages of the active chat and the newest `max` chats in `order`.
 * Returns the input object when nothing would be dropped so callers can skip
 * a state update.
 */
export function pruneMessages<T>(
  messages: Record<string, T>,
  order: readonly string[],
  current: string | null,
  max = MAX_CACHED_SESSIONS,
): Record<string, T> {
  const keep = new Set(order.slice(0, Math.max(1, max)));
  if (current) keep.add(rootOf(current));
  let changed = false;
  for (const key of Object.keys(messages)) {
    if (!keep.has(rootOf(key))) {
      changed = true;
      break;
    }
  }
  if (!changed) return messages;
  const next: Record<string, T> = {};
  for (const [key, value] of Object.entries(messages)) {
    if (keep.has(rootOf(key))) next[key] = value;
  }
  return next;
}
