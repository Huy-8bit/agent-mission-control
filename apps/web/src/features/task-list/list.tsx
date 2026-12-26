import { Archive, ArchiveRestore, BadgeCheck, FolderKanban, X } from "lucide-react";
import { useMemo, useState, type ReactNode } from "react";
import { Link, useNavigate } from "react-router";
import { toast } from "sonner";
import type { Task } from "@/api/types";
import { useBulkTasks, useIsAdmin, useProjects, type Paged } from "@/api/queries";
import { ErrorState, RowSkeleton } from "@/components/states";
import { SimulatedBadge } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/controls";
import { Menu, MenuContent, MenuItem, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { priorityName } from "@/lib/format";
import { useFilters, useListKeys } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { isLive, statusMeta } from "@/lib/status";
import { useTo } from "@/lib/nav";
import { shownStatus, TaskStatus, useNeeds } from "../inbox/needs";
import { Place } from "../shell/place";
import { taskLine } from "../tasks/words";

export type Group = { id: string; label: string; order: number };

export function Priority({ p }: { p: number }) {
  if (p === 1) return null;
  return <span className={cn("shrink-0 rounded-sm border px-1 text-2xs", p >= 2 ? "border-line-strong font-medium text-ink" : "text-ink-3")}>{priorityName(p)}</span>;
}

// Selection, title with one sentence, time.
const COLS = "grid grid-cols-[20px_minmax(0,1fr)_auto] items-center gap-x-3";

export function TaskList({ paged, groupOf, under, selecting, onSelectingDone, empty }: {
  paged: Paged<Task>; groupOf?: (t: Task) => Group; /** The words above all rows, when there are no groups. */ under?: string;
  selecting?: boolean; onSelectingDone?: () => void; empty: ReactNode;
}) {
  const navigate = useNavigate();
  const to = useTo();
  const admin = useIsAdmin();
  const [marked, setMarked] = useState<ReadonlySet<string>>(new Set());
  const groups = useMemo(() => {
    if (!groupOf) return [{ id: "", label: "", order: 0, tasks: paged.rows }];
    const m = new Map<string, Group & { tasks: Task[] }>();
    for (const t of paged.rows) {
      const g = groupOf(t);
      const cur = m.get(g.id) ?? { ...g, tasks: [] };
      cur.tasks.push(t);
      m.set(g.id, cur);
    }
    return [...m.values()].sort((a, b) => a.order - b.order || a.label.localeCompare(b.label));
  }, [paged.rows, groupOf]);
  const rows = useMemo(() => groups.flatMap((g) => g.tasks), [groups]);
  // What left the list is no longer marked: nothing happens to a task that the person does not see.
  const chosen = rows.filter((t) => marked.has(t.id));
  const [active, setActive] = useListKeys(rows.length, (i) => { const t = rows[i]; if (t) void navigate(to(`/tasks/${t.id}`)); }, (i) => document.getElementById(`task-${rows[i]?.id}`)?.scrollIntoView({ block: "nearest" }));
  const mark = (ids: string[], on: boolean) => setMarked((old) => { const s = new Set(old); for (const id of ids) if (on) s.add(id); else s.delete(id); return s; });

  if (!paged.data) return paged.error ? <ErrorState error={paged.error} retry={() => void paged.refetch()} /> : <RowSkeleton rows={12} />;
  if (!rows.length) return <>{empty}</>;
  return (
    <div className="@container relative flex min-h-0 flex-1 flex-col">
      <div className="min-h-0 flex-1 overflow-y-auto bg-surface pb-16">
        {admin && (selecting || chosen.length > 0) && (
          <div className={cn(COLS, "sticky top-0 z-10 h-8 border-b bg-surface px-5 text-xs text-ink-3")}>
            <Checkbox aria-label={tx("Select all")} checked={chosen.length === rows.length ? true : chosen.length ? "indeterminate" : false} onCheckedChange={(v) => mark(rows.map((t) => t.id), v === true)} />
            <span>{tx("Select all")}</span>{selecting && <Button variant="ghost" size="sm" onClick={() => { setMarked(new Set()); onSelectingDone?.(); }}>{tx("Done")}</Button>}
          </div>
        )}
        {groups.map((g) => (
          <section key={g.id} aria-label={g.label || tx("Tasks")}>
            {groupOf && <h2 className={cn("sticky z-5", admin && (selecting || chosen.length > 0) ? "top-8" : "top-0", "flex h-8 items-center gap-2 border-b bg-bg px-5 text-sm font-semibold")}>{g.label}<span className="tnum text-xs font-normal text-ink-3">{g.tasks.length}</span></h2>}
            <ul aria-label={g.label || tx("Tasks")}>
              {g.tasks.map((t) => <Row key={t.id} t={t} under={groupOf ? g.label : under} details={!!selecting} active={rows[active]?.id === t.id} marked={marked.has(t.id)} onMark={admin ? (v) => mark([t.id], v) : undefined} onOpen={() => { setActive(rows.indexOf(t)); void navigate(to(`/tasks/${t.id}`)); }} />)}
            </ul>
          </section>
        ))}
        {paged.hasNextPage && <div className="p-3 text-center"><Button disabled={paged.isFetchingNextPage} onClick={() => void paged.fetchNextPage()}>{tx("Load more")}</Button></div>}
      </div>
      {chosen.length > 0 && <BulkBar tasks={chosen} onDone={() => setMarked(new Set())} />}
    </div>
  );
}

function Row({ t, under, details, active, marked, onMark, onOpen }: { t: Task; under?: string; details: boolean; active: boolean; marked: boolean; onMark?: (v: boolean) => void; onOpen: () => void }) {
  const to = useTo();
  const { set } = useFilters();
  const needs = useNeeds();
  const line = taskLine(t, needs?.get(t.id));
  // The state is named only where the words above do not say it already.
  const said = statusMeta(shownStatus(t, needs)).label === under;
  const team = isLive(t.status) && t.active_agent_count > 1 ? t.active_agent_count - 1 : 0;
  // Selecting shows everything, for touch screens too. Otherwise it appears with the pointer or the keyboard.
  const quiet = !details && "opacity-0 group-hover:opacity-100 group-focus-within:opacity-100";
  return (
    <li id={`task-${t.id}`} data-active={active || undefined} onClick={(e) => { if (!(e.target as HTMLElement).closest("a,button")) onOpen(); }}
      className={cn(COLS, "group cursor-pointer border-b px-5 py-2.5 [content-visibility:auto] [contain-intrinsic-size:auto_60px] hover:bg-hover data-active:bg-hover data-active:shadow-[inset_2px_0_0_var(--accent)]", marked && "bg-selected hover:bg-selected")}>
      {onMark ? <Checkbox aria-label={tx("Select “{0}”", t.title)} checked={marked} onCheckedChange={(v) => onMark(v === true)} className={cn(quiet, !details && "pointer-coarse:pointer-events-none", "data-[state=checked]:opacity-100")} /> : <span />}
      <div className="min-w-0">
        <p className="flex min-w-0 items-center gap-2"><Link to={to(`/tasks/${t.id}`)} title={t.title} className="truncate font-medium hover:underline">{t.title}</Link>{t.simulated && <SimulatedBadge />}{t.priority >= 2 && <Priority p={t.priority} />}</p>
        <p className="mt-0.5 flex min-w-0 items-center gap-2 text-sm max-sm:flex-wrap">
          <TaskStatus t={t} compact={said} className="shrink-0" />
          <span className="min-w-0 truncate text-ink-2 max-sm:max-w-[calc(100%-1.5rem)]" title={line}>{line}</span>
          {team > 0 && <span className="shrink-0 text-ink-3">· {tx("Main agent + {0} workers", team)}</span>}
          <span className={cn("ml-auto flex min-w-0 items-center justify-end gap-1.5", quiet, !details && "max-sm:hidden pointer-coarse:pointer-events-none")}>
            <Place of={t} />
            {t.tags.slice(0, 2).map((x) => <button key={x} type="button" title={tx("Show only this tag")} onClick={() => set({ tag: x })} className="shrink-0 rounded-sm bg-bg px-1 text-2xs text-ink-2 hover:text-ink">{x}</button>)}
          </span>
        </p>
      </div>
      <div className="self-start text-right text-sm text-ink-3"><RelTime at={t.last_activity_at} /></div>
    </li>
  );
}

/** What can be done to several tasks at once. Nothing here deletes or stops anything. */
function BulkBar({ tasks, onDone }: { tasks: Task[]; onDone: () => void }) {
  const all = useProjects().data ?? [];
  // A task goes to a project of its own workspace, so all of them must be from one.
  const home = tasks.every((t) => t.workspace_id === tasks[0]?.workspace_id) ? tasks[0]?.workspace_id : undefined;
  const projects = all.filter((p) => p.workspace_id === home);
  const bulk = useBulkTasks();
  const run = (action: "archive" | "unarchive" | "confirm", rows: Task[]) => bulk.mutate({ ids: rows.map((t) => t.id), action }, {
    onSuccess: (r) => { if (action === "archive" && r.changed < rows.length) toast.info(tx("{0} stay in the list, because an agent works on them", rows.length - r.changed)); onDone(); },
  });
  const found = tasks.filter((t) => !t.confirmed && (t.origin === "inferred" || t.origin === "discovered"));
  const shown = tasks.filter((t) => !t.archived), hidden = tasks.filter((t) => t.archived);
  const n = (rows: Task[]) => rows.length < tasks.length && <span className="tnum text-xs opacity-70">{rows.length}</span>;
  return (
    <div role="toolbar" aria-label={tx("Selected tasks")} className="absolute bottom-4 left-1/2 z-20 flex max-w-[calc(100%-2rem)] -translate-x-1/2 animate-fade flex-wrap items-center gap-2 rounded-lg bg-raised px-3 py-2 shadow-pop">
      <span className="tnum mr-1 text-sm font-medium">{tx("{0} selected", tasks.length)}</span>
      {found.length > 0 && <Tip content={tx("Mission Control then treats them like tasks that you made: they count, and they can ask for your attention.")}><Button size="lg" disabled={bulk.isPending} onClick={() => run("confirm", found)}><BadgeCheck />{tx("This is real work")}{n(found)}</Button></Tip>}
      {projects.length > 0 && (
        <Menu>
          <MenuTrigger asChild><Button size="lg" disabled={bulk.isPending}><FolderKanban />{tx("Move to project")}</Button></MenuTrigger>
          <MenuContent side="top">
            {projects.map((p) => <MenuItem key={p.id} onSelect={() => bulk.mutate({ ids: tasks.map((t) => t.id), action: "project", project_id: p.id }, { onSuccess: onDone })}><FolderKanban />{p.name}</MenuItem>)}
            {tasks.some((t) => t.project_id) && <><MenuSeparator /><MenuItem onSelect={() => bulk.mutate({ ids: tasks.map((t) => t.id), action: "project", project_id: null }, { onSuccess: onDone })}><X />{tx("No project")}</MenuItem></>}
          </MenuContent>
        </Menu>
      )}
      {shown.length > 0 && <Tip content={tx("Takes them out of the lists. Nothing is deleted.")}><Button size="lg" disabled={bulk.isPending} onClick={() => run("archive", shown)}><Archive />{tx("Archive")}{n(shown)}</Button></Tip>}
      {hidden.length > 0 && <Button size="lg" disabled={bulk.isPending} onClick={() => run("unarchive", hidden)}><ArchiveRestore />{tx("Bring back")}{n(hidden)}</Button>}
      <Button variant="ghost" size="icon" aria-label={tx("Clear the selection")} onClick={onDone}><X /></Button>
    </div>
  );
}
