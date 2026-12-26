import { useEnterWorkspace } from "@/features/shell/tenant";
import { ChevronDown, EllipsisVertical, Info, PanelLeft, PanelRight, Pencil, Settings2 } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { Link, useParams } from "react-router";
import type { TaskDetail } from "@/api/types";
import { useGraph, useIsAdmin, useProjects, useTask } from "@/api/queries";
import { Banner, CopyText, KV, Page, PageHeader } from "@/components/layout";
import { Gate, RowSkeleton } from "@/components/states";
import { SimulatedBadge, StatusIcon, StatusPill, TaskProgress, Val } from "@/components/status";
import { Duration, RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Segmented, Tab, Tabs, TabsContent, TabsList } from "@/components/ui/controls";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Drawer, Popover, PopoverContent, PopoverTrigger, Tip } from "@/components/ui/overlay";
import { Panel, PanelGroup, ResizeHandle } from "@/components/ui/resizable";
import { Conversation, presentStage } from "@/features/chat/conversation";
import { nameOf, useSupervisor } from "@/features/team/use-supervisor";
import { ApprovalsPanel } from "@/features/panels/approvals";
import { ArtifactsPanel } from "@/features/panels/artifacts";
import { AssignmentsPanel } from "@/features/panels/assignments";
import { ChangesPanel } from "@/features/panels/changes";
import { EventsPanel } from "@/features/panels/events";
import { TimelinePanel } from "@/features/panels/scoped";
import { StepsPanel } from "@/features/panels/steps";
import { ToolCallsPanel } from "@/features/panels/tool-calls";
import { ExecConfigDialog, NOT_STOPPED, RunButton, StatusMenu, StopButton } from "@/features/tasks/actions";
import { AgentsTab, AgentSide } from "@/features/tasks/agent-side";
import { Brief } from "@/features/tasks/brief";
import { conversationOf } from "@/features/tasks/composer";
import { EditTaskDialog } from "@/features/tasks/edit-dialog";
import { Dependencies, Merge, Overview, Sessions } from "@/features/tasks/overview";
import { phaseOf } from "@/features/tasks/phase";
import { lastRun, placeOf, resumeCommand, type LogView, type TabId } from "@/features/tasks/place";
import { UpdateBanner } from "@/features/app/update";
import { RetryBanner, stoppedRun } from "@/features/tasks/retry";
import { RunsPanel } from "@/features/tasks/runs";
import { ApproveButton, StagesPanel } from "@/features/tasks/stages";
import { TaskFiles } from "@/features/tasks/task-files";
import { taskLine } from "@/features/tasks/words";
import { shownStatus, useNeeds } from "@/features/inbox/needs";
import { useMachineWords } from "@/features/shell/machines";
import { useWide } from "@/features/tasks/use-wide";
import { useFilters, useStored } from "@/lib/hooks";
import { tr, tx } from "@/lib/i18n";
import { useNames, useTo } from "@/lib/nav";
import { statusMeta } from "@/lib/status";
import { sessionTitle } from "./sessions";

export default function TaskPage() {
  const { id } = useParams();
  const q = useTask(id);
  useEnterWorkspace(q.data?.workspace_id, q.data?.project_id);
  return <Gate q={q} skeleton={<RowSkeleton rows={14} />}>{(t) => <Detail key={t.id} t={t} />}</Gate>;
}

const TERMINAL = ["COMPLETED", "FAILED", "CANCELLED"];
const SIDE_BY_SIDE = 960; // px of the page itself, without the navigation

