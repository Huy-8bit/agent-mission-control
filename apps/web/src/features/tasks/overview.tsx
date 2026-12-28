import { GitMerge, Link2, Plus, SquareTerminal, X } from "lucide-react";
import { useState } from "react";
import { Link, useNavigate } from "react-router";
import type { Agent, TaskDetail } from "@/api/types";
import { useActivity, useAddDependency, useApprovals, useIsAdmin, useLinkSession, useMergeTask, useRemoveDependency, useTaskGraph } from "@/api/queries";
import { Section } from "@/components/layout";
import { RichText } from "@/components/markdown";
import { Problem } from "@/components/problem";
import { Empty, Gate } from "@/components/states";
import { StatusIcon } from "@/components/status";
import { Duration, RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Segmented } from "@/components/ui/controls";
import { ConfirmDialog } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { useStored } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { plainStep } from "@/lib/plain";
import { useTo } from "@/lib/nav";
import { sessionTitle } from "@/pages/sessions";
import { ActivityList } from "../activity/activity-list";
import { agentLabel } from "../graph/agent-graph";
import { ApprovalCard } from "../panels/approvals";
import { TaskLine } from "./brief";
import { SessionPicker, TaskPicker } from "./pickers";
import { permissionLog } from "./permission-log";
import type { TabId } from "./place";
import { presentStage } from "../chat/conversation";
import { useNeeds } from "../inbox/needs";
import { StageTeam, TeamPanel } from "../team/team-panel";
import { TaskGraphView } from "./task-graph";

/** One working agent: who, and what it does at this moment. */
export function AgentLine({ a, name, selected, onSelect }: { a: Agent; name?: string; selected?: boolean; onSelect: (id: string) => void }) {
  return (
    <li>
      <button type="button" aria-pressed={selected} onClick={() => onSelect(a.id)} className={cn("flex min-h-9 w-full min-w-0 items-center gap-2 px-3 py-1 text-left hover:bg-hover", selected && "bg-selected")}>
        <StatusIcon status={a.status} />
        <span className="min-w-0 flex-1"><span className="block font-medium [overflow-wrap:anywhere]">{name ?? agentLabel(a)}</span>{a.activity && <span className="block text-xs [overflow-wrap:anywhere] text-ink-3">{plainStep(a.activity)}</span>}</span>
        <span className="tnum shrink-0 text-xs text-ink-3">{a.status === "RUNNING" ? <Duration from={a.started_at} running /> : <Duration from={a.started_at} to={a.ended_at} />}</span>
      </button>
    </li>
  );
}

/** Where the task stands: what waits for a person, what came out, who works, and what happened last. */
export function Overview({ t, agent, onAgent, onTab, onAnswer }: { t: TaskDetail; agent?: string; onAgent: (id: string) => void; onTab: (tab: TabId) => void; /** Absent when the box to answer in is in view. */ onAnswer?: () => void }) {
  const scope = { task_id: t.id };
  const pending = useApprovals({ ...scope, status: "PENDING" }).rows;
  const item = useNeeds()?.get(t.id);
  const activity = useActivity(scope, { limit: 30 });
  const stage = t.workflow ? presentStage(t.stages) : undefined;
  const blocking = t.depends_on.filter((d) => d.status !== "COMPLETED");
  const asks = item?.kind === "question";
  // What came out or waits for a person; without it the team and the steps have the room to themselves.
  const first = pending.length > 0 || asks || !!t.error || !!t.result || blocking.length > 0;
  const results = first && (
    <div className="min-w-0 space-y-4">
      {pending.map((a) => <ApprovalCard key={a.id} a={a} hideTask />)}
      {asks && <Section title={tx("The agent asks something")} actions={onAnswer && <Button size="sm" variant="primary" onClick={onAnswer}>{tx("Answer")}</Button>}><p className="[overflow-wrap:anywhere]">{item.detail ?? item.title}</p></Section>}
      {t.error && <Section title={tx("Error")}><Problem text={t.error} /></Section>}
      {t.result && <Section title={tx("Result")} flush><RichText className="border-0" text={t.result} /></Section>}
      {blocking.length > 0 && <Section title={tx("Waits for other tasks")} count={blocking.length} flush actions={<Button variant="ghost" size="sm" onClick={() => onTab("dependencies")}>{tx("Dependencies")}</Button>}><ul className="p-2">{blocking.map((d) => <TaskLine key={d.id} t={d} />)}</ul></Section>}
    </div>
  );
  const team = stage ? <StageTeam key={stage.id} id={stage.id} selected={agent} onAgent={onAgent} /> : <TeamPanel t={t} selected={agent} onAgent={onAgent} onAll={() => onTab("agents")} />;
  const steps = <Section title={tx("Latest steps")} flush actions={<Button variant="ghost" size="sm" onClick={() => onTab(t.workflow ? "stages" : "logs")}>{tx("Everything")}</Button>}><ActivityList q={activity} compact max={5} permissions={permissionLog(t)} /></Section>;
  return (
    // The columns follow the width of this column of the page, not that of the window.
    <div className="@container h-full overflow-y-auto px-4 py-4 sm:px-5">
      <div data-overview className={cn("grid items-start gap-4", first ? "@4xl:grid-cols-[minmax(0,1fr)_minmax(19rem,30rem)] @[110rem]:grid-cols-[minmax(0,1fr)_minmax(24rem,36rem)_minmax(24rem,36rem)] @[110rem]:[--md-width:104ch]" : "@4xl:grid-cols-2")}>
        {first ? <>{results}<div className="min-w-0 space-y-4 @[110rem]:contents"><div className="min-w-0">{team}</div><div className="min-w-0">{steps}</div></div></> : <><div className="min-w-0">{team}</div><div className="min-w-0">{steps}</div></>}
      </div>
    </div>
  );
}

