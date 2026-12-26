import { ArrowRight, Bot, ListChecks, SquareTerminal } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import { useActivity, useGraph, useSession, useTask } from "@/api/queries";
import type { Agent } from "@/api/types";
import { CopyButton, CopyText, Disclosure, KV } from "@/components/layout";
import { Md } from "@/components/markdown";
import { StatusIcon, Unknown, Val } from "@/components/status";
import { Duration, RelTime } from "@/components/time";
import { Tab, Tabs, TabsContent, TabsList } from "@/components/ui/controls";
import { cn } from "@/lib/cn";
import { formatInt } from "@/lib/format";
import { tr, tx } from "@/lib/i18n";
import { plainStep } from "@/lib/plain";
import { useNames, useTo } from "@/lib/nav";
import { isLive } from "@/lib/status";
import { ActivityList } from "../activity/activity-list";
import { Conversation } from "../chat/conversation";
import { UsageTable } from "../panels/agent-detail";
import { ChangesPanel } from "../panels/changes";
import { ToolCallsPanel } from "../panels/tool-calls";
import { agentLabel, isWorking, sessionLabel } from "./model";
import { AgentStatus, useWaitingAgents } from "./status";

function Block({ title, children, action }: { title: string; children: ReactNode; action?: ReactNode }) {
  return <section aria-label={title}><div className="mb-1 flex items-center gap-2"><h3 className="text-sm font-semibold">{title}</h3><span className="ml-auto">{action}</span></div>{children}</section>;
}
const Text = ({ text }: { text: string }) => <div className="max-h-96 overflow-y-auto rounded-md border bg-bg px-2.5 py-2"><Md text={text} /></div>;

/** Everything about one agent: what it was given, what it does, what came out, and the talk with it. */
export function AgentInspector({ a, onAgent, hideSession }: { a: Agent; /** Another agent was chosen. Without it the choice opens the monitor. */ onAgent?: (id: string) => void; hideSession?: boolean }) {
  return (
    <Tabs key={a.id} defaultValue="overview" className="flex h-full min-h-0 flex-col">
      <TabsList className="px-3">
        <Tab value="overview">{tx("Overview")}</Tab><Tab value="talk">{tx("Conversation")}</Tab><Tab value="tools" count={a.tool_call_count}>{tx("Tool calls")}</Tab><Tab value="files" count={a.files_modified}>{tx("Files")}</Tab>
      </TabsList>
      <TabsContent value="overview" className="min-h-0 flex-1 overflow-y-auto"><Overview a={a} onAgent={onAgent} hideSession={hideSession} /></TabsContent>
      <TabsContent value="talk" className="min-h-0 flex-1"><Conversation sessionId={a.session_id} agentId={a.id} compact /></TabsContent>
      <TabsContent value="tools" className="min-h-0 flex-1"><ToolCallsPanel scope={{ agent_id: a.id }} compact /></TabsContent>
      <TabsContent value="files" className="min-h-0 flex-1"><ChangesPanel scope={{ agent_id: a.id }} stacked /></TabsContent>
    </Tabs>
  );
}

