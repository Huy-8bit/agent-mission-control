import { MessagesSquare } from "lucide-react";
import { useMemo, useRef, useState } from "react";
import { useActivity, useAgent, useApprovals, useDeleteMessage, useEvents, useGraph, useIsAdmin, useSession, useTask, type ScopeIds } from "@/api/queries";
import type { ActivityItem, Agent, StageTask, TaskDetail } from "@/api/types";
import { Disclosure } from "@/components/layout";
import { Md } from "@/components/markdown";
import { Empty, ErrorState, RowSkeleton } from "@/components/states";
import { StatusIcon } from "@/components/status";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/controls";
import { tr, tx } from "@/lib/i18n";
import { statusMeta } from "@/lib/status";
import { activityTitle } from "../activity/activity-list";
import { ApprovalCard } from "../panels/approvals";
import { supervises } from "../team/crew";
import { DropZone } from "./attachments";
import { MessageBox, useCompose } from "./message-box";
import { ownWords } from "./text";
import { buildThread, reachOf } from "./thread";
import { ScrollBox, Thread, Working } from "./thread-view";

const LIVE_RUN = ["QUEUED", "DISPATCHED", "RUNNING"];
const NO_AGENTS: Agent[] = [];

/** The stage that a person most likely means: the one that works or waits, else the last that has talked. */
export const presentStage = (stages: readonly StageTask[]) => stages.find((s) => s.active_execution_id || s.status === "WAITING_FOR_USER" || s.status === "WAITING_FOR_APPROVAL") ?? stages.find((s) => s.status !== "COMPLETED") ?? stages.at(-1);

export type ConversationProps = {
  /** At least one of the first two. With only a session, its task is found through it. */
  taskId?: string; sessionId?: string;
  /** Talk to this agent only, and show only what concerns it. */
  agentId?: string;
  /** For a side panel. */
  compact?: boolean;
  /** The permission requests are shown by the page next to it, so only a line points there. */
  asksElsewhere?: boolean;
};

/** Everything between a person and the agents of a task or a session, in one thread, with the box to write in. */
export function Conversation({ taskId, sessionId, agentId, compact, asksElsewhere }: ConversationProps) {
  const session = useSession(taskId ? undefined : sessionId);
  const id = taskId ?? session.data?.task_ids[0];
  const task = useTask(id);
  const [stage, setStage] = useState<string>();
  const error = task.error ?? session.error;
  if ((id && !task.data) || (!taskId && sessionId && !session.data)) return error ? <ErrorState error={error} retry={() => { void task.refetch(); void session.refetch(); }} /> : <RowSkeleton rows={8} />;
  const t = task.data;
  if (t?.workflow && t.stages.length && !sessionId && !agentId) {
    const now = t.stages.find((s) => s.id === stage) ?? presentStage(t.stages);
    return (
      <div className="flex h-full min-h-0 flex-col">
        <div className="flex shrink-0 items-center gap-2 border-b bg-surface px-3 py-1.5 text-sm text-ink-2"><span className="shrink-0">{tx("Conversation of the stage")}</span>
          <Select size="sm" className="min-w-0" label={tx("Stage")} value={now?.id} onChange={setStage} options={t.stages.map((s) => ({ value: s.id, text: tr(s.stage?.name) ?? s.title, label: <span className="flex items-center gap-1.5"><StatusIcon status={s.status} />{s.stage?.index}. {tr(s.stage?.name)}</span> }))} /></div>
        {now && <div className="min-h-0 flex-1"><Conversation key={now.id} taskId={now.id} compact={compact} /></div>}
      </div>
    );
  }
  return <Talk key={`${id}:${sessionId}:${agentId}`} t={t} sessionId={sessionId} agentId={agentId} compact={compact} asksElsewhere={asksElsewhere} />;
}

