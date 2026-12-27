import { Bot, ListTree, X } from "lucide-react";
import { useState } from "react";
import { useAgent, useGraph } from "@/api/queries";
import { Disclosure, KV } from "@/components/layout";
import { Md, RichText } from "@/components/markdown";
import { Empty, Gate } from "@/components/states";
import { SimulatedBadge, Status, StatusIcon, Val } from "@/components/status";
import { Duration, RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Segmented } from "@/components/ui/controls";
import { formatInt } from "@/lib/format";
import { tr, tx } from "@/lib/i18n";
import { isLive } from "@/lib/status";
import { Conversation } from "../chat/conversation";
import { AgentGraph } from "../graph/agent-graph";
import { UsageTable } from "../panels/agent-detail";
import { AgentLine } from "./overview";
import { nameOf, useSupervisor } from "../team/use-supervisor";

/** One agent of the task beside the work: talk to it, or read what it had to do and what it reported. */
export function AgentSide({ id, taskId, onClose, onSteps }: { id: string; taskId: string; onClose?: () => void; onSteps: (id: string) => void }) {
  const q = useAgent(id);
  const [view, setView] = useState<"talk" | "about">("talk");
  const leads = useSupervisor(taskId);
  return (
    <Gate q={q}>
      {(a) => (
        <div className="flex h-full min-h-0 flex-col">
          <header className="shrink-0 border-b bg-surface px-3 pb-2">
            {onClose && <div className="flex min-h-10 items-center gap-2"><StatusIcon status={a.status} /><h2 className="min-w-0 flex-1 truncate font-semibold" title={nameOf(a, leads(a.session_id))}>{nameOf(a, leads(a.session_id))}</h2>{a.simulated && <SimulatedBadge />}<Button variant="ghost" size="iconSm" aria-label={tx("Close the agent")} onClick={onClose}><X /></Button></div>}
            <div className={onClose ? undefined : "pt-2"}><Segmented label={tx("Show")} value={view} onChange={setView} options={[{ value: "talk", label: tx("Conversation") }, { value: "about", label: tx("Details") }]} /></div>
          </header>
          {view === "talk" ? <div className="min-h-0 flex-1"><Conversation key={id} taskId={taskId} agentId={id} compact /></div> : (
            <div className="min-h-0 flex-1 space-y-3 overflow-y-auto p-3">
              <KV items={[
                [tx("Status"), <Status key="s" status={a.status} basis={a.status_basis} />],
                [tx("Role"), <Val key="r">{a.role ?? (a.is_main ? (leads(a.session_id) ? tx("Supervisor") : tx("Main agent")) : a.agent_type)}</Val>],
                [tx("Model"), <Val key="m" className="mono">{a.model}</Val>],
                [tx("Started"), <RelTime key="st" at={a.started_at} />],
                [tx("Duration"), <Duration key="d" from={a.started_at} to={a.ended_at} running={isLive(a.status)} />],
                [tx("Tool calls"), <span key="t" className="tnum">{formatInt(a.tool_call_count)}{a.error_count > 0 && <span className="text-err"> · {tx("{0} with errors", a.error_count)}</span>}</span>],
                [tx("Files"), <span key="f" className="tnum">{tx("{0} read, {1} changed", formatInt(a.files_read), formatInt(a.files_modified))}</span>],
              ]} />
              <Button size="sm" onClick={() => onSteps(a.id)}><ListTree />{tx("See its steps")}</Button>
              {a.description && <Disclosure defaultOpen={!a.result} summary={<span className="font-medium">{tx("Assignment")}</span>}><Md text={a.description} /></Disclosure>}
              {a.error && <p role="alert" className="text-err [overflow-wrap:anywhere]">{tr(a.error)}</p>}
              {a.result && <Disclosure defaultOpen summary={<span className="font-medium">{tx("What it reported back")}</span>}><RichText text={a.result} /></Disclosure>}
              <Disclosure summary={<span className="font-medium">{tx("Usage")}</span>}><UsageTable usage={a.usage} /></Disclosure>
            </div>
          )}
        </div>
      )}
    </Gate>
  );
}

/** Everybody who worked on the task. Choosing one shows it beside the list. */
export function AgentsTab({ taskId, agent, onAgent }: { taskId: string; agent?: string; onAgent: (id: string | undefined) => void }) {
  const q = useGraph({ task_id: taskId });
  const [view, setView] = useState<"list" | "graph">("list");
  const leads = useSupervisor(taskId);
  return (
    <Gate q={q}>
      {(g) => {
        if (!g.agents.length) return <Empty icon={Bot} title={tx("No agents yet")}>{tx("They appear with the first run.")}</Empty>;
        const sorted = [...g.agents].sort((a, b) => Number(b.is_main) - Number(a.is_main) || Number(b.status === "RUNNING") - Number(a.status === "RUNNING") || (b.started_at ?? "").localeCompare(a.started_at ?? ""));
        return (
          <div className="flex h-full min-h-0 flex-col">
            <div className="flex shrink-0 items-center gap-3 px-4 py-2"><span className="text-sm text-ink-2">{tx("{0} of {1} work now", g.agents.filter((a) => a.status === "RUNNING").length, g.agents.length)}</span><span className="ml-auto"><Segmented label={tx("Show as")} value={view} onChange={setView} options={[{ value: "list", label: tx("List") }, { value: "graph", label: tx("Graph") }]} /></span></div>
            {view === "graph" ? <div className="min-h-0 flex-1"><AgentGraph graph={g} selected={agent} finished onSelect={(s) => onAgent(s?.kind === "agent" ? s.id : undefined)} /></div>
              : <div className="min-h-0 flex-1 overflow-y-auto px-4 pb-4"><ul aria-label={tx("Agents")} className="max-w-240 divide-y rounded-lg border bg-surface">{sorted.map((a) => <AgentLine key={a.id} a={a} name={nameOf(a, leads(a.session_id))} selected={a.id === agent} onSelect={onAgent} />)}</ul>{g.truncated && <p className="mt-2 text-center text-sm text-ink-3">{tx("There are more agents than are shown here.")}</p>}</div>}
          </div>
        );
      }}
    </Gate>
  );
}
