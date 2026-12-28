import { ChartGantt, Kanban, ListChecks, ListTree, Network, Plus, Rows3, Workflow } from "lucide-react";
import { useCallback, useState } from "react";
import type { Task } from "@/api/types";
import { useIsAdmin, useTasks } from "@/api/queries";
import { Page, PageHeader } from "@/components/layout";
import { Empty } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Segmented, Select } from "@/components/ui/controls";
import { ClearFilters, MultiFilter, ProviderFilter, RangeFilter, RepositoryFilter, statusOptions, UrlSearch } from "@/features/filters";
import { usePlaces } from "@/features/shell/place";
import { Board, columnStatus } from "@/features/task-list/board";
import { ActiveFilters, FilterMenu } from "@/features/task-list/filter-bar";
import { DependencyGraph, TaskTimeline } from "@/features/task-list/graphs";
import { GroupBar } from "@/features/task-list/group-bar";
import { GROUPS, isGuess, MAIN, type Show } from "@/features/task-list/groups";
import { More } from "@/features/task-list/more";
import { TaskList, type Group } from "@/features/task-list/list";
import { Tree } from "@/features/task-list/tree";
import { WorkflowView } from "@/features/task-list/workflows";
import { priorityName } from "@/lib/format";
import { useFilters, useMedia } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { useWhere } from "@/lib/nav";
import { columnOf, ORIGINS, TASK_COLUMNS, TASK_STATUSES } from "@/lib/status";
import { shownStatus, useNeeds } from "@/features/inbox/needs";
import { useUi } from "@/stores/ui";

export { TaskCard } from "@/features/task-list/board";

const LAYOUTS = [
  { value: "list", label: tx("List"), icon: Rows3 }, { value: "board", label: tx("Board"), icon: Kanban }, { value: "tree", label: tx("Tree"), icon: ListTree },
  { value: "graph", label: tx("Dependencies"), icon: Network }, { value: "workflow", label: tx("Workflow"), icon: Workflow }, { value: "timeline", label: tx("Timeline"), icon: ChartGantt },
] as const;
type Layout = (typeof LAYOUTS)[number]["value"];
const SWITCH: Layout[] = ["list", "board"];
/** From here on there is room to show every choice; below it the rarer ones are in menus. */
const WIDE = "(min-width: 1280px)";
type By = "status" | "priority" | "project" | "workspace" | "origin" | "provider";
const BY: Record<By, string> = { status: tx("By status"), priority: tx("By priority"), project: tx("By project"), workspace: tx("By workspace"), origin: tx("By origin"), provider: tx("By provider") };
const PARAMS = ["q", "status", "tag", "origin", "provider", "repository", "range"];

