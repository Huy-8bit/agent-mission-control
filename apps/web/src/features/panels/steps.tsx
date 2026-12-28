import { ArrowDown, Bot, ChevronsDownUp, ChevronsUpDown, CircleCheck, Hourglass, ListChecks, LoaderCircle, ShieldCheck, ShieldQuestionMark, User, X } from "lucide-react";
import { memo, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import type { AmcEvent, PermissionChange, ToolCall } from "@/api/types";
import { PermissionEntry, type PermissionLog } from "../tasks/permission-log";
import { useApprovals, useEvents, useGraph, useToolCalls } from "@/api/queries";
import { CopyButton } from "@/components/layout";
import { Md } from "@/components/markdown";
import { Empty, ErrorState, RowSkeleton } from "@/components/states";
import { Status, StatusIcon } from "@/components/status";
import { Duration } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/controls";
import { cn } from "@/lib/cn";
import { formatClock, formatDateTime } from "@/lib/format";
import { useStored } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { eventText, ownWords } from "../chat/text";
import { ApprovalCard } from "./approvals";
import { ExitCode } from "./tool-calls";
import { useSupervisor } from "../team/use-supervisor";

type Scope = { session_id?: string; task_id?: string };
/** What the page knows about the work as a whole. */
export type Phase = "waiting" | "live" | "idle" | "over";
type Item = { at: string; key: string } & ({ call: ToolCall; n?: number } | { say: AmcEvent } | { change: PermissionChange });

const text = (v: unknown): string | undefined => (typeof v === "string" && v.trim() ? v : undefined);
const file = (p: string | undefined) => p?.split(/[\\/]/).slice(-2).join("/");

/** One plain sentence about a call. Its parts come from the input; nothing is guessed. */
export function stepTitle(c: ToolCall): string {
  const i = c.input ?? {};
  const path = file(text(i.file_path) ?? text(i.path) ?? text(i.notebook_path));
  const about = text(i.description);
  switch (c.kind) {
    case "command": return about ?? tx("Run a command");
    case "file_read": return path ? tx("Read {0}", path) : tx("Read a file");
    case "file_write": return path ? tx("Write {0}", path) : tx("Write a file");
    case "search": { const p = text(i.pattern) ?? text(i.query); return p ? tx("Search for “{0}”", p) : tx("Search"); }
    case "agent": return about ? tx("Give work to a sub-agent: {0}", about) : tx("Give work to a sub-agent");
    case "web": { const p = text(i.query) ?? text(i.url); return p ? tx("Look on the web: {0}", p) : tx("Look on the web"); }
  }
  const skill = c.name === "Skill" ? text(i.skill) ?? text(i.command) : undefined;
  return skill ? tx("Use the skill {0}", skill) : tx("Use {0}", c.name);
}

function inputOf(c: ToolCall): string | null {
  if (c.command) return c.command;
  const entries = Object.entries(c.input ?? {}).filter(([, v]) => v !== null && v !== "");
  if (entries.length) return entries.map(([k, v]) => { const s = typeof v === "string" ? v : JSON.stringify(v, null, 2); return `${k}: ${s.includes("\n") ? `\n${s}` : s}`; }).join("\n");
  return c.input_summary;
}
function noOutput(c: ToolCall): string {
  if (c.status === "RUNNING") return tx("Still running. The output appears when the step ends.");
  if (c.kind === "file_read" || c.kind === "file_write") return tx("The content of files is not stored. Changes are in the tab Changes.");
  return tx("No output text was recorded.");
}

/** Text of a step, low at first so that many steps stay readable. */
function Box({ label, value, tone, note, rich }: { label: string; value: string | null; tone?: "err"; note?: ReactNode; rich?: boolean }) {
  const [all, setAll] = useState(false);
  const [long, setLong] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => { const el = ref.current; if (el && !all) setLong(el.scrollHeight > el.clientHeight + 4); }, [value, all]);
  return (
    <div className="min-w-0 overflow-hidden rounded-md border bg-bg">
      <div className="flex h-6 items-center gap-2 border-b px-2 text-xs text-ink-3">
        <span className={cn("font-medium", tone === "err" ? "text-err" : "text-ink-2")}>{label}</span>{note}
        {value && <span className="ml-auto flex items-center gap-1">
          {(long || all) && <button type="button" className="inline-flex items-center gap-1 rounded-sm px-1 hover:text-ink [&_svg]:size-3" aria-expanded={all} onClick={() => setAll(!all)}>{all ? <ChevronsDownUp /> : <ChevronsUpDown />}{all ? tx("Show less") : tx("Show all")}</button>}
          <CopyButton text={value} />
        </span>}
      </div>
      {value ? <div ref={ref} role="group" tabIndex={long && !all ? 0 : undefined} aria-label={label} className={cn("px-2.5 py-1.5 [overflow-wrap:anywhere]", !rich && "mono whitespace-pre-wrap", !all && (rich ? "max-h-[max(18rem,50vh)] overflow-auto" : "max-h-[max(9rem,30vh)] overflow-auto"), tone === "err" && "text-err")}>{rich ? <Md text={value} /> : value}</div>
        : null}
    </div>
  );
}