function Detail({ t }: { t: TaskDetail }) {
  const { get, set } = useFilters();
  const admin = useIsAdmin();
  const [box, wide] = useWide<HTMLDivElement>(SIDE_BY_SIDE);
  // The brief has its own tab, so its column is closed until somebody wants it beside the work.
  const [left, setLeft] = useStored("amc.task.left", false);
  const [right, setRight] = useStored("amc.task.right", true);
  const [stepsOf, setStepsOf] = useState<string>();

  const staged = !!t.workflow;
  const found = admin && (t.origin === "discovered" || t.origin === "inferred");
  const offered: TabId[] = [...(staged ? ["stages" as const] : []), "overview", "conversation", ...(wide && left ? [] : ["brief" as const]), ...(staged ? [] : ["changes", "plan", "agents", "timeline"] as const), "files", ...(staged ? [] : ["artifacts", "approvals", "logs", "runs"] as const), "dependencies", "sessions", ...(found ? ["merge" as const] : [])];
  const { tab, view } = placeOf(get("tab"), get("view"), offered);
  // Files and artifacts are shown with the changes.
  const shown: TabId = !staged && (tab === "files" || tab === "artifacts") ? "changes" : tab;
  // With many tabs the chosen one may lie outside the strip.
  const strip = useRef<HTMLDivElement>(null);
  useEffect(() => { strip.current?.querySelector("[data-state=active]")?.scrollIntoView?.({ block: "nearest", inline: "nearest" }); }, [shown, wide, t.id]);
  const go = (next: TabId, v?: LogView) => set({ tab: next === offered[0] ? undefined : next, view: v && v !== "steps" ? v : undefined });
  const agent = get("agent");
  const pick = (id: string | undefined) => { set({ agent: id }); if (id && wide) setRight(true); };
  const steps = (id: string) => { setStepsOf(id); set({ tab: "logs", view: undefined, agent: wide ? agent : undefined }); };

  const stage = staged ? (t.stages.find((s) => s.id === get("stage")) ?? presentStage(t.stages)) : undefined;
  const choose = (id: string) => set({ stage: id, tab: undefined });
  const talkTo = stage?.id ?? t.id;
  const active = t.executions.find((x) => x.id === t.active_execution_id);
  const scope = { task_id: t.id };
  // One conversation at a time: two boxes with the same draft would only confuse.
  const beside = wide && right && (!!agent || tab !== "conversation");

  const names: Record<TabId, ReactNode> = {
    stages: tx("Stages"), overview: tx("Progress"), brief: tx("Brief"), conversation: tx("Conversation"), plan: tx("Plan and assignments"), agents: tx("Agents"), timeline: tx("Timeline"), changes: tx("Changes"), files: tx("Files"), artifacts: tx("Artifacts"), approvals: tx("Approvals"), logs: tx("Logs"), runs: tx("Runs"), dependencies: tx("Dependencies"), sessions: tx("Sessions"), merge: tx("Merge into another task"),
  };
  const counts: Partial<Record<TabId, number>> = { agents: t.agent_count, files: t.attachments.length, runs: t.executions.length, dependencies: t.depends_on.length, sessions: t.sessions.length };
  // The few tabs that stay in view; the rest is in the menu, and joins the strip while it is open.
  const main: TabId[] = ["stages", "overview", ...(beside ? [] : ["conversation" as const]), "brief", ...(staged ? [] : ["changes" as const])];
  const visible = offered.filter((x) => main.includes(x) || x === shown);
  const rest = offered.filter((x) => !["stages", "overview", "conversation", "brief", "changes"].includes(x));
  const changes = () => (
    <div className="flex h-full min-h-0 flex-col">
      <div className="shrink-0 px-4 py-2"><Segmented<"changes" | "files" | "artifacts"> label={tx("Show")} value={tab === "files" || tab === "artifacts" ? tab : "changes"} onChange={(v) => go(v)} options={[{ value: "changes", label: tx("Code changes") }, { value: "files", label: tx("Files") }, { value: "artifacts", label: tx("Artifacts") }]} /></div>
      <div className="min-h-0 flex-1 border-t">{tab === "files" ? <TaskFiles t={t} /> : tab === "artifacts" ? <ArtifactsPanel scope={scope} /> : <ChangesPanel scope={scope} stacked={!wide} />}</div>
    </div>
  );
  const padded = (children: ReactNode) => <div className="h-full overflow-y-auto px-4 py-4 sm:px-5"><div className="max-w-240">{children}</div></div>;
  const views: Record<TabId, () => ReactNode> = {
    stages: () => <StagesPanel t={t} chosen={stage} asks={!beside} onChoose={choose} onAgent={pick} />,
    overview: () => <Overview t={t} agent={agent} onAgent={pick} onTab={go} onAnswer={beside && !agent ? undefined : () => (wide ? (set({ agent: undefined }), setRight(true)) : go("conversation"))} />,
    brief: () => <div className="h-full bg-surface"><div className="h-full max-w-240"><Brief t={t} onTab={go} onStage={choose} /></div></div>,
    conversation: () => <Conversation taskId={staged ? talkTo : t.id} />,
    plan: () => <AssignmentsPanel scope={scope} plan={t.plan} request={t.description || undefined} steps={t.children.filter((c) => c.origin === "discovered")} onSteps={steps} />,
    agents: () => <AgentsTab taskId={t.id} agent={agent} onAgent={pick} />,
    timeline: () => <TimelinePanel scope={scope} />,
    changes,
    files: () => <TaskFiles t={t} />,
    artifacts: () => <ArtifactsPanel scope={scope} />,
    approvals: () => <ApprovalsPanel scope={scope} />,
    logs: () => (
      <div className="flex h-full min-h-0 flex-col">
        <div className="shrink-0 px-4 py-2"><Segmented<LogView> label={tx("Show")} value={view} onChange={(v) => go("logs", v)} options={[{ value: "steps", label: tx("Steps") }, { value: "tools", label: tx("Tool calls") }, { value: "events", label: tx("Raw events") }]} /></div>
        <div className="min-h-0 flex-1 border-t">{view === "tools" ? <ToolCallsPanel scope={scope} /> : view === "events" ? <EventsPanel filters={scope} /> : <StepsPanel scope={scope} phase={phaseOf(t)} agent={stepsOf} onAgent={setStepsOf} asks={!beside} />}</div>
      </div>
    ),
    runs: () => <div className="h-full overflow-y-auto px-5 py-4"><RunsPanel t={t} /></div>,
    dependencies: () => padded(<Dependencies t={t} />),
    sessions: () => padded(<Sessions t={t} />),
    merge: () => padded(<Merge t={t} />),
  };

  const centre = (
    <Tabs value={shown} onValueChange={(v) => go(v as TabId)} className="flex h-full min-h-0 flex-col">
      <div className="flex shrink-0 items-stretch border-b bg-surface">
        {wide && <Toggle side="left" on={left} onClick={() => setLeft(!left)} />}
        <TabsList ref={strip} className="min-w-0 flex-1 border-b-0 max-sm:gap-3 max-sm:px-3">{visible.map((x) => <Tab key={x} value={x}>{names[x]}</Tab>)}</TabsList>
        <Menu>
          <MenuTrigger asChild><Button variant="ghost" className="m-1 shrink-0"><span className="max-sm:sr-only">{tx("Details")}</span><ChevronDown /></Button></MenuTrigger>
          <MenuContent align="end">{rest.map((x) => <MenuItem key={x} onSelect={() => go(x)}><span className={x === tab ? "flex-1 font-semibold" : "flex-1"}>{names[x]}</span>{counts[x] ? <span className="tnum text-xs text-ink-3">{counts[x]}</span> : null}</MenuItem>)}</MenuContent>
        </Menu>
        {wide && <Toggle side="right" on={right} onClick={() => setRight(!right)} />}
      </div>
      {visible.map((x) => <TabsContent key={x} value={x} className="min-h-0 flex-1">{x === shown && views[x]()}</TabsContent>)}
    </Tabs>
  );

  return (
    <Page>
      <Header t={t} />
      {active && TERMINAL.includes(t.status) && <Banner tone="warn" action={<StopButton execution={active} size="sm" />}>{tx("This task is marked “{0}”, but its agent is still running.", statusMeta(t.status).label)} {NOT_STOPPED}</Banner>}
      <RetryBanner task={t} />
      <UpdateBanner task={t} />
      <div ref={box} className="min-h-0 flex-1">
        {wide ? (
          <PanelGroup direction="horizontal" autoSaveId="amc.task">
            {left && <><Panel id="brief" order={1} defaultSize={22} minSize={15} maxSize={35}><aside aria-label={tx("Brief")} className="h-full"><Brief t={t} onTab={go} onStage={choose} /></aside></Panel><ResizeHandle /></>}
            <Panel id="centre" order={2} defaultSize={100 - (left ? 22 : 0) - (beside ? 32 : 0)} minSize={30}>{centre}</Panel>
            {beside && (
              <><ResizeHandle /><Panel id="talk" order={3} defaultSize={32} minSize={22} maxSize={55}>
                <aside aria-label={agent ? tx("Agent") : tx("Conversation")} className="h-full bg-surface">
                  {agent ? <AgentSide key={agent} id={agent} taskId={t.id} onClose={() => pick(undefined)} onSteps={steps} />
                    : <div className="flex h-full min-h-0 flex-col">
                        <h2 className="flex min-h-10 shrink-0 items-center gap-2 border-b px-3 font-semibold">{tx("Conversation")}{stage && <span className="min-w-0 truncate text-sm font-normal text-ink-3">{stage.stage?.index}. {tr(stage.stage?.name)}</span>}</h2>
                        <div className="min-h-0 flex-1"><Conversation key={talkTo} taskId={talkTo} compact asksElsewhere={!staged && tab === "overview"} /></div>
                      </div>}
                </aside>
              </Panel></>
            )}
          </PanelGroup>
        ) : centre}
      </div>
      {!wide && agent && <AgentSheet id={agent} taskId={t.id} onClose={() => pick(undefined)} onSteps={steps} />}
    </Page>
  );
}

