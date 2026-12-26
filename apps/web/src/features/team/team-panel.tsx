import { ChevronRight } from "lucide-react";
import { useState } from "react";
import { useGraph, useTask } from "@/api/queries";
import type { Agent, TaskDetail } from "@/api/types";
import { Section } from "@/components/layout";
import { SimulatedBadge, StatusIcon } from "@/components/status";
import { Duration } from "@/components/time";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { tr, tx } from "@/lib/i18n";
import { plainStep } from "@/lib/plain";
import { statusMeta, TONE_TEXT } from "@/lib/status";
import { plainText } from "../chat/text";
import { agentLabel } from "../monitor/model";
import { lastRun } from "../tasks/place";

/** Finished workers beyond this many are folded into one line. */
const FOLD = 4;

const busy = (a: Agent) => a.status === "RUNNING" || a.status.startsWith("WAITING") || (a.status === "IDLE" && !a.ended_at);
const failed = (a: Agent) => a.status === "FAILED" || a.status === "DENIED";
/** At work first, then what went wrong, then what is done, then what nobody knows. */
const rank = (a: Agent) => (busy(a) ? 0 : failed(a) ? 1 : a.status === "COMPLETED" ? 2 : 3);
const firstLine = (s: string) => plainText(s).split("\n").find((l) => l.trim())?.trim() ?? "";

/** The current step, or for a finished agent the first line of what it reported. Only what was observed. */
function lineOf(a: Agent): string {
  if (busy(a)) return a.activity ? plainStep(a.activity) : tx("Current step unknown");
  const said = a.error ? tr(a.error) : a.result;
  return said ? firstLine(said) : tx("No report");
}

type Row = { a: Agent; sub: boolean };
/** Every worker with its own workers below it, indented once. */
function groupsOf(workers: readonly Agent[]): Row[][] {
  const ids = new Set(workers.map((a) => a.id));
  const order = (a: Agent, b: Agent) => rank(a) - rank(b) || (a.started_at ?? "").localeCompare(b.started_at ?? "");
  const seen = new Set<string>();
  const below = (id: string): Agent[] => workers.filter((w) => w.parent_agent_id === id && !seen.has(w.id)).flatMap((w) => { seen.add(w.id); return [w, ...below(w.id)]; });
  return workers
    .filter((a) => !a.parent_agent_id || !ids.has(a.parent_agent_id))
    .map((a): Row[] => { seen.add(a.id); return [{ a, sub: false }, ...below(a.id).sort(order).map((x) => ({ a: x, sub: true }))]; })
    .sort((x, y) => Math.min(...x.map((r) => rank(r.a))) - Math.min(...y.map((r) => rank(r.a))) || order((x[0] as Row).a, (y[0] as Row).a));
}

function Line({ a, name, sub, selected, onSelect }: { a: Agent; name: string; sub?: boolean; selected?: boolean; onSelect: (id: string) => void }) {
  const m = statusMeta(a.status);
  const role = a.is_main ? null : (a.role ?? a.agent_type);
  return (
    <li>
      <button type="button" aria-pressed={selected} onClick={() => onSelect(a.id)} className={cn("flex w-full min-w-0 items-start gap-2.5 px-3 py-2 text-left hover:bg-hover", sub && "pl-9", selected && "bg-selected")}>
        <StatusIcon status={a.status} className="mt-1" />
        <span className="min-w-0 flex-1">
          <span className="flex min-w-0 flex-wrap items-baseline gap-x-2"><span className={cn("max-w-full min-w-0 [overflow-wrap:anywhere] max-sm:line-clamp-2 sm:truncate", a.is_main ? "font-semibold" : "font-medium")}>{name}</span>{role && role !== name && <span className="shrink-0 text-xs text-ink-3">{role}</span>}</span>
          <span className="block truncate text-sm text-ink-2"><span className={TONE_TEXT[m.tone]}>{m.label}</span> · {lineOf(a)}</span>
        </span>
        <span className="tnum shrink-0 text-xs leading-5 text-ink-3"><Duration from={a.started_at} to={a.ended_at} running={busy(a)} /></span>
      </button>
    </li>
  );
}

