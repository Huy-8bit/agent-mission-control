import { GitFork, LayoutGrid, ListFilter, PanelRightClose, PanelRightOpen, Table2, X } from "lucide-react";
import { useCallback, useMemo } from "react";
import { useNavigate } from "react-router";
import { useAgent, useGraph, useSessions, useTask } from "@/api/queries";
import type { Agent, Graph } from "@/api/types";
import { Page, PageHeader } from "@/components/layout";
import { Empty, Gate, RowSkeleton } from "@/components/states";
import { SimulatedBadge } from "@/components/status";
import { Button } from "@/components/ui/button";
import { Segmented, Select, Switch } from "@/components/ui/controls";
import { Popover, PopoverContent, PopoverTrigger, Tip } from "@/components/ui/overlay";
import { Panel, PanelGroup, ResizeHandle } from "@/components/ui/resizable";
import { ClearFilters, MultiFilter, ProviderFilter, statusOptions, UrlSearch } from "@/features/filters";
import { AgentGraph } from "@/features/graph/agent-graph";
import { AgentCards } from "@/features/monitor/cards";
import { HowItWorks } from "@/features/library/how-it-works";
import { AgentInspector } from "@/features/monitor/inspector";
import { agentLabel, isWorking, matchAgents, placesOf, sessionLabel, type GroupBy } from "@/features/monitor/model";
import { useWaitingAgents } from "@/features/monitor/status";
import { AgentTable } from "@/features/monitor/table";
import { useWide } from "@/features/monitor/use-wide";
import { AgentDrawer } from "@/features/panels/agent-detail";
import { TaskPicker } from "@/features/tasks/pickers";
import { useFilters, useStored } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { useTo, useWhere } from "@/lib/nav";

const VIEWS = ["graph", "cards", "table"] as const;
type View = (typeof VIEWS)[number];
/** Narrower than this, the inspector lies over the page and not beside it. */
const WIDE = 960;

