// Exports a session transcript to clean Markdown suitable for sharing or archiving.

import type { Message, Session } from "../api/types";
import { toMs } from "./format";
import { toolArg, toolCommand } from "./tools";
import { buildTurns, userText, type Step } from "./turns";

function renderStep(step: Step): string {
  switch (step.kind) {
    case "text":
      return step.text.trim();
    case "thinking":
      return [
        "<details>",
        "<summary>Thinking</summary>",
        "",
        step.text.trim(),
        "",
        "</details>",
      ].join("\n");
    case "tool": {
      const cmd = toolCommand(step.call);
      const arg = toolArg(step.call);
      const header = cmd ? `\`${step.call.name}\`: \`${cmd}\`` : arg ? `\`${step.call.name}\` — ${arg}` : `\`${step.call.name}\``;
      const status = step.result ? (step.result.is_error ? " (error)" : "") : " (no result)";
      const lines = [`- ${header}${status}`];
      if (step.result?.is_error && step.result.content.trim()) {
        lines.push("", "```text", step.result.content.trim().slice(0, 2000), "```");
      }
      return lines.join("\n");
    }
    case "group":
      return step.calls
        .map((item) => {
          const arg = toolArg(item.call);
          return `- \`${item.call.name}\`${arg ? ` — ${arg}` : ""}${item.result?.is_error ? " (error)" : ""}`;
        })
        .join("\n");
    case "shell": {
      const parts = ["```bash", `$ ${step.command}`];
      if (step.output.trim()) parts.push(step.output.trim());
      parts.push("```");
      return parts.join("\n");
    }
  }
}

export function exportSessionMarkdown(session: Pick<Session, "title" | "created_at" | "updated_at">, messages: Message[]): string {
  const title = session.title.trim() || "Atlas Chat";
  const created = new Date(toMs(session.created_at)).toISOString();
  const updated = new Date(toMs(session.updated_at)).toISOString();
  const turns = buildTurns(messages);
  const out: string[] = [
    `# ${title}`,
    "",
    `- Created: ${created}`,
    `- Updated: ${updated}`,
    `- Turns: ${turns.length}`,
  ];

  for (const turn of turns) {
    out.push("", "---", "");
    if (turn.user) {
      const text = userText(turn.user).trim();
      out.push("## User", "", text || "_(attachment)_");
    }
    const body = turn.steps.map(renderStep).filter(Boolean);
    if (body.length > 0) {
      out.push("", "## Assistant", "", body.join("\n\n"));
    }
  }
  return out.join("\n").trimEnd() + "\n";
}

export function safeExportFilename(title: string): string {
  const slug = title
    .toLowerCase()
    .replace(/[^a-z0-9\u00c0-\u024f]+/gi, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 48);
  return `${slug || "atlas-chat"}.md`;
}