function AgentSheet({ id, taskId, onClose, onSteps }: { id: string; taskId: string; onClose: () => void; onSteps: (id: string) => void }) {
  const a = useGraph({ task_id: taskId }).data?.agents.find((x) => x.id === id);
  const leads = useSupervisor(taskId);
  return <Drawer open onClose={onClose} width={520} title={a ? <><StatusIcon status={a.status} /><span className="truncate">{nameOf(a, leads(a.session_id))}</span></> : tx("Agent")}><AgentSide key={id} id={id} taskId={taskId} onSteps={onSteps} /></Drawer>;
}

function Toggle({ side, on, onClick }: { side: "left" | "right"; on: boolean; onClick: () => void }) {
  const label = side === "left" ? (on ? tx("Hide the brief") : tx("Show the brief")) : on ? tx("Hide the conversation") : tx("Show the conversation");
  const Icon = side === "left" ? PanelLeft : PanelRight;
  return <Tip content={label} side="bottom"><Button variant="ghost" size="icon" className="m-1 shrink-0" aria-label={label} aria-expanded={on} onClick={onClick}><Icon className={on ? "text-ink" : "text-ink-3"} /></Button></Tip>;
}

/** Title, one line about the state, and what can be done now. */
function Header({ t }: { t: TaskDetail }) {
  const to = useTo();
  const admin = useIsAdmin();
  const [dialog, setDialog] = useState<"edit" | "exec" | null>(null);
  const working = useGraph({ task_id: t.id }).data?.agents.filter((a) => a.status === "RUNNING").length ?? 0;
  const active = t.executions.find((x) => x.id === t.active_execution_id);
  const run = lastRun(t);
  const needs = useNeeds();
  return (
    <>
      <PageHeader
        docTitle={t.title}
        title={<><span className="line-clamp-2 min-w-0 sm:line-clamp-1" title={t.title}>{t.title}</span>{t.simulated && <SimulatedBadge />}</>}
        actions={<>
          {active && <StopButton execution={active} />}
          <ApproveButton task={t} />
          {!stoppedRun(t) && <RunButton task={t} />}
          <StatusMenu task={t} />
          {admin && (
            <Menu>
              <MenuTrigger asChild><Button size="icon" aria-label={tx("More actions")}><EllipsisVertical /></Button></MenuTrigger>
              <MenuContent align="end">
                <MenuItem onSelect={() => setDialog("edit")}><Pencil />{tx("Edit, rename, tags, priority")}</MenuItem>
                {!t.workflow && <MenuItem onSelect={() => setDialog("exec")}><Settings2 />{tx("Execution settings")}</MenuItem>}
              </MenuContent>
            </Menu>
          )}
        </>}
      >
        <p className="flex w-full min-w-0 items-center gap-2">
          <StatusPill status={shownStatus(t, needs)} className="shrink-0" />
          <span className="line-clamp-2 min-w-0 font-medium [overflow-wrap:anywhere]">{taskLine(t, needs?.get(t.id))}</span>
        </p>
        <div className="-mt-1 flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1 text-sm text-ink-3 [&>span]:flex [&>span]:items-center [&>span]:gap-1.5">
          <TaskProgress task={t} />
          {t.started_at && <span title={tx("Time since the start")}><Duration from={t.started_at} to={t.completed_at ?? (active ? null : run?.ended_at)} running={!t.completed_at && (!!active || working > 0)} /></span>}
          {t.stage && t.parent_task_id && <Link className="text-accent hover:underline" to={to(`/tasks/${t.parent_task_id}`)}>{tx("Stage {0} of {1}", t.stage.index, t.stage.total)}</Link>}
          <Place t={t} />
        </div>
      </PageHeader>
      {dialog === "edit" && <EditTaskDialog task={t} onClose={() => setDialog(null)} />}
      {dialog === "exec" && <ExecConfigDialog task={t} onClose={() => setDialog(null)} />}
    </>
  );
}