export default function TasksPage() {
  const { get, set } = useFilters();
  const admin = useIsAdmin();
  const create = useUi((s) => s.openCreateTask);
  const where = useWhere();
  // Checkboxes and details of every row, for those who cannot or do not want to hover.
  const [selecting, setSelecting] = useState(false);
  const layout: Layout = LAYOUTS.find((v) => v.value === get("view"))?.value ?? "list";
  const filtered = PARAMS.some((p) => get(p));
  // Links from before the groups existed meant all tasks that fit the filter.
  const usual: Show = get("view") === "table" && filtered ? "all" : "tracked";
  const asked = get("show");
  const show: Show = asked && Object.hasOwn(GROUPS, asked) ? (asked as Show) : usual;
  const paged = useTasks({ view: show === "all" ? undefined : show, ...where, repository_id: get("repository"), provider: get("provider"), status: get("status"), origin: get("origin"), tag: get("tag"), q: get("q"), range: get("range") }, 200, layout !== "graph");
  const by = (Object.keys(BY) as By[]).find((g) => g === get("group"));
  // The mixed group reads best by state. The others hold one kind of task each.
  const listBy = by ?? (["focus", "tracked"].includes(show) ? "status" : undefined);
  const groupOf = useGroup((layout === "board" ? by : listBy) ?? "status");

  const choose = (v: Show) => set({ show: v === usual ? undefined : v });
  // Only an old table link needs the group spelled out, because its view decides which group is the usual one.
  const open = (v: Layout) => set({ view: v === "list" ? undefined : v, ...(usual !== "tracked" && { show }) });
  const wide = useMedia(WIDE);
  const selectable = admin && layout === "list";
  const filters = layout !== "graph" && (
    <>
      <MultiFilter param="status" label={tx("Status")} options={statusOptions(TASK_STATUSES)} status />
      <MultiFilter param="origin" label={tx("Origin")} options={Object.entries(ORIGINS).map(([value, o]) => ({ value, label: o.label }))} />
      <RepositoryFilter /><ProviderFilter /><RangeFilter />
      {(layout === "board" || layout === "list") && <Select size="sm" label={tx("Group by")} clearable placeholder={layout === "board" || listBy ? tx("By status") : tx("No grouping")} value={by} onChange={(v) => set({ group: v })} options={Object.entries(BY).map(([value, label]) => ({ value, label }))} />}
    </>
  );
  const everywhere = filtered && show !== "all" && <Button onClick={() => set({ show: "all" })}>{tx("Search in all tasks")}</Button>;
  const empty = (
    <Empty icon={ListChecks} title={filtered ? tx("No tasks match") : tx("Nothing here")} className="h-full" action={filtered ? <>{everywhere}<ClearFilters params={PARAMS} /></> : show === "tracked" && admin ? <Button variant="primary" onClick={() => create()}><Plus />{tx("New task")}</Button> : undefined}>
      {filtered ? tx("Nothing in “{0}” fits the filter.", GROUPS[show].label) : GROUPS[show].empty}
    </Empty>
  );
  return (
    <Page>
      {/* List and board are equals. On a narrow screen a rarer view joins the switch while it is shown. */}
      <PageHeader title={tx("Tasks")} actions={
        <Segmented<Layout> label={tx("View")} value={layout} onChange={(v) => open(v)}
          options={LAYOUTS.filter((l) => wide || SWITCH.includes(l.value) || l.value === layout).map((l) => ({ value: l.value, title: l.label, label: <><l.icon />{l.label}</> }))} />
      }>
        {layout === "graph" ? <p className="text-sm text-ink-3">{tx("All tasks that depend on each other. Arrows go from a task to the one that waits for it.")}</p> : <GroupBar value={show} where={where} onChange={choose} />}
        <span className="ml-auto flex flex-wrap items-center gap-2 max-sm:w-full max-sm:flex-nowrap">
          {layout !== "graph" && <UrlSearch placeholder={tx("Search tasks")} className="w-56 max-sm:min-w-0 max-sm:flex-1" />}
          {!wide && filters && <FilterMenu>{filters}</FilterMenu>}
          <More show={show} onShow={choose} layouts={wide ? [] : LAYOUTS.filter((l) => !SWITCH.includes(l.value)).map((l) => ({ value: l.value, label: l.label, icon: <l.icon /> }))} layout={layout} onLayout={(v) => open(v as Layout)} where={where} selecting={selecting} onSelecting={!wide && selectable ? setSelecting : undefined} />
        </span>
        {wide && filters && (
          <div role="group" aria-label={tx("Filter")} className="flex basis-full flex-wrap items-center gap-2">
            {filters}
            {selectable && <Button variant="ghost" className="ml-auto" aria-pressed={selecting} onClick={() => setSelecting(!selecting)}><ListChecks />{tx("Select several")}</Button>}
          </div>
        )}
        {layout !== "graph" && <ActiveFilters />}
        {!MAIN.includes(show) && layout !== "graph" && <p className="basis-full text-sm text-ink-3">{GROUPS[show].help}</p>}
      </PageHeader>
      <div className="flex min-h-0 flex-1 flex-col">
        {layout === "board" ? <Board paged={paged} hide={show === "focus" ? isGuess : undefined} groupOf={groupOf} byStatus={!by || by === "status"} empty={empty} />
          : layout === "tree" ? <Tree paged={paged} empty={empty} />
          : layout === "graph" ? <DependencyGraph where={where} />
          : layout === "workflow" ? <WorkflowView paged={paged} more={show !== "all" && <Button onClick={() => set({ show: "all" })}>{tx("Look in all tasks")}</Button>} />
          : layout === "timeline" ? <TaskTimeline paged={paged} empty={empty} />
          : <TaskList key={show} paged={paged} groupOf={listBy ? groupOf : undefined} selecting={selecting} onSelectingDone={() => setSelecting(false)} empty={empty} />}
      </div>
    </Page>
  );
}

function useGroup(by: By): (t: Task) => Group {
  const places = usePlaces();
  const needs = useNeeds();
  return useCallback((t: Task) => {
    if (by === "status") { const c = columnOf(shownStatus(t, needs)); return { id: c.id, label: c.label, order: TASK_COLUMNS.indexOf(c), status: columnStatus(c) }; }
    if (by === "priority") return { id: String(t.priority), label: priorityName(t.priority), order: -t.priority };
    if (by === "project") return { id: t.project_id ?? "none", label: places.project(t.project_id) ?? tx("No project"), order: t.project_id ? 0 : 1 };
    if (by === "workspace") return { id: t.workspace_id, label: places.workspace(t.workspace_id) ?? "", order: 0 };
    if (by === "origin") return { id: t.origin, label: ORIGINS[t.origin]?.label ?? t.origin, order: Object.keys(ORIGINS).indexOf(t.origin) };
    return { id: t.provider ?? "none", label: places.provider(t.provider) ?? tx("No provider"), order: t.provider ? 0 : 1 };
  }, [by, places, needs]);
}
