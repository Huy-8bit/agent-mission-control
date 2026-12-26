import type { AmcEvent } from "@/api/types";

const CONTEXT = /\s*<mission-control-context>[\s\S]*?(?:<\/mission-control-context>|$)/g;
const PAGE = /\n\[Open page: [^\]\n]*\]\s*$/;

/** The words of the person, without what Mission Control added for the agent. */
export const ownWords = (text: string) => text.replace(CONTEXT, "").replace(PAGE, "").trim();

/** What Mission Control added, to show it on request. It is never hidden without a trace. */
export function addedContext(text: string): string | null {
  const parts = [...text.matchAll(/<mission-control-context>([\s\S]*?)(?:<\/mission-control-context>|$)/g)].map((m) => (m[1] ?? "").trim());
  return parts.length ? parts.join("\n\n") : null;
}

/** The whole text of a message event. The summary is only its beginning. */
export function eventText(e: Pick<AmcEvent, "payload" | "summary">): string {
  const t = (e.payload as { text?: unknown } | undefined)?.text;
  return typeof t === "string" && t.trim() ? t : (e.summary ?? "");
}

/** Markdown in one or two lines of plain text: only the marks go, never a word. */
export const plainText = (text: string) => text
  .replace(/^```.*$/gm, "").replace(/^\s{0,3}(?:#{1,6}|>|[-*+]|\d+\.)\s+/gm, "")
  .replace(/(\*\*|__)(?=\S)(.+?)\1/g, "$2").replace(/`([^`\n]+)`/g, "$1").replace(/\[([^\]\n]+)\]\([^)\s]+\)/g, "$1").trim();
