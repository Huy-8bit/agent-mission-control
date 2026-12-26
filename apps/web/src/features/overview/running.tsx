import { CornerDownRight } from "lucide-react";
import { useMemo, type ReactNode } from "react";
import { Link } from "react-router";
import { useOverview, type Where } from "@/api/queries";
import type { Agent, Task } from "@/api/types";
import { SimulatedBadge, Status } from "@/components/status";
import { Duration } from "@/components/time";
import { tr, tx } from "@/lib/i18n";
import { useTo, useWhere } from "@/lib/nav";
import { plainStep } from "@/lib/plain";
import { agentLabel, isWorking } from "../monitor/model";
import { taskLine } from "../tasks/words";

/** More workers than this are only counted. */
const WORKERS = 4;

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

function Line({ a }: { a: Agent }) {
  const name = a.is_main ? tx("Main agent") : agentLabel(a);
  return (
    <li className="flex min-w-0 items-baseline gap-2">
      {!a.is_main && <CornerDownRight className="size-3 shrink-0 self-center text-ink-3" aria-hidden />}
      <span className="max-w-[45%] shrink-0 truncate font-medium" title={name}>{name}</span>
      <span className="min-w-0 truncate text-ink-3" title={doing(a)}>{doing(a)}</span>
    </li>
  );
}

/** One card per task that runs: how long, what it does, and who works on it. */
export function RunningCards({ tasks, place }: { tasks: Task[]; place: (id: string) => ReactNode }) {
  const to = useTo();
  const { team, step } = useTeams(useWhere(), tasks);
  return (
    <ul className="grid gap-3 md:grid-cols-2">
      {tasks.map((t) => {
        const all = team.get(t.id) ?? [];
        const main = all.filter((a) => a.is_main), workers = all.filter((a) => !a.is_main);
        const shown = [...main, ...workers.slice(0, WORKERS)];
        const more = Math.max(t.active_agent_count, all.length) - shown.length;
        const stage = step.get(t.id)?.current_stage;
        const line = taskLine(t, undefined, step.get(t.id)?.activity);
        return (
          <li key={t.id} className="relative min-w-0 rounded-lg border bg-surface p-4 hover:border-line-strong">
            <div className="flex items-baseline gap-2">
              <Link to={to(`/tasks/${t.id}`)} title={t.title} className="line-clamp-2 min-w-0 font-semibold [overflow-wrap:anywhere] after:absolute after:inset-0">{t.title}</Link>
              {t.simulated && <SimulatedBadge />}
              <span className="tnum ml-auto shrink-0 text-sm text-ink-3"><Duration from={t.started_at ?? t.created_at} running /></span>
            </div>
            <p className="mt-1 flex min-w-0 items-center gap-2 text-sm"><Status status={t.status} basis={t.status_basis} reason={t.status_reason} compact className="relative" /><span className="truncate text-ink-2" title={line}>{stage ? `${tr(stage)} · ${line}` : line}</span></p>
            {shown.length > 0 && (
              <ul aria-label={tx("Agents at work")} className="mt-2 space-y-1 border-t pt-2 text-sm">
                {shown.map((a) => <Line key={a.id} a={a} />)}
                {more > 0 && <li className="text-ink-3">{tx("+{0} more", more)}</li>}
              </ul>
            )}
            <p className="mt-1 truncate text-xs text-ink-3 empty:hidden">{place(t.workspace_id)}</p>
          </li>
        );
      })}
    </ul>
  );
}
