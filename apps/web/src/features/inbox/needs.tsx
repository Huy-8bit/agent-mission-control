import { createContext, useContext, useMemo, type ReactNode } from "react";
import { useInbox } from "@/api/queries";
import type { InboxItem, Task } from "@/api/types";
import { basisHelp, MORE, Status, StatusPill } from "@/components/status";
import { Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { tr } from "@/lib/i18n";
import { useWhere } from "@/lib/nav";
import { statusMeta } from "@/lib/status";
import { isMachineProblem, needsPerson, statusOf } from "./kinds";

export type Needs = ReadonlyMap<string, InboxItem>;

/** The open item of every task that needs the person: of the task itself, and of the workflow that a stage belongs to. */
export function needsOf(items: readonly InboxItem[]): Needs {
  const m = new Map<string, InboxItem>();
  for (const i of items) {
    if (!needsPerson(i) || isMachineProblem(i)) continue;
    for (const id of [i.task_id, i.work_id]) if (id && !m.has(id)) m.set(id, i);
  }
  return m;
}

/** Undefined: the inbox is not loaded, so only the state of the task itself is known. */
const Context = createContext<Needs | undefined>(undefined);
/** One subscription for all rows of all lists. */
export function NeedsProvider({ children }: { children: ReactNode }) {
  const items = useInbox(useWhere()).data;
  return <Context value={useMemo(() => items && needsOf(items), [items])}>{children}</Context>;
}
export const useNeeds = () => useContext(Context);

type Shown = Pick<Task, "id" | "status" | "origin" | "confirmed">;
/**
 * The state that a list shows for a task. A task needs the person exactly when it has an open item in the
 * inbox, so the word "Needs you" and the number next to the inbox can never disagree.
 */
export function shownStatus(t: Shown, needs: Needs | undefined): string {
  const item = needs?.get(t.id);
  if (item) return t.status === "FAILED" || t.status === "INTERRUPTED" ? t.status : statusOf(item);
  if (needs && t.status === "WAITING_FOR_USER") return t.origin === "inferred" && !t.confirmed ? "OPEN_SESSION" : "PUT_ASIDE";
  return t.status;
}
export function TaskStatus({ t, compact, className }: { t: Shown & Pick<Task, "status_basis" | "status_reason">; compact?: boolean; className?: string }) {
  return <Status status={shownStatus(t, useNeeds())} basis={t.status_basis} origin={t.origin} reason={t.status_reason} compact={compact} className={className} />;
}
/** The same state as a label that is seen from afar. What is known about it is in the tooltip. */
export function TaskPill({ t, className }: { t: Shown & Pick<Task, "status_basis" | "status_reason">; className?: string }) {
  const status = shownStatus(t, useNeeds());
  const m = statusMeta(status);
  const facts = [m.exact === m.label ? null : m.exact, basisHelp(t.status_basis), tr(t.status_reason)].filter(Boolean);
  return <Tip content={[m.label, ...facts].join("\n")}><span {...MORE} className={cn("inline-flex max-w-full min-w-0 rounded-full", className)}><StatusPill status={status} /></span></Tip>;
}
