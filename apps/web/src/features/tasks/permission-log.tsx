import type { PermissionChange, PermissionMode, TaskDetail } from "@/api/types";
import { RelTime } from "@/components/time";
import { cn } from "@/lib/cn";
import { tr, tx } from "@/lib/i18n";

export type PermissionLog = { items: PermissionChange[]; modes: PermissionMode[] };
export const permissionLog = (t: TaskDetail): PermissionLog => ({ items: t.permission_changes, modes: t.permission?.modes ?? [] });

/** The list of a stage is complete by itself, with the workflow's change on its own run. The whole task only lends the names of modes. */
export function stageLog(whole: TaskDetail, stage: TaskDetail): PermissionLog {
  const own = permissionLog(stage);
  return { items: own.items, modes: own.modes.length ? own.modes : permissionLog(whole).modes };
}

/** The name of a mode as the provider says it; an ID that it does not offer stays as it is. */
export const modeName = (modes: PermissionMode[], id: string) => tr(modes.find((m) => m.id === id)?.name) ?? id;

const VIA: Record<PermissionChange["via"], string> = { web: tx("Web"), assistant: tx("Assistant"), telegram: "Telegram", api: "API" };
const RESULT: Record<PermissionChange["status"], { label: string; cls: string }> = {
  PENDING: { label: tx("Waiting for confirmation"), cls: "text-run" },
  APPLIED: { label: tx("Applied"), cls: "text-ok" },
  NEXT_RUN: { label: tx("From the next run"), cls: "text-ink-2" },
  FAILED: { label: tx("Not changed"), cls: "text-err" },
};

/** One change in the history: from which mode to which, by whom and by which way, and what became of it. */
export function PermissionEntry({ c, modes }: { c: PermissionChange; modes: PermissionMode[] }) {
  return (
    <div className="min-w-0 flex-1">
      <p className="flex flex-wrap items-baseline gap-x-1.5">
        <span className="font-medium [overflow-wrap:anywhere]">{tx("Permission mode: {0} → {1}", c.from_mode ? modeName(modes, c.from_mode) : tx("Unknown"), modeName(modes, c.to_mode))}</span>
        <span className={cn("text-xs", c.one_run ? "text-ink-2" : RESULT[c.status].cls)}>{c.one_run ? tx("For this run only") : RESULT[c.status].label}</span>
        <RelTime at={c.requested_at} className="tnum ml-auto text-xs text-ink-3" />
      </p>
      <p className="text-sm text-ink-2 [overflow-wrap:anywhere]">{tx("Asked by {0} · {1}", c.requested_by, VIA[c.via])}{c.withdrawn > 0 && ` · ${tx("Waiting requests taken back: {0}", c.withdrawn)}`}</p>
      {c.error && <p className={cn("text-sm [overflow-wrap:anywhere]", c.status === "FAILED" ? "text-err" : "text-ink-3")}>{tr(c.error)}</p>}
    </div>
  );
}
