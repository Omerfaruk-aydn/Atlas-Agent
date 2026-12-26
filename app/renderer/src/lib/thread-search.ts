// Pure text search over conversation turns for the in-thread find bar.

import { toolArg } from "./tools";
import { userText, type Step, type Turn } from "./turns";

export type ThreadMatchSource = "user" | "assistant" | "thinking" | "tool";

export interface ThreadMatch {
  turnIndex: number;
  turnId: string;
  source: ThreadMatchSource;
  /** Index of the occurrence within its source string. */
  offset: number;
  length: number;
  /** Short excerpt around the hit, for accessibility/debugging. */
  preview: string;
}

function scanString(
  out: ThreadMatch[],
  turnIndex: number,
  turnId: string,
  source: ThreadMatchSource,
  text: string,
  needle: string,
  caseSensitive: boolean,
  maxMatches: number,
) {
  if (!text || out.length >= maxMatches) return;
  const hay = caseSensitive ? text : text.toLowerCase();
  let from = 0;
  while (from <= hay.length - needle.length && out.length < maxMatches) {
    const at = hay.indexOf(needle, from);
    if (at === -1) break;
    const start = Math.max(0, at - 24);
    const end = Math.min(text.length, at + needle.length + 24);
    out.push({
      turnIndex,
      turnId,
      source,
      offset: at,
      length: needle.length,
      preview: text.slice(start, end).replace(/\s+/g, " ").trim(),
    });
    from = at + Math.max(1, needle.length);
  }
}

function scanStep(
  out: ThreadMatch[],
  turnIndex: number,
  turnId: string,
  step: Step,
  needle: string,
  caseSensitive: boolean,
  maxMatches: number,
) {
  if (out.length >= maxMatches) return;
  switch (step.kind) {
    case "text":
      scanString(out, turnIndex, turnId, "assistant", step.text, needle, caseSensitive, maxMatches);
      break;
    case "thinking":
      scanString(out, turnIndex, turnId, "thinking", step.text, needle, caseSensitive, maxMatches);
      break;
    case "tool": {
      const arg = toolArg(step.call);
      if (arg) scanString(out, turnIndex, turnId, "tool", arg, needle, caseSensitive, maxMatches);
      if (step.result?.content) {
        scanString(out, turnIndex, turnId, "tool", step.result.content, needle, caseSensitive, maxMatches);
      }
      break;
    }
    case "group":
      for (const item of step.calls) {
        const arg = toolArg(item.call);
        if (arg) scanString(out, turnIndex, turnId, "tool", arg, needle, caseSensitive, maxMatches);
        if (item.result?.content) {
          scanString(out, turnIndex, turnId, "tool", item.result.content, needle, caseSensitive, maxMatches);
        }
        if (out.length >= maxMatches) break;
      }
      break;
    case "shell":
      scanString(out, turnIndex, turnId, "tool", step.command, needle, caseSensitive, maxMatches);
      if (step.output) scanString(out, turnIndex, turnId, "tool", step.output, needle, caseSensitive, maxMatches);
      break;
  }
}

export function findInTurns(turns: Turn[], query: string, caseSensitive = false, maxMatches = 500): ThreadMatch[] {
  const trimmed = query;
  if (!trimmed || trimmed.trim().length === 0) return [];
  const needle = caseSensitive ? trimmed : trimmed.toLowerCase();
  const out: ThreadMatch[] = [];
  for (let i = 0; i < turns.length && out.length < maxMatches; i++) {
    const turn = turns[i]!;
    if (turn.user) {
      scanString(out, i, turn.id, "user", userText(turn.user), needle, caseSensitive, maxMatches);
    }
    for (const step of turn.steps) {
      scanStep(out, i, turn.id, step, needle, caseSensitive, maxMatches);
      if (out.length >= maxMatches) break;
    }
  }
  return out;
}
