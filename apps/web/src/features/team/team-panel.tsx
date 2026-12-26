import { ChevronRight } from "lucide-react";
import { useState } from "react";
import { useExecutionTargets, useGraph, useIsAdmin, useProjects, useTask } from "@/api/queries";
import type { Agent, ExecConfig, TaskDetail } from "@/api/types";
import { Section } from "@/components/layout";
import { Meter } from "@/components/meter";
import { ModelBadge } from "@/components/model-badge";
import { RoleAvatar, roleLook } from "@/components/role";
import { SimulatedBadge, StatusPill } from "@/components/status";
import { Duration } from "@/components/time";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { tr, tx } from "@/lib/i18n";
import { plainStep } from "@/lib/plain";
import { plainText } from "../chat/text";
import { agentLabel } from "../monitor/model";
import { findTarget, fromExecConfig } from "../tasks/form";
import { lastRun } from "../tasks/place";
import { Available, Branch, CARDS, CrewPreview, Trunk } from "./crew-view";
import { useHasWorkers } from "./team-choice";
import { supervises } from "./crew";

/** Finished workers beyond this many are folded into one line. */
const FOLD = 4;
const OVER = ["COMPLETED", "CANCELLED"];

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

/** A worker and, below it, the workers that it started itself. */
type Family = { head: Agent; below: Agent[] };
function familiesOf(workers: readonly Agent[]): Family[] {
  const ids = new Set(workers.map((a) => a.id));
  const order = (a: Agent, b: Agent) => rank(a) - rank(b) || (a.started_at ?? "").localeCompare(b.started_at ?? "");
  const seen = new Set<string>();
  const below = (id: string): Agent[] => workers.filter((w) => w.parent_agent_id === id && !seen.has(w.id)).flatMap((w) => { seen.add(w.id); return [w, ...below(w.id)]; });
  return workers
    .filter((a) => !a.parent_agent_id || !ids.has(a.parent_agent_id))
    .map((head): Family => { seen.add(head.id); return { head, below: below(head.id).sort(order) }; })
    .sort((x, y) => order(x.head, y.head));
}
const all = (f: Family) => [f.head, ...f.below];
/** A family stands where its most urgent member belongs. */
const laneOf = (f: Family) => Math.min(...all(f).map(rank));
const LANES = [tx("Working now"), tx("With a problem"), tx("Finished"), tx("Not known")];

type Pick = { selected?: string; onSelect: (id: string) => void };

/** One agent: what the work is, who does it on which model, where it stands. */
function Card({ a, name, main, lead, about, selected, onSelect }: { a: Agent; name: string; main?: boolean; /** A main agent that directs workers. */ lead?: boolean; about?: string } & Pick) {
  const role = a.role ?? a.agent_type;
  const label = main ? about : role ? roleLook(role).label : tx("Role unknown");
  return (
    <button type="button" aria-pressed={a.id === selected} onClick={() => onSelect(a.id)}
      className={cn("flex w-full min-w-0 flex-col gap-1.5 rounded-lg border bg-surface p-2.5 text-left hover:bg-hover", failed(a) && "border-err/50", a.id === selected && "border-accent bg-selected")}>
      <span className="flex w-full min-w-0 items-start gap-2.5">
        <RoleAvatar role={lead ? "supervisor" : role} main={main && !lead} size={main ? "md" : "sm"} />
        <span className="flex min-w-0 flex-1 flex-col">
          <span className={cn("line-clamp-2 [overflow-wrap:anywhere]", main ? "font-semibold" : "font-medium")}>{name}</span>
          <span className="flex min-w-0 items-baseline gap-2 text-xs text-ink-3">
            <span className="min-w-0 truncate">{label}</span>
            <span className="tnum ml-auto shrink-0"><Duration from={a.started_at} to={a.ended_at} running={busy(a)} /></span>
          </span>
        </span>
      </span>
      {/* The whole width of the card, so that state and model stay on one line. */}
      <span className="flex w-full min-w-0 items-center gap-1.5">
        <StatusPill status={a.status} className="shrink-0" />
        <ModelBadge model={a.model} />
      </span>
      <span className="line-clamp-2 text-sm text-ink-2 [overflow-wrap:anywhere]">{lineOf(a)}</span>
    </button>
  );
}