export default function AgentsPage() {
  const { get, set } = useFilters();
  const where = useWhere();
  const { workspace_id } = where;
  const session_id = get("session");
  const task_id = get("task");
  const view: View = VIEWS.find((v) => v === get("view")) ?? "cards";
  const by: GroupBy = get("group") === "workspace" && !workspace_id ? "workspace" : get("group") === "status" && view !== "graph" ? "status" : "task";
  const narrowed = !!(session_id ?? task_id);
  // Whoever looks at one task or one session wants to see all of it.
  const finished = get("finished") ? get("finished") === "on" : narrowed;
  const sessions = useSessions(where, 100);
  const task = useTask(task_id).data;
  const q = useGraph(narrowed ? { session_id, task_id } : { ...where, active: finished ? undefined : true, limit: 500 });
  const known = sessions.rows.some((s) => s.id === session_id);
  const selected = get("agent");
  const select = useCallback((id: string | undefined) => set({ agent: id }), [set]);

  const [box, wide] = useWide(WIDE);
  // What is chosen under "Filter" is counted on the button, so it is never on unnoticed.
  const on = ["status", "session", "task", "provider", "finished", "group"].filter((p) => get(p)).length;

  return (
    <Page>
      <PageHeader title={tx("Agent monitor")} intro={tx("Who works now, on what, for which task, and what came out of it.")}
        actions={<Segmented<View> label={tx("Show as")} value={view} onChange={(v) => set({ view: v === "cards" ? undefined : v })} options={[{ value: "cards", label: <><LayoutGrid />{tx("Cards")}</> }, { value: "table", label: <><Table2 />{tx("Table")}</> }, { value: "graph", label: <><GitFork />{tx("Graph")}</> }]} />}>
        <UrlSearch placeholder={tx("Find an agent")} className="w-48" />
        <Popover>
          <PopoverTrigger asChild><Button className="bg-surface font-normal"><ListFilter className="text-ink-3" />{tx("Filter")}{on > 0 && <span className="tnum rounded-full bg-ink-2 px-1.5 text-2xs font-semibold text-bg">{on}</span>}</Button></PopoverTrigger>
          <PopoverContent align="start" className="flex w-72 flex-col gap-2 p-3 [&_button:not([role=switch])]:max-w-none [&_button:not([role=switch])]:justify-start">
            <Select size="sm" label={tx("Group by")} value={by} onChange={(v) => set({ group: v === "task" ? undefined : v })}
              options={[{ value: "task", label: tx("By task") }, ...(workspace_id ? [] : [{ value: "workspace", label: tx("By workspace") }]), ...(view === "graph" ? [] : [{ value: "status", label: tx("By status") }])]} />
            <TaskPicker workspace={workspace_id} onPick={(id) => set({ task: id, session: undefined, agent: undefined })} trigger={<Button className="max-w-56 bg-surface font-normal"><span className="truncate">{task_id ? (task?.title ?? tx("Selected task")) : tx("Any task")}</span></Button>} />
            {task_id && <Button variant="ghost" size="iconSm" aria-label={tx("All tasks")} onClick={() => set({ task: undefined })}><X /></Button>}
            <Select size="sm" clearable label={tx("Session")} placeholder={tx("All sessions")} className="max-w-52" value={session_id} onChange={(v) => set({ session: v, task: undefined, agent: undefined })}
              options={[...(session_id && !known ? [{ value: session_id, label: tx("Selected session") }] : []), ...sessions.rows.map((s) => ({ value: s.id, label: sessionLabel(s) }))]} />
            <MultiFilter param="status" label={tx("Status")} status options={statusOptions(["RUNNING", "IDLE", "COMPLETED", "FAILED", "CANCELLED", "UNKNOWN"])} />
            <ProviderFilter />
            <label className="flex h-7 cursor-pointer items-center gap-2 text-sm"><Switch checked={finished} onCheckedChange={(v) => set({ finished: v === narrowed ? undefined : v ? "on" : "off" })} />{tx("Show finished agents")}</label>
          </PopoverContent>
        </Popover>
        <ClearFilters params={["q", "status", "session", "task", "provider", "finished", "group"]} />
      </PageHeader>
      <div ref={box} className="min-h-0 flex-1">
        <PanelGroup direction="horizontal" autoSaveId="amc.monitor">
          <Panel id="agents" order={1} minSize={35} className="min-w-0">
            <Gate q={q} skeleton={<RowSkeleton rows={12} />}>
              {(g) => <Agents key={`${workspace_id}|${where.project_id}|${session_id}|${task_id}`} g={g} view={view} by={by} finished={finished} selected={selected} onSelect={select} />}
            </Gate>
          </Panel>
          {wide && selected && <Inspector id={selected} onAgent={select} />}
        </PanelGroup>
      </div>
      {!wide && <AgentDrawer id={selected} onClose={() => select(undefined)} onAgent={select} />}
    </Page>
  );
}

