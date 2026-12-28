import { Bot, Clock } from "lucide-react";
import { useMemo, type ReactNode } from "react";
import { Link } from "react-router";
import { useOverview, type Where } from "@/api/queries";
import type { Agent, Task } from "@/api/types";
import { Meter } from "@/components/meter";
import { ModelBadge } from "@/components/model-badge";
import { RoleAvatar, roleLook } from "@/components/role";
import { SimulatedBadge } from "@/components/status";
import { Duration } from "@/components/time";
import { cn } from "@/lib/cn";
import { formatPercent } from "@/lib/format";
import { tr, tx } from "@/lib/i18n";
import { useTo, useWhere } from "@/lib/nav";
import { plainStep } from "@/lib/plain";
import { isLive } from "@/lib/status";
import { TaskPill } from "../inbox/needs";
import { agentLabel, isWorking } from "../monitor/model";
import { taskLine } from "../tasks/words";

/** The working agents of every task, and its newest step. A stage of a workflow works for its parent too. */
function useTeams(where: Where, rows: readonly Task[]) {
  const data = useOverview(where).data;
  return useMemo(() => {
    const tasks = data?.active_tasks ?? [];
    // Most workers have no task of their own. Theirs is the task of their session.
    const session = new Map<string, string>();
    for (const t of tasks) if (t.source_session_id) session.set(t.source_session_id, t.id);
    for (const a of data?.active_agents ?? []) if (a.task_id) session.set(a.session_id, a.task_id);
    const parent = new Map([...rows, ...tasks].flatMap((t) => (t.parent_task_id ? [[t.id, t.parent_task_id] as const] : [])));
    const team = new Map<string, Agent[]>();
    for (const a of (data?.active_agents ?? []).filter(isWorking)) {
      const own = a.task_id ?? session.get(a.session_id);
      for (const id of [own, own && parent.get(own)]) if (id) team.set(id, [...(team.get(id) ?? []), a]);
    }
    return { team, step: new Map(tasks.map((t) => [t.id, t])) };
  }, [data, rows]);
}

const doing = (a: Agent) => (a.activity ? plainStep(a.activity) : a.status === "IDLE" ? tx("Waits, does nothing now") : tx("Not known what it does now"));

/** One member of the crew. The supervisor stands on top, the workers hang below it. */
function Member({ a, lead }: { a: Agent; lead: boolean }) {
  const role = a.role ?? a.agent_type;
  const word = roleLook(role).label;
  const name = a.is_main ? (lead ? tx("Supervisor") : tx("Main agent")) : (a.name ?? (role ? word : agentLabel(a)));
  return (
    <li className={cn("flex min-w-0 items-center gap-2.5", !a.is_main && "ml-4 border-l-2 pl-3")}>
      <RoleAvatar role={role} main={a.is_main} status={a.status} size={a.is_main ? "md" : "sm"} />
      <div className="min-w-0 flex-1">
        <p className="flex min-w-0 flex-wrap items-baseline gap-x-1.5"><span className="min-w-0 text-sm font-medium [overflow-wrap:anywhere]">{name}</span>{!a.is_main && role && name !== word && <span className="shrink-0 text-xs text-ink-3">{word}</span>}</p>
        <p className="line-clamp-2 text-xs text-ink-3 [overflow-wrap:anywhere]" title={doing(a)}>{doing(a)}</p>
      </div>
      {a.model && <ModelBadge model={a.model} className="shrink-0" />}
    </li>
  );
}

const SOURCE = { reported: tx("Reported by the agent"), acceptance_criteria: tx("Share of acceptance criteria checked"), child_tasks: tx("Share of child tasks completed") } as const;

/** One card per task that runs: how long, what it does, and who works on it. */
export function RunningCards({ tasks, place }: { tasks: Task[]; place: (id: string) => ReactNode }) {
  const to = useTo();
  const { team, step } = useTeams(useWhere(), tasks);
  return (
    <ul className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,420px),1fr))] gap-3">
      {tasks.map((t) => {
        const all = team.get(t.id) ?? [];
        const main = all.filter((a) => a.is_main), workers = all.filter((a) => !a.is_main);
        // Every worker that reported is listed; only those not reported yet are a number.
        const shown = [...main, ...workers];
        const more = Math.max(t.active_agent_count, all.length) - shown.length;
        const stage = step.get(t.id)?.current_stage;
        const line = taskLine(t, undefined, step.get(t.id)?.activity);
        const progress = isLive(t.status) ? t.progress : null;
        return (
          <li key={t.id} className="relative flex min-w-0 flex-col gap-2.5 rounded-xl border bg-surface p-4 shadow-card hover:border-line-strong">
            <div className="flex items-center gap-2">
              <TaskPill t={t} className="relative z-1" />
              {t.simulated && <SimulatedBadge className="relative z-1" />}
              <span className="tnum ml-auto flex shrink-0 items-center gap-1 text-sm text-ink-3"><Clock className="size-3.5" aria-hidden /><Duration from={t.started_at ?? t.created_at} running /></span>
            </div>
            <div className="min-w-0">
              <Link to={to(`/tasks/${t.id}`)} title={t.title} className="line-clamp-2 text-md font-semibold [overflow-wrap:anywhere] after:absolute after:inset-0">{t.title}</Link>
              <p className="line-clamp-3 text-sm text-ink-2 [overflow-wrap:anywhere]" title={line}>{stage ? `${tr(stage)} · ${line}` : line}</p>
            </div>
            {progress && (
              <div className="flex items-center gap-2" title={SOURCE[progress.source]}>
                <Meter value={progress.value} label={tx("Progress")} className="flex-1" />
                <span className="tnum shrink-0 text-xs text-ink-2">{formatPercent(progress.value)}</span>
              </div>
            )}
            {shown.length > 0 ? (
              <ul aria-label={tx("Agents at work")} className="space-y-2 border-t pt-2.5">
                {shown.map((a) => <Member key={a.id} a={a} lead={workers.length > 0} />)}
                {more > 0 && <li className="ml-4 border-l-2 pl-3 text-sm text-ink-3">{tx("+{0} more", more)}</li>}
              </ul>
            ) : (
              <p className="flex items-center gap-2.5 border-t pt-2.5 text-sm text-ink-3"><span className="flex size-8 shrink-0 items-center justify-center rounded-lg border border-dashed"><Bot className="size-4" aria-hidden /></span>{tx("No agent has reported yet")}</p>
            )}
            <p className="mt-auto text-xs text-ink-3 [overflow-wrap:anywhere] empty:hidden">{place(t.workspace_id)}</p>
          </li>
        );
      })}
    </ul>
  );
}