function FamilyItem({ f, ...p }: { f: Family } & Pick) {
  const name = agentLabel(f.head);
  return (
    <li className="min-w-0">
      <Card a={f.head} name={name} {...p} />
      {f.below.length > 0 && (
        <ul aria-label={tx("Workers of {0}", name)} className="mt-1.5 ml-4 space-y-1.5 border-l-2 border-line-strong pl-2.5">
          {f.below.map((a) => <li key={a.id}><Card a={a} name={agentLabel(a)} {...p} /></li>)}
        </ul>
      )}
    </li>
  );
}

/** The crew that the run was told about, before any of it works. */
function Planned({ config }: { config: ExecConfig }) {
  const models = findTarget(useExecutionTargets().data ?? [], `${config.machine_id}|${config.provider}`)?.models ?? [];
  if (!config.workers?.length) return null;
  return (
    <div>
      <Branch label={tx("Ready to be called on, not started")} extra={<span className="tnum text-xs font-normal text-ink-3">{config.workers.length}</span>} />
      <ul aria-label={tx("Ready to be called on, not started")} className={CARDS}>
        {config.workers.map((w) => <Available key={w.key} role={w.key} name={tr(w.name)} model={w.model} models={models}>{w.model ? undefined : <span className="text-xs text-ink-3">{tx("No model fixed")}</span>}</Available>)}
      </ul>
    </div>
  );
}

/** Before the first run: who would do it. */
function Expected({ t }: { t: TaskDetail }) {
  const admin = useIsAdmin();
  const targets = useExecutionTargets(admin).data ?? [];
  const projects = useProjects().data;
  const x = fromExecConfig(t.exec_config);
  const target = findTarget(targets, x.target);
  const has = useHasWorkers(target);
  if (x.team === "solo" || !has) return (
    <Section title={tx("The team")}><p className="flex items-center gap-2.5 text-sm text-ink-2"><RoleAvatar role="supervisor" size="sm" />{tx("One agent will do this task.")}</p></Section>
  );
  return (
    <div className="space-y-1.5">
      <p className="text-sm text-ink-2">{x.team === "lead" ? tx("When it runs, a supervisor splits the work among workers.") : tx("When it runs, a supervisor splits the work among workers, unless it is one short question.")}</p>
      <CrewPreview exec={x} target={target} project={projects?.find((p) => p.id === t.project_id)} />
    </div>
  );
}

