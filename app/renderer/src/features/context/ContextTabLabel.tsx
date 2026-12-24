// The Context tab's label: its usage ring sits before the title, in the same
// indicator style as the composer meter.

import { ContextRing } from "./ContextRing";
import { useApp } from "../../stores/app";

function usePercent(): number {
  const sessionId = useApp((s) => s.currentId);
  const session = useApp((s) => (sessionId ? (s.sessions.find((x) => x.id === sessionId) ?? s.sideChats.find((x) => x.id === sessionId) ?? null) : null));
  const limit = useApp((s) => {
    const current = s.catalog?.active ?? s.catalog?.selected?.large;
    return s.catalog?.providers?.find((p) => p.id === current?.provider)?.models.find((m) => m.id === current?.model)?.context_window ?? 0;
  });
  if (!session || limit <= 0) return 0;
  const used = session.prompt_tokens + session.completion_tokens;
  return Math.max(0, Math.min(100, Math.round((used / limit) * 100)));
}

export function ContextTabLabel({ title }: { title: string }) {
  const percent = usePercent();
  return (
    <span className="ptab-context-label">
      <ContextRing percent={percent} size={16} strokeWidth={2} className="ctx-tab-ring" />
      <span className="ptab-title">{title}</span>
    </span>
  );
}
