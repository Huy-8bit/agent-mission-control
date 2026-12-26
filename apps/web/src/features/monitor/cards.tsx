import { Bot, BotMessageSquare, FilePenLine, ListTree, TriangleAlert } from "lucide-react";
import { useMemo } from "react";
import { Link } from "react-router";
import type { Agent } from "@/api/types";
import { SimulatedBadge, Val } from "@/components/status";
import { Duration, RelTime } from "@/components/time";
import { cn } from "@/lib/cn";
import { formatInt } from "@/lib/format";
import { tx } from "@/lib/i18n";
import { plainError, plainStep } from "@/lib/plain";
import { useTo, useWorkspaceFilter } from "@/lib/nav";
import { isLive, statusMeta, TONE_VAR } from "@/lib/status";
import { agentLabel, groupOf, isWorking, sessionLabel, type Group, type GroupBy, type Place } from "./model";
import { AgentStatus, agentStatus } from "./status";

export type ListProps = { agents: Agent[]; place: (a: Agent) => Place; by: GroupBy; waiting: ReadonlySet<string>; selected?: string; onSelect: (id: string) => void };

export function groupAgents(agents: readonly Agent[], place: (a: Agent) => Place, by: GroupBy): { group: Group; agents: Agent[] }[] {
  const m = new Map<string, { group: Group; agents: Agent[] }>();
  for (const a of agents) {
    const group = groupOf(a, place(a), by);
    const g = m.get(group.id);
    if (g) g.agents.push(a);
    else m.set(group.id, { group, agents: [a] });
  }
  // The main agent first, then in the order in which they started.
  for (const g of m.values()) g.agents.sort((a, b) => Number(b.is_main) - Number(a.is_main) || (a.started_at ?? "").localeCompare(b.started_at ?? "") || a.id.localeCompare(b.id));
  return [...m.values()].sort((a, b) => a.group.order - b.group.order);
}

export function GroupTitle({ group }: { group: Group }) {
  const to = useTo();
  const path = group.kind === "task" ? `/tasks/${group.id}` : group.kind === "session" ? `/sessions/${group.id}` : group.kind === "workspace" && group.id ? `/overview?workspace=${group.id}` : null;
  return (
    <span className="flex min-w-0 items-baseline gap-2">
      {group.kind === "session" && <span className="shrink-0 text-xs font-normal text-ink-3">{tx("Session without a task")}</span>}
      {path ? <Link to={to(path)} className="truncate hover:underline" title={group.label}>{group.label}</Link> : <span className="truncate">{group.label}</span>}
    </span>
  );
}

export function AgentCards(p: ListProps) {
  const groups = useMemo(() => groupAgents(p.agents, p.place, p.by), [p.agents, p.place, p.by]);
  return (
    <div className="h-full space-y-6 overflow-y-auto p-4">
      {groups.map(({ group, agents }) => (
        <section key={group.id} aria-label={group.label}>
          <h2 className="mb-2 flex items-baseline gap-2 font-semibold"><GroupTitle group={group} /><span className="tnum text-sm font-normal text-ink-3">{agents.length}</span></h2>
          <ul className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,300px),1fr))] gap-3">
            {agents.map((a) => <Card key={a.id} a={a} {...p} />)}
          </ul>
        </section>
      ))}
    </div>
  );
}

/** Now, then what it was given: a person first asks what an agent does, then why. */
function Card({ a, place, by, waiting, selected, onSelect }: { a: Agent } & ListProps) {
  const { session, task } = place(a);
  const working = isWorking(a);
  const Icon = a.is_main ? BotMessageSquare : Bot;
  const here = useWorkspaceFilter();
  const place2 = [by !== "workspace" && !here && session?.workspace.name, by !== "task" && (task?.title ?? (session && sessionLabel(session)))].filter(Boolean).join(" · ");
  return (
    <li style={{ borderTopColor: TONE_VAR[statusMeta(agentStatus(a, waiting)).tone] }}
      className={cn("relative flex min-h-38 flex-col gap-2 rounded-lg border border-t-2 bg-surface p-3 [contain-intrinsic-size:auto_160px] [content-visibility:auto] hover:border-x-line-strong hover:border-b-line-strong", selected === a.id && "outline-2 outline-accent")}>
      <div className="flex items-start gap-2">
        <Icon className="mt-0.5 size-4 shrink-0 text-ink-3" aria-hidden />
        <div className="min-w-0 flex-1">
          <button type="button" aria-pressed={selected === a.id} onClick={() => onSelect(a.id)} title={agentLabel(a)} className="block max-w-full truncate text-left font-semibold after:absolute after:inset-0">{agentLabel(a)}</button>
          <p className="truncate text-xs text-ink-3">{a.is_main ? tx("Main agent") : tx("Sub-agent")}{!a.is_main && a.agent_type && a.agent_type !== agentLabel(a) && ` · ${a.agent_type}`}{a.model && <> · <span className="mono">{a.model}</span></>}</p>
        </div>
        {a.simulated && <SimulatedBadge />}
        <AgentStatus a={a} waiting={waiting} />
      </div>
      {working && <p className="line-clamp-2 text-sm [overflow-wrap:anywhere]"><span className="text-ink-3">{tx("Now")}: </span>{(a.activity && plainStep(a.activity)) ?? <Val why={tx("The provider reports no current activity.")}>{null}</Val>}</p>}
      {!working && a.error ? <p className="line-clamp-2 text-sm text-err [overflow-wrap:anywhere]">{plainError(a.error)}</p>
        : !working && a.result ? <p className="line-clamp-2 text-sm [overflow-wrap:anywhere]"><span className="text-ink-3">{tx("Result")}: </span>{a.result}</p> : null}
      {a.description && <p className="line-clamp-2 text-sm text-ink-2 [overflow-wrap:anywhere]"><span className="text-ink-3">{tx("Given")}: </span>{a.description}</p>}
      <div className="mt-auto space-y-1 text-xs text-ink-3">
        {place2 && <p className="truncate" title={place2}>{place2}</p>}
        <p className="flex flex-wrap items-center gap-x-3 gap-y-1 [&_svg]:size-3 [&>span]:inline-flex [&>span]:items-center [&>span]:gap-1">
          <Duration from={a.started_at} to={a.ended_at} running={isLive(a.status)} />
          <span className="tnum" title={tx("Steps")}><ListTree aria-hidden />{tx("{0} steps", formatInt(a.tool_call_count))}</span>
          {a.files_modified > 0 && <span className="tnum"><FilePenLine aria-hidden />{tx("{0} files changed", formatInt(a.files_modified))}</span>}
          {a.error_count > 0 && <span className="tnum text-err" title={tx("Only the steps of this agent itself")}><TriangleAlert aria-hidden />{a.is_main ? tx("{0} errors by the main agent", formatInt(a.error_count)) : tx("{0} errors", formatInt(a.error_count))}</span>}
          <span className="ml-auto"><RelTime at={a.last_activity_at} className="tnum" /></span>
        </p>
      </div>
    </li>
  );
}
