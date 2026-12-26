import { useState } from "react";
import { Link, useParams } from "react-router";
import type { Session } from "@/api/types";
import { useGraph, useSession, useTask } from "@/api/queries";
import { PathText } from "@/components/path";
import { CopyText, KV, Page, PageHeader, Section } from "@/components/layout";
import { Gate, RowSkeleton } from "@/components/states";
import { SimulatedBadge, Status, Unknown, Val } from "@/components/status";
import { Duration, RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Tab, Tabs, TabsContent, TabsList } from "@/components/ui/controls";
import { Conversation } from "@/features/chat/conversation";
import { OpenOriginal } from "@/features/monitor/open-original";
import { UsageTable } from "@/features/panels/agent-detail";
import { AssignmentsPanel } from "@/features/panels/assignments";
import { ApprovalsPanel } from "@/features/panels/approvals";
import { ArtifactsPanel } from "@/features/panels/artifacts";
import { ChangesPanel } from "@/features/panels/changes";
import { EventsPanel } from "@/features/panels/events";
import { StepsPanel, type Phase } from "@/features/panels/steps";
import { GraphPanel, TimelinePanel } from "@/features/panels/scoped";
import { ToolCallsPanel } from "@/features/panels/tool-calls";
import { useEnterWorkspace } from "@/features/shell/tenant";
import { Composer } from "@/features/tasks/composer";
import { TaskName } from "@/features/tasks/pickers";
import { formatInt } from "@/lib/format";
import { useFilters } from "@/lib/hooks";
import { useNames, useTo } from "@/lib/nav";
import { sessionTitle } from "./sessions";
import { useMachineWords } from "@/features/shell/machines";
import { tr, tx } from "@/lib/i18n";

const running = (s: Session) => s.status === "ACTIVE" || s.status === "IDLE" || s.status === "WAITING_FOR_APPROVAL";

const phaseOf = (s: Session): Phase => (s.status === "ACTIVE" || s.status === "WAITING_FOR_APPROVAL" ? "live" : s.status === "IDLE" ? "idle" : "over");

export default function SessionPage() {
  const { id } = useParams();
  const q = useSession(id);
  useEnterWorkspace(q.data?.workspace.id);
  return <Gate q={q} skeleton={<RowSkeleton rows={14} />}>{(s) => <Detail key={s.id} s={s} />}</Gate>;
}