const Row = ({ icon, children, last }: { icon: ReactNode; children: ReactNode; last?: boolean }) => (
  <li className="relative flex gap-3 pb-4">
    {!last && <span aria-hidden className="absolute top-6 bottom-0 left-[11px] w-px bg-line" />}
    <span className="mt-0.5 grid size-6 shrink-0 place-items-center rounded-full border bg-surface [&_svg]:size-3.5" aria-hidden>{icon}</span>
    <div className="min-w-0 flex-1">{children}</div>
  </li>
);

const Step = memo(function Step({ c, n, agent, brief, last }: { c: ToolCall; n?: number; agent?: string; brief: boolean; last: boolean }) {
  const [own, setOwn] = useState<boolean | null>(null);
  const running = c.status === "RUNNING";
  const open = own ?? !brief;
  // Work for a sub-agent is a text to read, not data.
  const given = c.kind === "agent" ? text(c.input?.prompt) : undefined;
  const input = given ?? inputOf(c);
  const to = given && [text(c.input?.subagent_type), text(c.input?.model)].filter(Boolean).join(" · ");
  return (
    <Row last={last} icon={<StatusIcon status={c.status} />}>
      <button type="button" aria-expanded={open} onClick={() => setOwn(!open)} className="flex w-full flex-wrap items-baseline gap-x-2 rounded-sm text-left hover:bg-hover">
        <span className="font-medium [overflow-wrap:anywhere]">{n !== undefined && <span className="tnum text-ink-3">{n}. </span>}{stepTitle(c)}</span>
        {open && <span className="mono text-xs text-ink-3">{c.name}</span>}
        {agent && <span className="rounded-sm border px-1 text-2xs text-ink-2">{agent}</span>}
        <span className="ml-auto flex items-baseline gap-2 text-xs text-ink-3">
          {c.status !== "COMPLETED" && <Status status={c.status} />}
          <Duration from={c.started_at} to={c.ended_at} value={c.duration_ms} running={running} />
          <time className="tnum" dateTime={c.started_at ?? undefined} title={formatDateTime(c.started_at) ?? ""}>{c.started_at && formatClock(c.started_at)}</time>
        </span>
      </button>
      {open && (
        <div className="mt-1.5 space-y-1.5">
          <Box label={given ? tx("Assignment") : tx("Input")} rich={!!given} value={input} note={input ? to && <span>{to}</span> : <span>{tx("The input was not captured.")}</span>} />
          {c.error && <Box label={tx("Error")} value={c.error} tone="err" />}
          {(c.output_excerpt || !c.error) && <Box label={given ? tx("What it reported back") : tx("Output")} rich={!!given} value={c.output_excerpt} note={<>
            {!c.output_excerpt && <span>{noOutput(c)}</span>}
            {c.command !== null && c.exit_code !== null && <span>{tx("Exit code")} <ExitCode call={c} /></span>}
            {c.output_excerpt && c.truncated && <span>{tx("Shortened by the collector")}</span>}
          </>} />}
        </div>
      )}
    </Row>
  );
});

