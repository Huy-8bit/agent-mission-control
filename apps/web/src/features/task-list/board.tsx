import { useMemo, type ReactNode } from "react";
import { Link } from "react-router";
import type { Task } from "@/api/types";
import type { Paged } from "@/api/queries";
import { ErrorState, Skeleton } from "@/components/states";
import { SimulatedBadge, StatusIcon, TaskProgress } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { MAIN_COLUMNS, TASK_COLUMNS } from "@/lib/status";
import { TaskPill, useNeeds } from "../inbox/needs";
import { StatusMenu } from "../tasks/actions";
import { Place } from "../shell/place";
import { taskLine } from "../tasks/words";
import { Crew, Priority, type Group } from "./list";

const EACH = 50;

/** The state whose icon and colour stand for a column. */
export const columnStatus = (c: { id: string; statuses: string[] }) => (c.id === "running" ? "RUNNING" : c.statuses[0]);

export function Board({ paged, hide, groupOf, byStatus, empty }: { paged: Paged<Task>; hide?: (t: Task) => boolean; groupOf: (t: Task) => Group; byStatus: boolean; empty: ReactNode }) {
  const to = useTo();
  const rows = useMemo(() => (hide ? paged.rows.filter((t) => !hide(t)) : paged.rows), [paged.rows, hide]);
  const hidden = paged.rows.length - rows.length;
  const columns = useMemo(() => {
    const m = new Map<string, Group & { tasks: Task[] }>();
    // The main columns stay in place when they are empty; rare ones appear when they are needed.
    if (byStatus) TASK_COLUMNS.forEach((c, order) => { if (MAIN_COLUMNS.includes(c.id)) m.set(c.id, { id: c.id, label: c.label, order, status: columnStatus(c), tasks: [] }); });
    for (const t of rows) {
      const g = groupOf(t);
      const c = m.get(g.id) ?? { ...g, tasks: [] };
      c.tasks.push(t);
      m.set(g.id, c);
    }
    return [...m.values()].sort((a, b) => a.order - b.order || a.label.localeCompare(b.label));
  }, [rows, groupOf, byStatus]);
  if (!paged.data) return paged.error ? <ErrorState error={paged.error} retry={() => void paged.refetch()} /> : <div className="flex gap-3 p-4" role="status" aria-label={tx("Loading")}>{[3, 2, 4, 1].map((n, i) => <div key={i} className="w-72 space-y-2">{Array.from({ length: n }, (_, j) => <Skeleton key={j} className="h-20 w-full" />)}</div>)}</div>;
  return (
    <>
      {rows.length ? (
        <div className="flex min-h-0 flex-1 gap-3 overflow-x-auto px-5 pt-2 pb-4 max-sm:snap-x max-sm:snap-mandatory">
          {columns.map((c) => (
            <section key={c.id} aria-label={c.label} className="flex max-w-100 min-w-56 flex-1 basis-0 flex-col rounded-xl bg-hover px-2 max-sm:min-w-[82%] max-sm:snap-start">
              <h2 className="flex h-10 shrink-0 items-center gap-2 px-1 text-sm font-semibold">{c.status && <StatusIcon status={c.status} className="animate-none" />}{c.label}<span className="tnum ml-auto font-normal text-ink-3">{c.tasks.length}</span></h2>
              <div className="min-h-0 flex-1 space-y-2 overflow-y-auto pb-2">
                {c.tasks.slice(0, EACH).map((t) => <TaskCard key={t.id} t={t} status={!byStatus} />)}
                {c.tasks.length > EACH && <p className="px-1 text-sm text-ink-3">{tx("{0} more. The list shows all of them.", c.tasks.length - EACH)}</p>}
                {!c.tasks.length && <p className="rounded-md border border-dashed px-3 py-3 text-center text-sm text-ink-3">{tx("None")}</p>}
              </div>
            </section>
          ))}
        </div>
      ) : <div className="min-h-0 flex-1">{empty}</div>}
      {(hidden > 0 || paged.hasNextPage) && (
        <p className="flex min-h-9 shrink-0 flex-wrap items-center gap-x-3 gap-y-1 border-t bg-surface px-5 text-sm text-ink-3">
          {hidden > 0 && <span>{tx("{0} running tasks are only guessed from sessions and are left out here.", hidden)} <Link className="text-accent hover:underline" to={to("/tasks?view=board&show=running")}>{tx("Show what runs")}</Link></span>}
          {paged.hasNextPage && <Button size="sm" disabled={paged.isFetchingNextPage} onClick={() => void paged.fetchNextPage()}>{tx("Load more")}</Button>}
        </p>
      )}
    </>
  );
}

/** A column that is named after the state does not need the state on every card. */
export function TaskCard({ t, status = true }: { t: Task; status?: boolean }) {
  const to = useTo();
  const line = taskLine(t, useNeeds()?.get(t.id));
  return (
    <article className="group relative flex flex-col gap-1.5 rounded-lg border bg-surface p-3 shadow-card hover:border-line-strong">
      {status && <p className="relative z-1 flex"><TaskPill t={t} /></p>}
      <Link to={to(`/tasks/${t.id}`)} title={t.title} className="line-clamp-2 font-semibold [overflow-wrap:anywhere] after:absolute after:inset-0">{t.title}</Link>
      <p className="line-clamp-2 text-sm text-ink-2">{line}</p>
      <p className="flex flex-wrap items-center gap-x-3 gap-y-1 empty:hidden"><Crew t={t} />{!!t.progress?.value && <TaskProgress task={t} />}</p>
      <div className="flex items-center gap-2 border-t pt-2 text-xs text-ink-3"><Place of={t} />{t.simulated && <SimulatedBadge />}<Priority p={t.priority} /><span className="ml-auto shrink-0"><RelTime at={t.last_activity_at} className="tnum" /></span></div>
      <div className="absolute top-2 right-2 opacity-0 group-focus-within:opacity-100 group-hover:opacity-100 has-data-[state=open]:opacity-100"><StatusMenu task={t} size="sm" /></div>
    </article>
  );
}
