import { ChevronRight } from "lucide-react";
import { useState, type ReactNode } from "react";
import { Link } from "react-router";
import type { Task } from "@/api/types";
import { useTasks, type Paged } from "@/api/queries";
import { ErrorState, RowSkeleton } from "@/components/states";
import { SimulatedBadge } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { TaskStatus } from "../inbox/needs";
import { Priority } from "./list";

/** Roots come from the list; children are loaded when a branch is opened. */
export function Tree({ paged, empty }: { paged: Paged<Task>; empty: ReactNode }) {
  if (!paged.data) return paged.error ? <ErrorState error={paged.error} retry={() => void paged.refetch()} /> : <RowSkeleton rows={12} />;
  const have = new Set(paged.rows.map((t) => t.id));
  const roots = paged.rows.filter((t) => !t.parent_task_id || !have.has(t.parent_task_id));
  if (!roots.length) return <>{empty}</>;
  return (
    <div className="min-h-0 flex-1 overflow-y-auto bg-surface">
      <ul role="tree" aria-label={tx("Tasks")}>{roots.map((t) => <TreeRow key={t.id} t={t} depth={0} />)}</ul>
      {paged.hasNextPage && <div className="p-3 text-center"><Button size="sm" onClick={() => void paged.fetchNextPage()}>{tx("Load more")}</Button></div>}
    </div>
  );
}
function TreeRow({ t, depth }: { t: Task; depth: number }) {
  const [open, setOpen] = useState(depth === 0 && t.child_count > 0 && t.child_count <= 20);
  const to = useTo();
  const kids = useTasks({ parent_id: t.id }, 200, open && t.child_count > 0);
  return (
    <li role="treeitem" aria-expanded={t.child_count ? open : undefined} aria-level={depth + 1} aria-selected={false}>
      <div className="flex h-8 items-center gap-2 border-b pr-4 hover:bg-hover" style={{ paddingLeft: 12 + depth * 20 }}>
        {t.child_count ? <button type="button" aria-label={open ? tx("Collapse") : tx("Expand")} onClick={() => setOpen(!open)} className="rounded-sm text-ink-3 hover:text-ink"><ChevronRight className={cn("size-3.5 transition-transform", open && "rotate-90")} /></button> : <span className="w-3.5" />}
        <Link to={to(`/tasks/${t.id}`)} className="min-w-0 truncate font-medium hover:underline">{t.title}</Link>
        {t.simulated && <SimulatedBadge />}<Priority p={t.priority} />
        {t.child_count > 0 && <span className="tnum shrink-0 text-xs text-ink-3">{t.child_done_count} {tx("of")} {t.child_count} {tx("done")}</span>}
        <span className="ml-auto flex shrink-0 items-center gap-4"><span className="w-40 text-sm max-md:hidden"><TaskStatus t={t} /></span><RelTime at={t.last_activity_at} className="tnum w-16 text-right text-ink-2" /></span>
      </div>
      {open && t.child_count > 0 && (kids.data ? <ul role="group">{kids.rows.map((k) => <TreeRow key={k.id} t={k} depth={depth + 1} />)}</ul> : kids.error ? <ErrorState error={kids.error} retry={() => void kids.refetch()} className="py-3" /> : <RowSkeleton rows={Math.min(3, t.child_count)} />)}
    </li>
  );
}