/** Where the work happens: workspace, code, and the session in the tool that runs it. */
function Place({ t }: { t: TaskDetail }) {
  const to = useTo();
  const names = useNames();
  const project = useProjects().data?.find((p) => p.id === t.project_id);
  const s = conversationOf(t);
  const repository = names.repository(t.repository_id);
  const command = s ? resumeCommand(s) : null;
  const { on, place } = useMachineWords();
  const link = "text-accent hover:underline";
  return (
    <Popover>
      <PopoverTrigger asChild><button type="button" className="flex items-center gap-1 rounded-sm hover:text-ink"><Info className="size-3.5" aria-hidden />{tx("Where it runs")}</button></PopoverTrigger>
      <PopoverContent align="start" className="w-[min(92vw,420px)] space-y-2 p-3 text-sm text-ink">
        <KV items={[
          [tx("Workspace"), <Link key="w" className={link} to={`/tasks?workspace=${t.workspace_id}`}>{names.workspace(t.workspace_id)}</Link>],
          ...(project ? [[tx("Project"), <Link key="p" className={link} to={`/tasks?workspace=${t.workspace_id}&project=${project.id}`}>{project.name}</Link>] as [string, ReactNode]] : []),
          ...(repository ? [[tx("Repository"), repository] as [string, ReactNode]] : []),
          ...(s?.branch ? [[tx("Branch"), <span key="b" className="mono">{s.branch}</span>] as [string, ReactNode]] : []),
          [tx("Directory"), <Val key="d" className="mono">{s?.cwd ?? t.exec_config?.cwd}</Val>],
        ]} />
        {s && (
          <div className="space-y-2 border-t pt-2">
            <Link to={to(`/sessions/${s.id}`)} className={`flex items-center gap-2 font-medium ${link}`}><StatusIcon status={s.status} /><span className="shrink-0">{tx("Original session")}</span><span className="min-w-0 truncate font-normal">{sessionTitle(s)}</span></Link>
            <p className="text-ink-3">{on(names.provider(s.provider), s.machine.name)} · <RelTime at={s.last_activity_at} /></p>
            {command && <div className="space-y-1"><p className="text-ink-2">{s.status === "ACTIVE" ? tx("The agent works in it now. When it has ended, this command opens it in a terminal on {0}:", place(s.machine.name)) : tx("This command opens it in a terminal on {0}:", place(s.machine.name))}</p><CopyText text={command} className="max-w-full rounded-md border bg-bg px-2 py-1" /></div>}
          </div>
        )}
      </PopoverContent>
    </Popover>
  );
}
