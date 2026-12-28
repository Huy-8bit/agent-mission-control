import { Archive, ArchiveRestore, BadgeCheck, FolderKanban, Users, X } from "lucide-react";
import { useMemo, useState, type ReactNode } from "react";
import { Link, useNavigate } from "react-router";
import { toast } from "sonner";
import type { Task } from "@/api/types";
import { useBulkTasks, useIsAdmin, useProjects, type Paged } from "@/api/queries";
import { ErrorState, RowSkeleton } from "@/components/states";
import { SimulatedBadge, StatusIcon, TaskProgress } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/controls";
import { Menu, MenuContent, MenuItem, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { priorityName } from "@/lib/format";
import { useFilters, useListKeys } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { isLive } from "@/lib/status";
import { useTo } from "@/lib/nav";
import { TaskPill, useNeeds } from "../inbox/needs";
import { Place } from "../shell/place";
import { taskLine } from "../tasks/words";

export type Group = { id: string; label: string; order: number; /** The state that stands for a group of states. */ status?: string };

export function Priority({ p }: { p: number }) {
  if (p === 1) return null;
  return <span className={cn("shrink-0 rounded-sm border px-1 text-2xs", p >= 2 ? "border-line-strong font-medium text-ink" : "text-ink-3")}>{priorityName(p)}</span>;
}

/** How many work on it. Unknown or one alone says nothing. */
export function Crew({ t }: { t: Task }) {
  const workers = isLive(t.status) && t.active_agent_count > 1 ? t.active_agent_count - 1 : 0;
  const text = workers ? (workers === 1 ? tx("1 worker") : tx("{0} workers at work", workers)) : t.agent_count > 1 ? tx("{0} agents", t.agent_count) : null;
  if (!text) return null;
  return <span className="inline-flex shrink-0 items-center gap-1 text-xs text-ink-2"><Users className="size-3.5 text-ink-3" aria-hidden />{text}</span>;
}

// The box for selecting lies in the left margin, so that rows without one are not indented.
const BOX = "absolute top-3 left-0.5";

export function TaskList({ paged, groupOf, selecting, onSelectingDone, empty }: {
  paged: Paged<Task>; groupOf?: (t: Task) => Group;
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
          <div className="sticky top-0 z-10 flex h-9 items-center gap-3 border-b bg-surface px-6 text-xs text-ink-3">
            <Checkbox className="absolute left-0.5" aria-label={tx("Select all")} checked={chosen.length === rows.length ? true : chosen.length ? "indeterminate" : false} onCheckedChange={(v) => mark(rows.map((t) => t.id), v === true)} />
            <span>{tx("Select all")}</span>{selecting && <Button variant="ghost" size="sm" onClick={() => { setMarked(new Set()); onSelectingDone?.(); }}>{tx("Done")}</Button>}
          </div>
        )}
        {groups.map((g) => (
          <section key={g.id} aria-label={g.label || tx("Tasks")}>
            {groupOf && <h2 className={cn("sticky z-5", admin && (selecting || chosen.length > 0) ? "top-9" : "top-0", "flex h-9 items-center gap-2 border-b bg-bg px-6 text-sm font-semibold")}>{g.status && <StatusIcon status={g.status} className="animate-none" />}{g.label}<span className="tnum text-xs font-normal text-ink-3">{g.tasks.length}</span></h2>}
            <ul aria-label={g.label || tx("Tasks")}>
              {g.tasks.map((t) => <Row key={t.id} t={t} details={!!selecting} active={rows[active]?.id === t.id} marked={marked.has(t.id)} onMark={admin ? (v) => mark([t.id], v) : undefined} onOpen={() => { setActive(rows.indexOf(t)); void navigate(to(`/tasks/${t.id}`)); }} />)}
            </ul>
          </section>
        ))}
        {paged.hasNextPage && <div className="p-3 text-center"><Button disabled={paged.isFetchingNextPage} onClick={() => void paged.fetchNextPage()}>{tx("Load more")}</Button></div>}
      </div>
      {chosen.length > 0 && <BulkBar tasks={chosen} onDone={() => setMarked(new Set())} />}
    </div>
  );
}

function Row({ t, details, active, marked, onMark, onOpen }: { t: Task; details: boolean; active: boolean; marked: boolean; onMark?: (v: boolean) => void; onOpen: () => void }) {
  const to = useTo();
  const { set } = useFilters();
  const needs = useNeeds();
  const line = taskLine(t, needs?.get(t.id));
  // Selecting shows every box, for touch screens too. Otherwise it appears with the pointer or the keyboard.
  const quiet = !details && "opacity-0 group-hover:opacity-100 group-focus-within:opacity-100 pointer-coarse:pointer-events-none";
  return (
    <li id={`task-${t.id}`} data-active={active || undefined} onClick={(e) => { if (!(e.target as HTMLElement).closest("a,button")) onOpen(); }}
      className={cn("group relative flex cursor-pointer flex-col gap-1.5 border-b px-6 py-3 [content-visibility:auto] [contain-intrinsic-size:auto_68px] hover:bg-hover data-active:bg-hover data-active:shadow-[inset_2px_0_0_var(--accent)] @3xl:grid @3xl:grid-cols-[132px_minmax(0,1fr)_minmax(0,170px)_116px_84px_104px] @3xl:items-center @3xl:gap-x-3 @7xl:grid-cols-[132px_minmax(0,1fr)_minmax(0,320px)_140px_84px_104px]", marked && "bg-selected hover:bg-selected")}>
      {onMark && <Checkbox aria-label={tx("Select “{0}”", t.title)} checked={marked} onCheckedChange={(v) => onMark(v === true)} className={cn(BOX, quiet, "data-[state=checked]:opacity-100")} />}
      <div className="flex min-w-0"><TaskPill t={t} /></div>
      <div className="min-w-0">
        <p className="flex min-w-0 items-center gap-2"><Link to={to(`/tasks/${t.id}`)} title={t.title} className="truncate font-medium hover:underline">{t.title}</Link>{t.simulated && <SimulatedBadge />}{t.priority >= 2 && <Priority p={t.priority} />}
          {t.tags.slice(0, 2).map((x) => <button key={x} type="button" title={tx("Show only this tag")} onClick={() => set({ tag: x })} className="shrink-0 rounded-sm bg-hover px-1 text-2xs text-ink-2 hover:text-ink max-sm:hidden">{x}</button>)}
        </p>
        <p className="truncate text-sm text-ink-2" title={line}>{line}</p>
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 @3xl:contents">
        <span className="flex min-w-0"><Place of={t} /></span>
        <span className="flex min-w-0"><Crew t={t} /></span>
        <span className="flex min-w-0"><TaskProgress task={t} /></span>
        <span className="ml-auto text-sm text-ink-3 @3xl:text-right"><RelTime at={t.last_activity_at} /></span>
      </div>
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
