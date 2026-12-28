import { CircleQuestionMark, CircleX, FileWarning, Flag, KeyRound, type LucideIcon, MessageSquareWarning, OctagonMinus, ServerOff, ShieldQuestionMark, SquareCheckBig, Unplug } from "lucide-react";
import type { InboxItem } from "@/api/types";
import type { Tone } from "@/lib/status";
import { tr, tx } from "@/lib/i18n";
import { plainError } from "@/lib/plain";

export type Kind = InboxItem["kind"];
export type GroupId = "answer" | "review" | "problem";

export const KINDS: Record<Kind, { label: string; icon: LucideIcon; tone: Tone; group: GroupId }> = {
  approval: { label: tx("Asks for permission"), icon: ShieldQuestionMark, tone: "warn", group: "answer" },
  question: { label: tx("Asks you something"), icon: CircleQuestionMark, tone: "warn", group: "answer" },
  review: { label: tx("Result to review"), icon: SquareCheckBig, tone: "warn", group: "review" },
  result: { label: tx("Done"), icon: Flag, tone: "ok", group: "review" },
  failed: { label: tx("Failed"), icon: CircleX, tone: "err", group: "problem" },
  interrupted: { label: tx("Interrupted"), icon: Unplug, tone: "err", group: "problem" },
  blocked: { label: tx("Blocked"), icon: OctagonMinus, tone: "warn", group: "problem" },
  message_failed: { label: tx("Message not sent"), icon: MessageSquareWarning, tone: "err", group: "problem" },
  file_failed: { label: tx("File not given to the agent"), icon: FileWarning, tone: "err", group: "problem" },
  machine_offline: { label: tx("Machine not connected"), icon: ServerOff, tone: "warn", group: "problem" },
  provider_problem: { label: tx("Provider not signed in"), icon: KeyRound, tone: "warn", group: "problem" },
};
export const GROUPS: { id: GroupId; label: string }[] = [
  { id: "answer", label: tx("Needs an answer") }, { id: "review", label: tx("To review") }, { id: "problem", label: tx("Problems") },
];

/** A finished result is good news. Everything else waits for the person. */
export const needsPerson = (i: Pick<InboxItem, "kind">) => i.kind !== "result";

const MACHINE: ReadonlySet<Kind> = new Set<Kind>(["machine_offline", "provider_problem"]);
/** A machine or its AI tool has a problem. That is no task, so it is shown and counted apart. */
export const isMachineProblem = (i: Pick<InboxItem, "kind">) => MACHINE.has(i.kind);

/** What waits for the person, once per task. This is the number "Needs you" everywhere. */
export function needsYou(items: readonly InboxItem[]): InboxItem[] {
  const seen = new Set<string>();
  return items.filter((i) => {
    if (!needsPerson(i) || isMachineProblem(i)) return false;
    const key = i.work_id ?? i.key;
    return !seen.has(key) && !!seen.add(key);
  });
}

/** What the item is about, in the words of the person where there are any. Never a command. */
export const headline = (i: InboxItem) => i.task_title ?? (i.kind === "approval" || i.kind === "question" ? (i.agent_name ?? tx("A session without a task")) : tr(i.title));

/** The state of the work behind an item, as the lists of tasks show it. */
export function statusOf(i: Pick<InboxItem, "kind">): string {
  if (i.kind === "failed") return "FAILED";
  if (i.kind === "interrupted") return "INTERRUPTED";
  if (i.kind === "result") return "COMPLETED";
  if (i.kind === "review") return "WAITING_FOR_USER";
  return i.kind === "blocked" ? "NEEDS_DECISION" : "NEEDS_ANSWER";
}

/** What an agent wants to do, without the command. The request itself shows it in full. */
export function wish(tool: string): string {
  if (tool === "mcp__mission-control__power_machine") return tx("Asks for permission to sleep, restart or shut down a computer");
  if (tool === "mcp__mission-control__set_plugin") return tx("Asks for permission to switch a plugin on or off");
  if (/^(Bash|Shell|exec|PowerShell)/i.test(tool)) return tx("Asks for permission to run a command");
  if (/^(Edit|Write|MultiEdit|NotebookEdit)/.test(tool)) return tx("Asks for permission to change a file");
  if (/^Web/.test(tool)) return tx("Asks for permission to use the web");
  return tx("Asks for permission to use {0}", tool.replace(/^mcp__/, "").replaceAll("__", " · "));
}

/** One sentence that a person understands without knowing how agents work. */
export function gist(i: InboxItem): string {
  switch (i.kind) {
    case "approval": return wish(i.title);
    case "question": return i.state === "OUTSIDE" && i.detail && i.detail.length < 200 && !/^[[{]/.test(i.detail) ? tx("Asks: {0}", i.detail) : tx("Asks you something and waits for the answer");
    case "review": return tx("There is a result, waiting for your approval");
    case "result": return tx("The agent reported that it finished");
    case "failed": case "interrupted": return plainError(i.detail);
    case "blocked": return tr(i.detail) ?? tx("Cannot go on without your decision");
    case "message_failed": return tx("Your message did not reach the agent");
    case "file_failed": return tx("A file did not reach the agent: {0}", i.title);
    case "machine_offline": return tx("Not connected");
    case "provider_problem": return tx("The AI tool is not signed in on the machine");
  }
}

/** The one thing to do about an item. It opens the item in the inbox, where it can be done. */
export function nextStep(i: InboxItem): string {
  if (i.kind === "approval" || i.kind === "question") return i.state === "OUTSIDE" ? tx("See the question") : tx("Answer");
  if (i.kind === "review" || i.kind === "result") return tx("See the result");
  return i.kind === "blocked" ? tx("See the reason") : tx("See the error");
}
