import { Hand, Workflow } from "lucide-react";
import { useState, type ReactNode } from "react";
import { Link } from "react-router";
import type { StageTask, Task } from "@/api/types";
import { useTask, type Paged } from "@/api/queries";
import { Empty, ErrorState, RowSkeleton, Skeleton } from "@/components/states";
import { SimulatedBadge, Status, StatusIcon } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { tr, tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { statusMeta } from "@/lib/status";
import { Place } from "../shell/place";

const AT_ONCE = 15; // the stages of each task are a request of their own

/** Tasks that are worked on in stages, with the state of each stage. */
export function WorkflowView({ paged, more }: { paged: Paged<Task>; more?: ReactNode }) {
  const [n, setN] = useState(AT_ONCE);
  if (!paged.data) return paged.error ? <ErrorState error={paged.error} retry={() => void paged.refetch()} /> : <RowSkeleton rows={8} />;
  const rows = paged.rows.filter((t) => t.workflow);
  if (!rows.length) return <Empty icon={Workflow} title={tx("No task with a workflow here")} className="h-full" action={more}>{tx("Choose a way of working when you create a task. Its stages, such as plan, build and review, are then shown here.")}</Empty>;
  return (
    <div className="min-h-0 flex-1 overflow-y-auto p-4">
      <ul className="max-w-400 space-y-3">{rows.slice(0, n).map((t) => <FlowRow key={t.id} t={t} />)}</ul>
      {(rows.length > n || paged.hasNextPage) && <div className="p-3 text-center"><Button disabled={paged.isFetchingNextPage} onClick={() => { setN(n + AT_ONCE); if (rows.length <= n + AT_ONCE && paged.hasNextPage) void paged.fetchNextPage(); }}>{tx("Load more")}</Button></div>}
    </div>
  );
}

function FlowRow({ t }: { t: Task }) {
  const to = useTo();
  const q = useTask(t.id);
  return (
    <li className="rounded-lg border bg-surface p-4">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <Link to={to(`/tasks/${t.id}`)} title={t.title} className="min-w-0 truncate text-md font-semibold hover:underline">{t.title}</Link>
        {t.simulated && <SimulatedBadge />}
        <span className="text-sm"><Status status={t.status} basis={t.status_basis} reason={t.status_reason} /></span>
        <span className="ml-auto flex items-center gap-3 text-xs text-ink-3"><span className="flex items-center gap-1"><Workflow className="size-3.5" aria-hidden />{tr(t.workflow)}</span><RelTime at={t.last_activity_at} className="tnum" /></span>
      </div>
      <Place of={t} className="mt-0.5" />
      <div className="mt-3">
        {q.data ? <Stages stages={q.data.stages} task={t.id} /> : q.error ? <ErrorState error={q.error} retry={() => void q.refetch()} className="py-2" /> : <Skeleton className="h-12 w-full" />}
      </div>
    </li>
  );
}

function Stages({ stages, task }: { stages: StageTask[]; task: string }) {
  const to = useTo();
  return (
    <ol aria-label={tx("Stages")} className="flex gap-1.5 overflow-x-auto">
      {stages.map((s) => {
        const m = statusMeta(s.status);
        const waits = s.status === "WAITING_FOR_USER" || s.status === "WAITING_FOR_APPROVAL";
        // Before its turn a stage is "blocked" by the one before it, which is no problem.
        const label = s.status === "BLOCKED" || s.status === "READY" ? tx("Not its turn yet") : m.label;
        return (
          <li key={s.id} className="min-w-36 flex-1">
            <Link to={to(`/tasks/${task}`, { stage: s.id })} className={cn("block rounded-md border px-2.5 py-1.5 hover:bg-hover", waits && "border-warn/60", m.tone === "run" && "border-run/60", m.tone === "err" && "border-err/60")}>
              <span className="flex items-center gap-1.5 font-medium"><StatusIcon status={s.status === "BLOCKED" ? "READY" : s.status} /><span className="truncate"><span className="tnum text-ink-3">{s.stage?.index}. </span>{tr(s.stage?.name)}</span>{s.stage?.gate && <Hand className="ml-auto size-3.5 shrink-0 text-ink-3" aria-label={tx("You approve the result of this stage")} />}</span>
              <span className="block truncate text-xs text-ink-3">{label}</span>
            </Link>
          </li>
        );
      })}
    </ol>
  );
}