const Say = memo(function Say({ e, agent, last }: { e: AmcEvent; agent?: string; last: boolean }) {
  const mine = e.event_type === "message.user";
  const body = mine ? ownWords(eventText(e)) : eventText(e);
  return (
    <Row last={last} icon={mine ? <User /> : <Bot />}>
      <div className="flex items-baseline gap-2">
        <span className="font-medium">{mine ? tx("Your request") : tx("Agent says")}</span>
        {agent && <span className="rounded-sm border px-1 text-2xs text-ink-2">{agent}</span>}
        <time className="tnum ml-auto text-xs text-ink-3" dateTime={e.timestamp} title={formatDateTime(e.timestamp) ?? ""}>{formatClock(e.timestamp)}</time>
      </div>
      <div className={cn("mt-1", mine && "rounded-md border bg-surface px-3 py-2")}><Md text={body} /></div>
    </Row>
  );
});

/** Everything an agent said and did, in order, with what went in and what came out. */
export function StepsPanel({ scope, phase, agent, onAgent, footer, asks = true, permissions }: { /** Changes of the permission mode of the task. They are of no single agent. */ permissions?: PermissionLog; /** False when the questions of the agent are in view elsewhere. */ asks?: boolean; scope: Scope; phase: Phase; agent?: string; onAgent?: (id: string | undefined) => void; footer?: ReactNode }) {
  const calls = useToolCalls({ ...scope, agent_id: agent });
  const says = useEvents({ ...scope, agent_id: agent, type: "message.*" });
  const pending = useApprovals({ ...scope, status: "PENDING" });
  const graph = useGraph(scope);
  const leads = useSupervisor((scope as { task_id?: string }).task_id ?? graph.data?.tasks[0]?.id);
  const main = graph.data?.agents.find((a) => a.id === agent && a.is_main);
  const [full, setFull] = useStored("amc.steps.full", false);
  const brief = !full;
  const [away, setAway] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const stick = useRef(phase === "live" || phase === "waiting");

  const agents = useMemo(() => new Map((graph.data?.agents ?? []).filter((a) => !a.is_main).map((a) => [a.id, a.name ?? tx("sub-agent")])), [graph.data]);
  const more = !!(calls.hasNextPage || says.hasNextPage);
  const items = useMemo<Item[]>(() => {
    const c = calls.rows.filter((x) => x.started_at).map((call): Item => ({ at: call.started_at ?? "", key: call.id, call }));
    const s = says.rows.map((say): Item => ({ at: say.timestamp, key: say.event_id, say }));
    // Two lists that end at different times: nothing older than the shorter one is shown yet.
    const oldest = (l: Item[]) => l.reduce((m, x) => (x.at < m ? x.at : m), "9");
    const from = [calls.hasNextPage ? oldest(c) : "", says.hasNextPage ? oldest(s) : ""].sort().at(-1) ?? "";
    const p = agent ? [] : (permissions?.items ?? []).map((change): Item => ({ at: change.requested_at, key: change.id, change }));
    let n = 0;
    return [...c, ...s, ...p].filter((x) => x.at >= from).sort((a, b) => (permissions?.items.length ? Date.parse(a.at) - Date.parse(b.at) : a.at.localeCompare(b.at))).map((x) => ("call" in x && !more ? { ...x, n: ++n } : x));
  }, [calls.rows, says.rows, calls.hasNextPage, says.hasNextPage, more, permissions?.items, agent]);

  const running = calls.rows.filter((c) => c.status === "RUNNING");
  const failed = calls.rows.filter((c) => c.status === "FAILED").length;
  const asked = pending.rows;
  const size = `${items.length}:${asked.length}:${running.length}`;
  useEffect(() => { const el = box.current; if (el && stick.current) el.scrollTo({ top: el.scrollHeight }); }, [size]);
  const toEnd = () => { stick.current = true; box.current?.scrollTo({ top: box.current.scrollHeight, behavior: "smooth" }); };

  if (!calls.data || !says.data) {
    const e = calls.error ?? says.error;
    return e ? <ErrorState error={e} retry={() => { void calls.refetch(); void says.refetch(); }} /> : <RowSkeleton rows={12} />;
  }
  const now = running[0];
  const live = phase === "live" || phase === "waiting";
  return (
    <div className="relative flex h-full min-h-0 flex-col">
      <div className="flex min-h-9 shrink-0 flex-wrap items-center gap-x-3 gap-y-1 border-b bg-surface px-4 py-1.5">
        <div role="status" className="flex min-w-0 flex-1 items-center gap-2 [&_svg]:size-4 [&_svg]:shrink-0">
          {asked.length ? <><ShieldQuestionMark className="text-warn" /><span className="font-medium">{tx("The agent waits for your permission")}</span></>
            : phase === "waiting" ? <><Hourglass className="text-ink-3" /><span>{tx("Waiting for the machine to start the agent")}</span></>
            : live && now ? <><LoaderCircle className="animate-spin text-run motion-reduce:animate-none" /><span className="min-w-0 [overflow-wrap:anywhere]"><span className="font-medium">{tx("Now:")}</span> {stepTitle(now)}</span><span className="text-ink-3"><Duration from={now.started_at} running /></span></>
            : live ? <><LoaderCircle className="animate-spin text-run motion-reduce:animate-none" /><span>{tx("The agent is working. No step is running at this moment.")}</span></>
            : phase === "idle" ? <><Hourglass className="text-ink-3" /><span>{tx("The agent finished its turn and waits for the next message")}</span></>
            : <><CircleCheck className="text-ink-3" /><span>{tx("Not running")}</span></>}
        </div>
        {agent && <Button size="sm" onClick={() => onAgent?.(undefined)}><X />{tx("Only {0}. Show all", agents.get(agent) ?? (main && leads(main.session_id) ? tx("Supervisor") : tx("Main agent")))}</Button>}
        {!agent && onAgent && agents.size > 0 && <Select size="sm" className="w-44" label={tx("Whose steps")} clearable placeholder={tx("All agents")} value={undefined} onChange={onAgent} options={[...agents].map(([value, label]) => ({ value, label }))} />}
        <span className="tnum text-sm text-ink-3">{!more && <>{tx("{0} steps", calls.rows.length)}{failed > 0 && <span className="text-err"> · {tx("{0} with errors", failed)}</span>}</>}</span>
        <Button size="sm" variant="ghost" onClick={() => setFull(brief)}>{brief ? <ChevronsUpDown /> : <ChevronsDownUp />}{brief ? tx("Show input and output") : tx("Only the steps")}</Button>
      </div>
      <div ref={box} className="relative min-h-0 flex-1 overflow-y-auto px-4 pt-4"
        onScroll={(e) => { const el = e.currentTarget; const end = el.scrollHeight - el.scrollTop - el.clientHeight < 80; stick.current = end && live; setAway(!end); }}>
        <div className="max-w-400 [--md-width:104ch]">
          {more && <div className="pb-4 text-center"><Button size="sm" disabled={calls.isFetchingNextPage || says.isFetchingNextPage} onClick={() => { stick.current = false; if (calls.hasNextPage) void calls.fetchNextPage(); if (says.hasNextPage) void says.fetchNextPage(); }}>{tx("Load earlier steps")}</Button></div>}
          {!items.length && !asked.length && <Empty icon={ListChecks} title={tx("No steps yet")}>{live ? tx("What the agent says and does appears here as it happens.") : tx("Nothing was recorded for this work.")}</Empty>}
          <ol key={String(brief)} aria-label={tx("Steps")}>
            {items.map((x, i) => "call" in x
              ? <Step key={x.key} c={x.call} n={x.n} agent={agents.get(x.call.agent_id)} brief={brief} last={i === items.length - 1} />
              : "change" in x
              ? <Row key={x.key} last={i === items.length - 1} icon={<ShieldCheck className="text-ink-2" />}><PermissionEntry c={x.change} modes={permissions?.modes ?? []} /></Row>
              : <Say key={x.key} e={x.say} agent={x.say.agent_id ? agents.get(x.say.agent_id) : undefined} last={i === items.length - 1} />)}
          </ol>
          {asks && asked.length > 0 && <div className="space-y-3 pb-4">{asked.map((a) => <ApprovalCard key={a.id} a={a} hideTask />)}</div>}
        </div>
      </div>
      <div className="relative">{away && <Button size="sm" className="absolute right-6 bottom-3 shadow-md" onClick={toEnd}><ArrowDown />{tx("To the end")}</Button>}</div>
      {footer}
    </div>
  );
}