export function Dependencies({ t }: { t: TaskDetail }) {
  const admin = useIsAdmin();
  const add = useAddDependency();
  const remove = useRemoveDependency();
  const [view, setView] = useStored<"list" | "graph">("amc.task.dependencies", "list");
  const any = t.children.length + t.depends_on.length + t.dependents.length > 0;
  return (
    <Section title={tx("Dependencies")} count={t.depends_on.length} flush actions={<>
      {any && <Segmented label={tx("Show as")} value={view} onChange={setView} options={[{ value: "list", label: tx("List") }, { value: "graph", label: tx("Graph") }]} />}
      {admin && <TaskPicker workspace={t.workspace_id} exclude={[t.id, ...t.depends_on.map((d) => d.id)]} onPick={(depends_on_id) => add.mutate({ id: t.id, depends_on_id })} trigger={<Button variant="ghost" size="sm"><Plus />{tx("Add")}</Button>} />}
    </>}>
      {view === "graph" && any ? <Neighbours id={t.id} /> : (
        <div className="p-2">
          {t.depends_on.length ? <ul>{t.depends_on.map((d) => <TaskLine key={d.id} t={d} action={admin && <Button variant="ghost" size="iconSm" aria-label={tx("Remove dependency on {0}", d.title)} disabled={remove.isPending} onClick={() => remove.mutate({ id: t.id, dep_id: d.id })}><X /></Button>} />)}</ul> : <p className="px-1 text-sm text-ink-3">{tx("This task does not wait for another one.")}</p>}
          {t.dependents.length > 0 && <><p className="px-1 pt-2 pb-1 text-xs text-ink-3">{tx("Tasks that wait for this one")}</p><ul>{t.dependents.map((d) => <TaskLine key={d.id} t={d} />)}</ul></>}
        </div>
      )}
    </Section>
  );
}
function Neighbours({ id }: { id: string }) {
  const q = useTaskGraph({ task_id: id });
  const navigate = useNavigate();
  const to = useTo();
  return <div className="h-80"><Gate q={q}>{(g) => <TaskGraphView all tasks={g.tasks} dependencies={g.dependencies} truncated={g.truncated} focus={id} onOpen={(x) => void navigate(to(`/tasks/${x}`))} />}</Gate></div>;
}

export function Sessions({ t }: { t: TaskDetail }) {
  const admin = useIsAdmin();
  const link = useLinkSession();
  const to = useTo();
  return (
    <Section title={tx("Sessions")} count={t.sessions.length} flush actions={admin && <SessionPicker workspace={t.workspace_id} exclude={t.sessions.map((s) => s.id)} onPick={(session_id) => link.mutate({ id: t.id, session_id })} trigger={<Button variant="ghost" size="sm"><Link2 />{tx("Link")}</Button>} />}>
      {t.sessions.length ? <ul>{t.sessions.map((s) => <li key={s.id} className="border-b last:border-0"><Link to={to(`/sessions/${s.id}`)} className="flex min-h-8 items-center gap-2 px-3 hover:bg-hover"><StatusIcon status={s.status} /><span className="min-w-0 flex-1 py-1 [overflow-wrap:anywhere]">{sessionTitle(s)}</span><RelTime at={s.last_activity_at} className="tnum text-xs text-ink-3" /></Link></li>)}</ul>
        : <Empty icon={SquareTerminal} title={tx("No session")} className="py-5">{tx("Run the task, or link a session that worked on it.")}</Empty>}
    </Section>
  );
}

/** A task that Mission Control found by itself may be one that a person has written down already. */
export function Merge({ t }: { t: TaskDetail }) {
  const admin = useIsAdmin();
  const merge = useMergeTask();
  const navigate = useNavigate();
  const to = useTo();
  const [into, setInto] = useState<{ id: string; title: string } | null>(null);
  if (!admin || (t.origin !== "discovered" && t.origin !== "inferred")) return null;
  return (
    <Section title={tx("Same work as another task?")}>
      <p className="mb-2 text-sm text-ink-2">{t.origin === "inferred" ? tx("Mission Control made this task from a session.") : tx("Mission Control found this task in the provider's list.")} {tx("If you already have a task for this work, merge this one into it.")}</p>
      <TaskPicker workspace={t.workspace_id} exclude={[t.id]} onPick={(id, title) => setInto({ id, title })} trigger={<Button size="sm"><GitMerge />{tx("Merge into…")}</Button>} />
      <ConfirmDialog open={!!into} onOpenChange={(v) => !v && setInto(null)} title={tx("Merge tasks?")} confirmLabel={tx("Merge")} busy={merge.isPending}
        onConfirm={() => into && merge.mutate({ id: t.id, into_task_id: into.id }, { onSuccess: (r) => { setInto(null); void navigate(to(`/tasks/${r.id}`), { replace: true }); } })}>
        {tx("The sessions, attempts and future events of “{0}” move to “{1}”. This cannot be undone here.", t.title, into?.title)}
      </ConfirmDialog>
    </Section>
  );
}