function Agents({ g, view, by, finished, selected, onSelect }: { g: Graph; view: View; by: GroupBy; finished: boolean; selected?: string; onSelect: (id: string | undefined) => void }) {
  const { get, set } = useFilters();
  const navigate = useNavigate();
  const to = useTo();
  const text = get("q"), status = get("status"), provider = get("provider");
  const matches = useMemo(() => matchAgents(g, { q: text, statuses: status?.split(","), provider }), [g, text, status, provider]);
  const place = useMemo(() => placesOf(g), [g]);
  const waiting = useWaitingAgents(useWhere());
  // Whoever asks for a status means it, also when it is one of an agent that has finished.
  const shown = useMemo(() => g.agents.filter((a) => (matches ? matches.has(a.id) && (finished || !!status || isWorking(a)) : finished || isWorking(a))), [g, matches, finished, status]);
  const showFinished = () => set({ finished: "on" });
  const hidden = matches ? 0 : g.agents.length - shown.length;
  const failed = hidden ? g.agents.filter((a: Agent) => a.status === "FAILED" && !isWorking(a)).length : 0;

  if (matches && !matches.size) return <Empty icon={GitFork} className="h-full" title={tx("No agent matches")}>{tx("Remove a filter, or show finished agents too.")}</Empty>;
  if (view === "graph") {
    return <AgentGraph graph={g} matches={matches} finished={finished} by={by === "workspace" ? "workspace" : "task"} selected={selected} onShowFinished={showFinished}
      onSelect={(s) => { if (s?.kind === "session") void navigate(to(`/sessions/${s.id}`)); else onSelect(s?.id); }} />;
  }
  const List = view === "cards" ? AgentCards : AgentTable;
  return (
    <div className="flex h-full min-h-0 flex-col">
      {hidden > 0 && !finished && (
        <p className="flex min-h-8 shrink-0 items-center gap-2 border-b bg-surface px-4 text-sm text-ink-3">
          <span className="tnum">{tx("{0} finished agents are hidden.", hidden)}{failed > 0 && <span className="text-err"> {tx("{0} of them failed.", failed)}</span>}</span>
          <Button size="sm" variant="ghost" onClick={showFinished}>{tx("Show them")}</Button>
        </p>
      )}
      <div className="flex min-h-0 flex-1 flex-col">
        {shown.length ? <List agents={shown} place={place} by={by} waiting={waiting} selected={selected} onSelect={onSelect} />
          : <Quiet title={g.agents.length ? tx("No agent is working now") : tx("No agents here")} />}
      </div>
    </div>
  );
}

/** Nothing to watch is normal. It says what will be seen here, and when. */
function Quiet({ title }: { title: string }) {
  return (
    <div className="h-full overflow-y-auto p-4">
      <Empty icon={GitFork} title={title}>{tx("Agents appear here as soon as a session or a task starts one.")}</Empty>
      <HowItWorks className="mx-auto max-w-240" />
    </div>
  );
}

/** Beside the agents. It can be made small without losing the choice. */
function Inspector({ id, onAgent }: { id: string; onAgent: (id: string | undefined) => void }) {
  const q = useAgent(id);
  const [open, setOpen] = useStored("amc.monitor.inspector", true);
  const name = q.data ? agentLabel(q.data) : tx("Agent");
  if (!open) {
    return (
      <aside aria-label={tx("Details")} className="flex w-9 shrink-0 flex-col items-center gap-2 border-l bg-surface py-1.5">
        <Tip content={tx("Show the details of {0}", name)} side="left"><Button variant="ghost" size="iconSm" aria-label={tx("Show the details of {0}", name)} onClick={() => setOpen(true)}><PanelRightOpen /></Button></Tip>
        <span className="max-h-60 truncate text-sm text-ink-2 [writing-mode:vertical-rl]">{name}</span>
      </aside>
    );
  }
  return (
    <>
      <ResizeHandle />
      <Panel id="inspector" order={2} defaultSize={34} minSize={24} maxSize={60} className="min-w-0">
        <aside aria-label={tx("Details")} className="flex h-full min-h-0 flex-col bg-surface">
          <header className="flex h-10 shrink-0 items-center gap-1 border-b px-3">
            <h2 className="flex min-w-0 flex-1 items-center gap-2 font-semibold"><span className="truncate" title={name}>{name}</span>{q.data?.simulated && <SimulatedBadge />}</h2>
            <Button variant="ghost" size="iconSm" aria-label={tx("Hide the details")} onClick={() => setOpen(false)}><PanelRightClose /></Button>
            <Button variant="ghost" size="iconSm" aria-label={tx("Close")} onClick={() => onAgent(undefined)}><X /></Button>
          </header>
          <div className="min-h-0 flex-1"><Gate q={q}>{(a) => <AgentInspector a={a} onAgent={onAgent} />}</Gate></div>
        </aside>
      </Panel>
    </>
  );
}