/** Who works on the task: the main agent on top, its workers below, those at work first. */
export function TeamPanel({ t, selected, onAgent, onAll }: { t: TaskDetail; selected?: string; onAgent: (id: string) => void; onAll?: () => void }) {
  const q = useGraph({ task_id: t.id });
  const [all, setAll] = useState(false);
  const run = t.executions.find((x) => x.id === t.active_execution_id) ?? lastRun(t);
  const live = !!t.active_execution_id;
  if (!q.data) return null;
  // The run of now, not the agents of earlier attempts.
  const mine = q.data.agents.filter((a) => a.session_id === run?.session_id);
  const agents = mine.length ? mine : live && (run?.status === "QUEUED" || run?.status === "DISPATCHED") ? [] : q.data.agents;
  const main = agents.filter((a) => a.is_main).sort((a, b) => Number(busy(b)) - Number(busy(a)) || (b.started_at ?? "").localeCompare(a.started_at ?? ""))[0];
  const workers = agents.filter((a) => !a.is_main && (!main || a.session_id === main.session_id));
  if (!main && !workers.length && !live) return null;

  const count = (f: (a: Agent) => boolean) => workers.filter(f).length;
  const summary = ([
    [count((a) => rank(a) === 0), tx("{0} working", count((a) => rank(a) === 0))],
    [count((a) => rank(a) === 2), tx("{0} finished", count((a) => rank(a) === 2))],
    [count(failed), tx("{0} with an error", count(failed))],
    [count((a) => rank(a) === 3), tx("{0} not known", count((a) => rank(a) === 3))],
  ] as const).filter(([n]) => n > 0).map(([, s]) => s).join(" · ");

  const groups = groupsOf(workers);
  const done = groups.filter((g) => g.every((r) => r.a.status === "COMPLETED"));
  const many = done.flat().length;
  const folded = many > FOLD && !all && !done.flat().some((r) => r.a.id === selected);
  const rows = groups.filter((g) => !folded || !done.includes(g)).flat();
  const note = workers.length ? null : run?.config.team === "solo" ? tx("One agent does this work") : run?.config.team === "lead" ? (live ? tx("No work has been given to a worker yet") : tx("No work was given to a worker")) : null;

  return (
    <Section title={live ? tx("Team at work") : tx("The team")} flush actions={<>
      {main?.simulated && <SimulatedBadge />}
      {onAll && workers.length > 0 && <Button variant="ghost" size="sm" onClick={onAll}>{tx("All agents")}</Button>}
    </>}>
      {summary && <p className="tnum border-b px-3 py-1.5 text-sm text-ink-2">{summary}</p>}
      {!main && !workers.length ? <p className="px-3 py-2 text-sm text-ink-3">{tx("No agent has reported yet")}</p> : (
        <ul aria-label={tx("The team")} className="divide-y">
          {main && <Line a={main} name={tx("Main agent")} selected={main.id === selected} onSelect={onAgent} />}
          {rows.map((r) => <Line key={r.a.id} a={r.a} name={agentLabel(r.a)} sub={r.sub} selected={r.a.id === selected} onSelect={onAgent} />)}
        </ul>
      )}
      {many > FOLD && <button type="button" aria-expanded={!folded} onClick={() => setAll(folded)} className="flex w-full items-center gap-1.5 border-t px-3 py-1.5 text-left text-sm text-ink-2 hover:bg-hover"><ChevronRight className={cn("size-3.5 transition-transform", !folded && "rotate-90")} aria-hidden />{tx("{0} workers finished", many)}</button>}
      {(note || run?.config.team_auto) && <p className="border-t px-3 py-1.5 text-sm text-ink-3">{note}{note && run?.config.team_auto && " · "}{run?.config.team_auto && <span className="text-xs">{tx("Chosen automatically by the size of the work")}</span>}</p>}
      {q.data.truncated && <p className="border-t px-3 py-1.5 text-sm text-ink-3">{tx("There are more agents than are shown here.")}</p>}
    </Section>
  );
}

/** The team of one stage of a workflow. */
export function StageTeam({ id, selected, onAgent }: { id: string; selected?: string; onAgent: (id: string) => void }) {
  const t = useTask(id).data;
  return t ? <TeamPanel t={t} selected={selected} onAgent={onAgent} /> : null;
}