function Talk({ t, sessionId, agentId, compact, asksElsewhere }: { t: TaskDetail | undefined; sessionId?: string; agentId?: string; compact?: boolean; asksElsewhere?: boolean }) {
  const admin = useIsAdmin();
  const scope: ScopeIds = sessionId ? { session_id: sessionId } : { task_id: t?.id };
  const agent = useAgent(agentId);
  const sub = !!agent.data && !agent.data.is_main;
  const graph = useGraph(sessionId ? { session_id: sessionId } : { task_id: t?.id });
  const says = useEvents({ ...scope, agent_id: sub ? agentId : undefined, type: "message.*" }, { enabled: !agentId || !!agent.data });
  const acts = useActivity({ ...scope, agent_id: agentId }, { limit: 100 });
  const pending = useApprovals({ ...scope, status: "PENDING" }).rows;
  const session = useSession(sessionId ?? agent.data?.session_id ?? t?.sessions[0]?.id).data;
  const drop = useDeleteMessage();
  const input = useRef<HTMLTextAreaElement>(null);
  const compose = useCompose(agentId ? `agent:${agentId}` : sessionId ? `session:${sessionId}` : `task:${t?.id}`, t?.workspace_id ?? session?.workspace.id);

  const agents = graph.data?.agents ?? NO_AGENTS;
  const mains = useMemo(() => new Set([...agents, ...(agent.data ? [agent.data] : [])].filter((a) => a.is_main).map((a) => a.id)), [agents, agent.data]);
  const executions = useMemo(() => (t?.executions ?? []).filter((x) => !sessionId || x.session_id === sessionId), [t, sessionId]);
  const more = says.hasNextPage || acts.hasNextPage;
  const entries = useMemo(() => {
    const oldest = (l: { at: string }[]) => l.reduce<string | undefined>((m, x) => (!m || x.at < m ? x.at : m), undefined);
    const from = reachOf([{ more: says.hasNextPage, oldest: oldest(says.rows.map((e) => ({ at: e.timestamp }))) }, { more: acts.hasNextPage, oldest: oldest(acts.rows) }]);
    return buildThread({ events: says.rows, messages: (t?.messages ?? []).filter((m) => !sessionId || m.session_id === sessionId), activity: acts.rows, executions, task: t, mains, agentId, from, whole: !more });
  }, [says.rows, acts.rows, says.hasNextPage, acts.hasNextPage, more, t, executions, mains, agentId, sessionId]);

  const asked = pending.filter((a) => !agentId || a.agent_id === agentId);
  const active = executions.find((x) => LIVE_RUN.includes(x.status));
  const running = agents.filter((a) => !a.is_main && a.status === "RUNNING");
  const live = sub ? agent.data?.status === "RUNNING" : active ? active.status === "RUNNING" : session?.status === "ACTIVE";
  const doing: ActivityItem | undefined = acts.rows.find((a) => a.status === "RUNNING");

  // Who is a main agent decides what is a bubble, so the thread waits for it. An error there costs only that.
  if (!says.data || (!graph.data && !graph.error && !!(sessionId ?? t?.id))) return says.error ? <ErrorState error={says.error} retry={() => void says.refetch()} /> : <RowSkeleton rows={8} />;
  const mark = `${entries.length}:${entries.at(-1)?.key ?? ""}:${asked.length}:${live}`;
  return (
    <DropZone className="flex h-full min-h-0 flex-col" disabled={!admin} onFiles={compose.uploads.add}>
      <ScrollBox mark={mark} compact={compact}>
        {/* Room below the last line, so that the round button of the assistant covers nothing. */}
        <div className="pb-14">
        {sub && agent.data?.description && <div className="mx-auto mb-4 max-w-280 rounded-lg border bg-surface px-3 py-2"><Disclosure defaultOpen={!entries.length} summary={<span className="font-medium">{supervises(agent.data.session_id, t?.executions ?? [], agents) ? tx("What the supervisor asked of it") : tx("What the main agent asked of it")}</span>}><Md text={agent.data.description} /></Disclosure></div>}
        {!entries.length && !asked.length && !live && !active && <Empty icon={MessagesSquare} title={tx("No messages yet")}>{t && !t.executions.length && !t.sessions.length ? tx("The conversation begins with the first run of this task.") : tx("Nothing was said here so far.")}</Empty>}
        <Thread entries={entries} more={more} busy={says.isFetchingNextPage || acts.isFetchingNextPage || drop.isPending} onMore={() => { if (says.hasNextPage) void says.fetchNextPage(); if (acts.hasNextPage) void acts.fetchNextPage(); }}
          onCancel={admin && t ? (m) => drop.mutate({ id: t.id, message_id: m.id }) : undefined}
          onEdit={admin && t ? (m) => { compose.take(ownWords(m.text), m.attachments); drop.mutate({ id: t.id, message_id: m.id }); input.current?.focus(); } : undefined}>
          {acts.error && !acts.data && <li className="text-center text-sm text-ink-3">{tx("The steps between the messages could not be loaded.")} <Button variant="link" size="sm" onClick={() => void acts.refetch()}>{tx("Try again")}</Button></li>}
          {asksElsewhere ? asked.length > 0 && <li className="text-center text-sm text-ink-2">{tx("A permission request is waiting. It is shown under Progress.")}</li>
            : asked.map((a) => <li key={a.id}><ApprovalCard a={a} hideTask /></li>)}
          {!asked.length && (active && active.status !== "RUNNING" ? <Working waits>{tx("Waiting for the machine to start the agent")}</Working>
            : live && <Working>{doing ? <>{activityTitle(doing)}{doing.names[0] && <span className="mono text-ink-3"> {doing.names[0]}</span>}{!doing.agent_is_main && !sub && <span className="text-ink-3"> · {doing.agent_name}</span>}</> : tx("The agent is working")}</Working>)}
          {sub && !live && agent.data && <li className="flex items-center gap-1.5 text-sm text-ink-3"><StatusIcon status={agent.data.status} />{statusMeta(agent.data.status).label}</li>}
        </Thread>
        </div>
      </ScrollBox>
      <MessageBox taskId={t?.id} sessionId={sessionId} agentId={agentId} agents={running} active={active} compose={compose} compact={compact} inputRef={input} />
    </DropZone>
  );
}
