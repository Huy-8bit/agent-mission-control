import { Bot, ListTree, Workflow } from "lucide-react";
import { useMemo } from "react";
import type { Agent, Task } from "@/api/types";
import { useGraph, useToolCalls } from "@/api/queries";
import { Disclosure, Section } from "@/components/layout";
import { RichText } from "@/components/markdown";
import { Empty, Gate } from "@/components/states";
import { Status, StatusIcon, Val } from "@/components/status";
import { Duration } from "@/components/time";
import { Button } from "@/components/ui/button";
import { formatInt } from "@/lib/format";
import { tr, tx } from "@/lib/i18n";
import { isLive } from "@/lib/status";
import { agentLabel } from "../graph/agent-graph";
import { tokensOf } from "./agent-detail";
import { useSupervisor } from "../team/use-supervisor";

const planIn = (input: Record<string, unknown> | null | undefined) => (typeof input?.plan === "string" && input.plan.trim() ? input.plan : undefined);

/** The plan, and who got which piece of work, with which model and with what result. */
export function AssignmentsPanel({ scope, plan, request, steps = [], onSteps }: { scope: { task_id?: string; session_id?: string }; plan?: string | null; request?: string; steps?: Task[]; onSteps: (agent: string) => void }) {
  const q = useGraph(scope);
  const calls = useToolCalls(scope);
  const leads = useSupervisor(scope.task_id ?? q.data?.tasks[0]?.id);
  // A provider that has a tool for plans puts the plan into its input. The newest one counts.
  const shown = plan || calls.rows.map((c) => ({ at: c.started_at ?? "", plan: planIn(c.input) })).filter((x) => x.plan).sort((a, b) => b.at.localeCompare(a.at))[0]?.plan;
  return (
    <Gate q={q}>
      {(g) => {
        const main = g.agents.filter((a) => a.is_main);
        const subs = g.agents.filter((a) => !a.is_main).sort((a, b) => (a.started_at ?? "").localeCompare(b.started_at ?? ""));
        const lead = main.some((a) => leads(a.session_id));
        return (
          <div className="h-full overflow-y-auto p-4">
            <div className="max-w-240 space-y-4">
              <Section title={tx("Plan")} flush={!!shown}>
                {shown ? <RichText className="border-0" text={shown} /> : <p className="text-ink-3">{tx("The agent wrote no plan of its own. The pieces of work that it gave away are below. For a plan that you approve first, use a workflow.")}</p>}
              </Section>
              {steps.length > 0 && <Section title={tx("Steps in the agent's own list")} count={steps.length} flush><ul>{steps.map((s) => <li key={s.id} className="flex min-h-8 items-center gap-2 border-b px-3 py-1 last:border-0"><StatusIcon status={s.status} /><span className="min-w-0 flex-1 [overflow-wrap:anywhere]">{s.title}</span><Status status={s.status} /></li>)}</ul></Section>}
              {main.map((a) => <Card key={a.id} a={a} title={leads(a.session_id) ? tx("Supervisor") : tx("Main agent")} assignment={request} onSteps={onSteps} />)}
              <h2 className="flex items-center gap-2 pt-1 font-semibold">{tx("Sub-agents")} <span className="tnum text-sm font-normal text-ink-3">{subs.length}</span></h2>
              {subs.length ? <Summary subs={subs} /> : <Empty icon={Bot} title={tx("No work was given to a sub-agent")}>{lead ? tx("The supervisor did everything itself. That is normal for a question or one change in one place.") : tx("The main agent did everything itself. That is normal for a question or one change in one place.")}</Empty>}
              {subs.map((a, i) => <Card key={a.id} a={a} n={i + 1} title={agentLabel(a)} from={a.parent_agent_id && subs.find((x) => x.id === a.parent_agent_id)} assignment={a.description ?? undefined} open onSteps={onSteps} />)}
              {g.truncated && <p className="text-sm text-ink-3">{tx("There are more agents than are shown here.")}</p>}
            </div>
          </div>
        );
      }}
    </Gate>
  );
}

/** How the work was spread over models: the first thing to look at to make it cheaper. */
function Summary({ subs }: { subs: Agent[] }) {
  const rows = useMemo(() => {
    const m = new Map<string, { n: number; tokens: number; known: boolean }>();
    for (const a of subs) {
      const x = m.get(a.model ?? "") ?? { n: 0, tokens: 0, known: false };
      x.n++;
      if (a.usage) { x.tokens += a.usage.input_tokens + a.usage.output_tokens; x.known = true; }
      m.set(a.model ?? "", x);
    }
    return [...m].sort((a, b) => b[1].n - a[1].n);
  }, [subs]);
  return <p className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm text-ink-2">{rows.map(([model, x]) => <span key={model}><span className="mono">{model || tx("model unknown")}</span> · {tx("{0} agents", x.n)}{x.known && <> · {tx("{0} tokens", formatInt(x.tokens))}</>}</span>)}</p>;
}

function Card({ a, n, title, from, assignment, open, onSteps }: { a: Agent; n?: number; title: string; from?: Agent | "" | null; assignment?: string; open?: boolean; onSteps: (agent: string) => void }) {
  return (
    <section aria-label={title} className="min-w-0 rounded-lg border bg-surface">
      <header className="flex flex-wrap items-center gap-x-3 gap-y-1 border-b px-3 py-2">
        <span className="flex min-w-0 items-center gap-2 font-semibold"><StatusIcon status={a.status} />{n !== undefined && <span className="tnum text-ink-3">{n}.</span>}<span className="min-w-0 [overflow-wrap:anywhere]">{title}</span></span>
        {a.agent_type && a.agent_type !== title && <span className="rounded-sm border px-1 text-xs text-ink-2">{a.agent_type}</span>}
        <Status status={a.status} />
        <Button size="sm" variant="ghost" className="ml-auto" onClick={() => onSteps(a.id)}><ListTree />{tx("See its steps")}</Button>
        <p className="flex w-full flex-wrap gap-x-4 gap-y-0.5 text-sm text-ink-3">
          <span>{tx("Model")}: <Val className="mono text-ink-2">{a.model}</Val></span>
          <span>{tx("Duration")}: <Duration from={a.started_at} to={a.ended_at} running={isLive(a.status)} /></span>
          <span className="tnum">{tx("{0} steps", a.tool_call_count)}{a.error_count > 0 && <span className="text-err"> · {tx("{0} with errors", a.error_count)}</span>}</span>
          <span className="tnum">{a.usage ? tx("{0} tokens", tokensOf(a.usage)) : tx("tokens unknown")}</span>
          {from && <span className="inline-flex items-center gap-1 [&_svg]:size-3"><Workflow />{tx("Given by {0}", agentLabel(from))}</span>}
        </p>
      </header>
      <div className="space-y-2 p-3">
        {assignment ? <Disclosure defaultOpen={open} summary={<span className="font-medium">{n === undefined ? tx("Your request") : tx("Assignment")}</span>}><RichText text={assignment} /></Disclosure> : n !== undefined && <p className="text-ink-3">{tx("The assignment was not captured.")}</p>}
        {a.error && <p className="text-err [overflow-wrap:anywhere]">{tr(a.error)}</p>}
        {a.result ? <Disclosure defaultOpen={open && !isLive(a.status)} summary={<span className="font-medium">{tx("What it reported back")}</span>}><RichText text={a.result} /></Disclosure>
          : n !== undefined && <p className="text-sm text-ink-3">{isLive(a.status) ? tx("Still working. The report appears when it ends.") : tx("No report was captured.")}</p>}
      </div>
    </section>
  );
}
