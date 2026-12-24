// How full the context window is. The ring and its compact token count sit in
// the thread header; clicking them opens the Context page in the side panel.

import { contextLevel, fmtTok, formatShare } from "../../lib/context";
import { t } from "../../lib/i18n";
import { usePanel } from "../../stores/panel";
import { ContextRing } from "../context/ContextRing";
import { useContextUsageFor } from "../context/useContextData";

export function ContextMeter({ sessionId }: { sessionId: string | null }) {
  const { session, snapshot, windowSize, used } = useContextUsageFor(sessionId);
  if (!session || !windowSize || used === 0) return null;
  const total = snapshot.measured > 0 ? snapshot.measured : snapshot.estTotal || used;
  const share = Math.min(1, total / windowSize);
  const level = contextLevel(share);
  const shown = formatShare(share);

  return (
    <button
      type="button"
      className="context-ring"
      aria-label={`${t("context.title")} ${fmtTok(total)} · ${shown}`}
      data-high={level === "high" || level === "critical" || undefined}
      data-level={level}
      onClick={() => usePanel.getState().toggle("context")}
    >
      <ContextRing percent={share * 100} size={16} strokeWidth={2} />
      <span className="context-ring-count">{fmtTok(total)}</span>
    </button>
  );
}
