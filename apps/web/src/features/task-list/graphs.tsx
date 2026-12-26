import { useMemo, type ReactNode } from "react";
import { Link, useNavigate } from "react-router";
import type { Task } from "@/api/types";
import { useTaskGraph, type Paged, type Where } from "@/api/queries";
import { ErrorState, Gate, RowSkeleton } from "@/components/states";
import { Button } from "@/components/ui/button";
import { tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { isLive } from "@/lib/status";
import type { TraceSpan } from "@/lib/trace";
import { TaskGraphView } from "../tasks/task-graph";
import { TraceViewer } from "../trace/trace-viewer";

export function DependencyGraph({ where }: { where: Where }) {
  const q = useTaskGraph(where);
  const navigate = useNavigate();
  const to = useTo();
  return <div className="min-h-0 flex-1"><Gate q={q}>{(g) => <TaskGraphView key={`${where.workspace_id}|${where.project_id}`} tasks={g.tasks} dependencies={g.dependencies} truncated={g.truncated} onOpen={(id) => void navigate(to(`/tasks/${id}`))} />}</Gate></div>;
}

/** Tasks as spans. Tasks that never started have no place on a time axis, and that is said. */
export function TaskTimeline({ paged, empty }: { paged: Paged<Task>; empty: ReactNode }) {
  const to = useTo();
  const { spans, waiting } = useMemo(() => {
    const started = paged.rows.filter((t) => t.started_at);
    return {
      waiting: paged.rows.length - started.length,
      spans: started.map<TraceSpan>((t) => ({ id: t.id, ref_id: t.id, parent_id: t.parent_task_id, kind: "task", name: t.title, detail: t.status_reason, status: t.status, started_at: t.started_at ?? t.created_at, ended_at: t.completed_at ?? (isLive(t.status) ? null : t.last_activity_at), estimated_end: !t.completed_at && !isLive(t.status) })),
    };
  }, [paged.rows]);
  if (!paged.data) return paged.error ? <ErrorState error={paged.error} retry={() => void paged.refetch()} /> : <RowSkeleton rows={12} />;
  if (!paged.rows.length) return <>{empty}</>;
  return (
    <>
      <div className="min-h-0 flex-1"><TraceViewer spans={spans} emptyText={tx("None of these tasks has started.")} renderDetail={(s) => <Button asChild size="sm"><Link to={to(`/tasks/${s.id}`)}>{tx("Open task")}</Link></Button>} /></div>
      {(waiting > 0 || paged.hasNextPage) && <p className="flex h-8 shrink-0 items-center gap-2 border-t bg-surface px-4 text-sm text-ink-3">{waiting > 0 && tx("{0} tasks have not started and are not drawn.", waiting)}{paged.hasNextPage && <Button size="sm" onClick={() => void paged.fetchNextPage()}>{tx("Load older tasks")}</Button>}</p>}
    </>
  );
}