/** Who works on the task: the supervisor on top, its workers below, those at work first. */
export function TeamPanel({ t, selected, onAgent, onAll }: { t: TaskDetail; selected?: string; onAgent: (id: string) => void; onAll?: () => void }) {
  const q = useGraph({ task_id: t.id });
  const [open, setOpen] = useState(false);
  const run = t.executions.find((x) => x.id === t.active_execution_id) ?? lastRun(t);
  const live = !!t.active_execution_id;
  if (!q.data) return null;
  // The run of now, not the agents of earlier attempts.
  const mine = q.data.agents.filter((a) => a.session_id === run?.session_id);
  const agents = mine.length ? mine : live && (run?.status === "QUEUED" || run?.status === "DISPATCHED") ? [] : q.data.agents;
  const main = agents.filter((a) => a.is_main).sort((a, b) => Number(busy(b)) - Number(busy(a)) || (b.started_at ?? "").localeCompare(a.started_at ?? ""))[0];
  const workers = agents.filter((a) => !a.is_main && (!main || a.session_id === main.session_id));
  if (!main && !workers.length && !live) return !run && !t.workflow && !t.stage && t.origin !== "discovered" && t.origin !== "inferred" && !OVER.includes(t.status) ? <Expected t={t} /> : null;

  const config = run?.config;
  const lead = main ? supervises(main.session_id, t.executions, agents) : config?.team === "lead";
  const done = workers.filter((a) => a.status === "COMPLETED").length;
  const families = familiesOf(workers);
  const finished = families.filter((f) => laneOf(f) === 2);
  const many = finished.flatMap(all).length;
  const folded = many > FOLD && !open && !finished.flatMap(all).some((a) => a.id === selected);
  const note = workers.length ? null
    : config?.team === "solo" ? tx("One agent does this work")
    : config?.team !== "lead" ? null
    : !live ? tx("No work was given to a worker")
    : main?.status === "RUNNING" ? tx("The supervisor is still reading and planning. No worker has started yet.")
    : tx("No work has been given to a worker yet");
  const pick = { selected, onSelect: onAgent };

  return (
    <Section title={live ? tx("Team at work") : tx("The team")} actions={<>
      {main?.simulated && <SimulatedBadge />}
      {onAll && workers.length > 0 && <Button variant="ghost" size="sm" onClick={onAll}>{tx("All agents")}</Button>}
    </>}>
      {workers.length > 0 && (
        <div className="mb-3 flex flex-wrap items-center gap-x-3 gap-y-1">
          <p className="tnum text-sm font-medium">{tx("{0} of {1} workers finished", done, workers.length)}</p>
          <Meter className="max-w-60 min-w-24 flex-1" value={done} max={workers.length} tone="ok" label={tx("Workers finished")} />
        </div>
      )}
      {note && <p className="mb-2 text-sm text-ink-2">{note}</p>}
      {!main && !workers.length ? <p className="text-sm text-ink-3">{tx("No agent has reported yet")}</p> : null}
      <ul aria-label={tx("The team")}>
        {main && <li><Card a={main} main lead={lead} name={lead ? tx("Supervisor") : tx("Main agent")} about={lead ? tx("Splits the work and checks the result") : undefined} {...pick} /></li>}
        {(families.length > 0 || (live && !!config?.workers?.length)) && (
          <li>
            <Trunk>
              {LANES.map((title, lane) => {
                const list = families.filter((f) => laneOf(f) === lane);
                if (!list.length) return null;
                const fold = lane === 2 && many > FOLD;
                return (
                  <div key={title}>
                    <Branch label={title} extra={<span className="tnum text-xs font-normal text-ink-3">{list.flatMap(all).length}</span>} />
                    {fold && <button type="button" aria-expanded={!folded} onClick={() => setOpen(folded)} className="mb-1.5 flex w-full items-center gap-1.5 rounded-md border px-2.5 py-1.5 text-left text-sm text-ink-2 hover:bg-hover"><ChevronRight className={cn("size-3.5 transition-transform", !folded && "rotate-90")} aria-hidden />{tx("{0} workers finished", many)}</button>}
                    {!(fold && folded) && <ul className={CARDS}>{list.map((f) => <FamilyItem key={f.head.id} f={f} {...pick} />)}</ul>}
                  </div>
                );
              })}
              {live && !workers.length && config && <Planned config={config} />}
            </Trunk>
          </li>
        )}
      </ul>
      {config?.team_auto && <p className="mt-2 text-xs text-ink-3">{tx("Chosen automatically")}</p>}
      {q.data.truncated && <p className="mt-2 text-sm text-ink-3">{tx("There are more agents than are shown here.")}</p>}
    </Section>
  );
}

/** The team of one stage of a workflow. */
export function StageTeam({ id, selected, onAgent }: { id: string; selected?: string; onAgent: (id: string) => void }) {
  const t = useTask(id).data;
  return t ? <TeamPanel t={t} selected={selected} onAgent={onAgent} /> : null;
}