function Detail({ s }: { s: Session }) {
  const { get, set } = useFilters();
  const to = useTo();
  const names = useNames();
  const tab = get("tab") ?? "steps";
  const [agent, setAgent] = useState<string>();
  const task = useTask(s.task_ids[0]).data;
  const { many } = useMachineWords();
  const main = useGraph(tab === "overview" ? { session_id: s.id } : {}, tab === "overview").data?.agents.find((a) => a.is_main);
  const scope = { session_id: s.id };
  return (
    <Page>
      <PageHeader
        docTitle={sessionTitle(s)}
        title={<><span className="truncate">{sessionTitle(s)}</span>{s.simulated && <SimulatedBadge />}</>}
        meta={<><Status status={s.status} basis={s.status_basis} reason={s.waiting_for} />{s.waiting_for && <span className="text-ink-2">{tr(s.waiting_for)}</span>}<span>·</span><Duration from={s.started_at} to={s.ended_at} running={running(s)} /><span>·</span><span>{tx("active")} <RelTime at={s.last_activity_at} className="tnum" /></span></>}
        actions={<>
          <OpenOriginal s={s} />
          <Button asChild><Link to={to("/live", { mode: "replay", session: s.id })}>{tx("Play back")}</Link></Button>
        </>}
      />
      <Tabs value={tab} onValueChange={(v) => set({ tab: v === "steps" ? undefined : v })} className="flex min-h-0 flex-1 flex-col">
        <TabsList className="bg-surface">
          <Tab value="steps">{tx("Steps")}</Tab><Tab value="talk">{tx("Conversation")}</Tab><Tab value="assignments">{tx("Plan and assignments")}</Tab><Tab value="overview">{tx("Overview")}</Tab><Tab value="agents" count={s.agent_count}>{tx("Agents")}</Tab><Tab value="timeline">{tx("Timeline")}</Tab><Tab value="tools" count={s.tool_call_count}>{tx("Tool calls")}</Tab><Tab value="changes">{tx("Changes")}</Tab><Tab value="artifacts">{tx("Artifacts")}</Tab><Tab value="approvals">{tx("Approvals")}</Tab><Tab value="events">{tx("Events")}</Tab>
        </TabsList>
        <TabsContent value="overview" className="min-h-0 flex-1 overflow-y-auto px-5 py-4">
          <div className="grid max-w-400 items-start gap-4 lg:grid-cols-2">
            <Section title={tx("Session")}>
              <KV items={[
                [tx("Provider"), names.provider(s.provider)],
                [tx("Provider's ID"), <CopyText key="e" text={s.external_id} />],
                [tx("Model"), <Val key="m" className="mono">{s.model}</Val>],
                [tx("Permission mode"), <Val key="p" className="mono">{s.permission_mode}</Val>],
                [tx("Started from"), <Val key="en" className="mono">{s.entrypoint}</Val>],
                [tx("Started by"), s.managed ? "Mission Control" : tx("Outside Mission Control")],
                [tx("Started"), <RelTime key="s" at={s.started_at} why={tx("The start was not observed.")} />],
                [tx("Ended"), s.ended_at ? <RelTime key="x" at={s.ended_at} /> : running(s) ? <span key="x" className="text-ink-2">{tx("Still open")}</span> : <Unknown key="x" why={tx("The end was not observed.")} />],
                ...(s.end_reason ? [[tx("End reason"), tr(s.end_reason)] as [string, React.ReactNode]] : []),
              ]} />
            </Section>
            <Section title={tx("Place")}>
              <KV items={[
                [tx("Workspace"), <Link key="w" to={to(`/workspaces/${s.workspace.id}`)} className="text-accent hover:underline">{s.workspace.name}</Link>],
                [tx("Repository"), <Val key="r" why={tx("The working directory is not linked to a repository.")}>{s.repository?.name}</Val>],
                ...(many ? [[tx("Machine"), s.machine.name] as [string, React.ReactNode]] : []),
                [tx("Directory"), s.cwd ? <PathText key="c" path={s.cwd} /> : <Unknown key="c" />],
                [tx("Branch"), <span key="b" className="flex items-center gap-1.5"><Val className="mono">{s.branch}</Val>{s.is_worktree && <span className="rounded-sm border px-1 text-2xs text-ink-3">{tx("worktree")}</span>}</span>],
                [tx("Commit"), s.commit ? <CopyText key="co" text={s.commit} short /> : <Unknown key="co" />],
              ]} />
            </Section>
            <Section title={tx("Usage")}><UsageTable usage={s.usage} /></Section>
            <Section title={tx("Work")}>
              <KV items={[
                [tx("Agents"), <span key="a" className="tnum">{formatInt(s.agent_count)}, {formatInt(s.active_agent_count)} {tx("active")}</span>],
                [tx("Tool calls"), <span key="t" className="tnum">{formatInt(s.tool_call_count)}</span>],
                [tx("Errors, whole session"), <span key="e" className={s.error_count ? "tnum text-err" : "tnum"}>{formatInt(s.error_count)}{main && s.agent_count > 1 && <span className="text-ink-3"> · {tx("{0} by the main agent, {1} by sub-agents", formatInt(main.error_count), formatInt(Math.max(0, s.error_count - main.error_count)))}</span>}</span>],
                [tx("Tasks"), s.task_ids.length ? <span key="k" className="flex min-w-0 flex-col gap-1">{s.task_ids.map((t) => <Link key={t} to={to(`/tasks/${t}`)} className="flex min-w-0 text-accent hover:underline"><TaskName id={t} /></Link>)}</span> : <span key="k" className="text-ink-3">{tx("None linked")}</span>],
              ]} />
            </Section>
          </div>
        </TabsContent>
        <TabsContent value="steps" className="min-h-0 flex-1"><StepsPanel scope={scope} phase={phaseOf(s)} agent={agent} onAgent={setAgent} footer={<Composer taskId={s.task_ids[0]} session={s} active={task?.executions.find((x) => x.id === task.active_execution_id)} messages={task?.messages.filter((m) => m.session_id === s.id) ?? []} />} /></TabsContent>
        <TabsContent value="talk" className="min-h-0 flex-1"><Conversation sessionId={s.id} /></TabsContent>
        <TabsContent value="assignments" className="min-h-0 flex-1"><AssignmentsPanel scope={scope} plan={task?.plan} request={task?.description || undefined} onSteps={(a) => { setAgent(a); set({ tab: undefined }); }} /></TabsContent>
        <TabsContent value="agents" className="min-h-0 flex-1"><GraphPanel scope={scope} /></TabsContent>
        <TabsContent value="timeline" className="min-h-0 flex-1"><TimelinePanel scope={scope} /></TabsContent>
        <TabsContent value="tools" className="min-h-0 flex-1"><ToolCallsPanel scope={scope} /></TabsContent>
        <TabsContent value="changes" className="min-h-0 flex-1"><ChangesPanel scope={scope} /></TabsContent>
        <TabsContent value="artifacts" className="min-h-0 flex-1"><ArtifactsPanel scope={scope} /></TabsContent>
        <TabsContent value="approvals" className="min-h-0 flex-1"><ApprovalsPanel scope={scope} /></TabsContent>
        <TabsContent value="events" className="min-h-0 flex-1"><EventsPanel filters={scope} /></TabsContent>
      </Tabs>
    </Page>
  );
}