function Overview({ a, onAgent, hideSession }: { a: Agent; onAgent?: (id: string) => void; hideSession?: boolean }) {
  const to = useTo();
  const names = useNames();
  const waiting = useWaitingAgents({ session_id: a.session_id });
  const session = useSession(a.session_id).data;
  const task = useTask(a.task_id ?? session?.task_ids[0]).data;
  const steps = useActivity({ session_id: a.session_id, agent_id: a.id }, { limit: 20 });
  const working = isWorking(a);
  const given = a.is_main ? (task?.description || task?.title) : a.description;
  return (
    <div className="space-y-5 p-3">
      <div className="space-y-2">
        <AgentStatus a={a} waiting={waiting} />
        <p className="flex flex-wrap gap-x-4 gap-y-1 text-sm text-ink-2">
          <span title={tx("Duration")}><Duration from={a.started_at} to={a.ended_at} running={isLive(a.status)} /></span>
          <span className="tnum">{tx("{0} steps", formatInt(a.tool_call_count))}</span>
          <span className={cn("tnum", a.error_count > 0 && "text-err")} title={tx("Only the steps of this agent itself")}>{a.is_main ? tx("{0} errors by the main agent", formatInt(a.error_count)) : tx("{0} errors", formatInt(a.error_count))}</span>
          <span className="tnum">{tx("{0} files changed", formatInt(a.files_modified))}</span>
          <Val className="mono" why={tx("The provider has not reported the model.")}>{a.model}</Val>
        </p>
      </div>
      {working && (
        <Block title={tx("What it does now")}>
          {a.activity ? <p className="flex gap-2 rounded-md border border-run/40 bg-run/8 px-2.5 py-2 [overflow-wrap:anywhere]"><StatusIcon status={a.status} className="mt-0.5" /><span className="min-w-0 flex-1">{plainStep(a.activity)}{plainStep(a.activity) !== a.activity && <Disclosure summary={<span className="text-xs text-ink-3">{tx("Technical details")}</span>}><p className="mono text-xs">{a.activity}</p></Disclosure>}</span><RelTime at={a.last_activity_at} className="tnum shrink-0 text-xs text-ink-3" /></p>
            : <p className="text-sm text-ink-3">{tx("The provider reports no current activity.")} {tx("Last sign of life")}: <RelTime at={a.last_activity_at} /></p>}
        </Block>
      )}
      <Block title={a.is_main ? tx("Your request") : tx("What it was given")} action={given && <CopyButton text={given} />}>
        {given ? <Text text={given} /> : <p className="text-sm text-ink-3">{a.is_main ? tx("No task is linked to this session. The request is in the conversation.") : tx("The assignment was not captured.")}</p>}
      </Block>
      {a.error && <Block title={tx("Error")}><p className="rounded-md border border-err/40 bg-err/8 px-2.5 py-2 whitespace-pre-wrap text-err [overflow-wrap:anywhere]">{tr(a.error)}</p></Block>}
      {(a.result || !a.is_main) && (
        <Block title={tx("What it reported back")} action={a.result && <CopyButton text={a.result} />}>
          {a.result ? <Text text={a.result} /> : <p className="text-sm text-ink-3">{working ? tx("Still working. The report appears when it ends.") : tx("No report was captured.")}</p>}
        </Block>
      )}
      <Block title={tx("Latest activity")} action={<Link className="inline-flex items-center gap-1 text-sm text-accent hover:underline" to={to("/activity", { session: a.session_id, agent: a.id })}>{tx("All activity")}<ArrowRight className="size-3.5" /></Link>}>
        <div className="-mx-3 border-y"><ActivityList q={steps} compact max={6} empty={<p className="px-3 py-2 text-sm text-ink-3">{tx("No step was observed.")}</p>} /></div>
      </Block>
      <Block title={tx("Belongs to")}><Relations a={a} onAgent={onAgent} hideSession={hideSession} session={session && sessionLabel(session)} task={task && { id: task.id, title: task.title }} /></Block>
      <Block title={tx("Usage")}><UsageTable usage={a.usage} /></Block>
      <Disclosure summary={tx("Technical details")}>
        <KV items={[
          [tx("Provider"), names.provider(a.provider)],
          [tx("Type"), <Val key="t">{a.agent_type}</Val>],
          [tx("Role"), <Val key="r">{a.role}</Val>],
          [tx("Started"), <RelTime key="s" at={a.started_at} why={tx("The start was not observed.")} />],
          [tx("Ended"), a.ended_at ? <RelTime key="e" at={a.ended_at} /> : working ? tx("Still open") : <Unknown key="e" why={tx("The end was not observed.")} />],
          [tx("Last activity"), <RelTime key="l" at={a.last_activity_at} />],
          [tx("Files read"), <span key="f" className="tnum">{formatInt(a.files_read)}</span>],
          ["ID", <CopyText key="id" text={a.id} short />],
        ]} />
      </Disclosure>
    </div>
  );
}

function Relations({ a, onAgent, hideSession, session, task }: { a: Agent; onAgent?: (id: string) => void; hideSession?: boolean; session?: string; task?: { id: string; title: string } }) {
  const to = useTo();
  const agents = useGraph({ session_id: a.session_id }).data?.agents ?? [];
  const parent = agents.find((x) => x.id === a.parent_agent_id);
  const children = agents.filter((x) => x.parent_agent_id === a.id);
  const cls = "flex w-full min-w-0 items-center gap-2 rounded-md px-1.5 py-1 text-left hover:bg-hover [&_svg]:size-3.5 [&_svg]:shrink-0";
  const other = (x: Agent) => {
    const body = <><StatusIcon status={x.status} /><span className="truncate">{agentLabel(x)}</span></>;
    return onAgent ? <button type="button" className={cls} onClick={() => onAgent(x.id)}>{body}</button> : <Link className={cls} to={to("/agents", { agent: x.id, session: x.session_id })}>{body}</Link>;
  };
  return (
    <dl className="grid grid-cols-[minmax(92px,auto)_minmax(0,1fr)] items-start gap-x-3 gap-y-1 [&>dt]:py-1 [&>dt]:text-ink-3">
      {task && <><dt>{tx("Task")}</dt><dd><Link className={cls} to={to(`/tasks/${task.id}`)}><ListChecks className="text-ink-3" /><span className="truncate" title={task.title}>{task.title}</span></Link></dd></>}
      {!hideSession && <><dt>{tx("Session")}</dt><dd><Link className={cls} to={to(`/sessions/${a.session_id}`)}><SquareTerminal className="text-ink-3" /><span className="truncate" title={session}>{session ?? tx("Open session")}</span></Link></dd></>}
      {!a.is_main && <><dt>{tx("Started by")}</dt><dd>{parent ? other(parent) : <span className="flex items-center gap-2 px-1.5 py-1 text-ink-3"><Bot className="size-3.5" />{a.parent_known ? tx("The parent agent is not part of the loaded data.") : tx("Unknown: the provider has not reported it")}</span>}</dd></>}
      {children.length > 0 && <><dt>{tx("Gave work to")}</dt><dd className="max-h-56 overflow-y-auto">{children.map((c) => <div key={c.id}>{other(c)}</div>)}</dd></>}
    </dl>
  );
}
