import type { ColumnDef } from "@tanstack/react-table";
import { createContext, useCallback, useContext, useMemo } from "react";
import type { Agent } from "@/api/types";
import { DataTable } from "@/components/data-table";
import { SimulatedBadge, Val } from "@/components/status";
import { Duration, RelTime } from "@/components/time";
import { formatInt } from "@/lib/format";
import { tx } from "@/lib/i18n";
import { plainStep } from "@/lib/plain";
import { isLive } from "@/lib/status";
import { groupAgents, GroupTitle, type ListProps } from "./cards";
import { agentLabel, groupOf, isWorking } from "./model";
import { AgentStatus } from "./status";

const number = (id: string, header: string, value: (a: Agent) => number, from: number, bad?: boolean): ColumnDef<Agent> => ({
  id, header, size: 72, meta: { align: "right", from }, cell: ({ row: { original: a } }) => <span className={bad && value(a) > 0 ? "tnum text-err" : "tnum text-ink-2"}>{formatInt(value(a))}</span>,
});

/** What changes while the table is open. In the columns it would make every cell anew, and the focus would be lost. */
const Live = createContext<Pick<ListProps, "waiting" | "onSelect" | "place"> | null>(null);

const NOBODY: ReadonlySet<string> = new Set();

function Name({ a }: { a: Agent }) {
  const live = useContext(Live);
  return <><button type="button" onClick={() => live?.onSelect(a.id)} className="truncate text-left font-medium hover:underline" title={agentLabel(a)}>{agentLabel(a)}</button>{a.simulated && <SimulatedBadge />}<span className="shrink-0 text-xs text-ink-3">{a.is_main ? tx("main") : tx("sub")}</span></>;
}
function State({ a }: { a: Agent }) {
  return <AgentStatus a={a} waiting={useContext(Live)?.waiting ?? NOBODY} />;
}
function TaskOf({ a }: { a: Agent }) {
  const title = useContext(Live)?.place(a).task?.title;
  return <span className="truncate text-ink-2" title={title}><Val>{title}</Val></span>;
}

const COLUMNS: ColumnDef<Agent>[] = [
  { id: "name", header: tx("Agent"), size: 200, meta: { grow: 2 }, cell: ({ row }) => <Name a={row.original} /> },
  { id: "status", header: tx("Status"), size: 136, cell: ({ row }) => <State a={row.original} /> },
  { id: "now", header: tx("Now, or what it was given"), size: 220, meta: { grow: 4, from: 560 }, cell: ({ row: { original: a } }) => {
    const text = (isWorking(a) && a.activity ? plainStep(a.activity) : null) ?? a.description;
    return <span className="truncate text-ink-2" title={text ?? undefined}><Val>{text}</Val></span>;
  } },
  { id: "task", header: tx("Task"), size: 170, meta: { grow: 2, from: 860 }, cell: ({ row }) => <TaskOf a={row.original} /> },
  { id: "model", header: tx("Model"), size: 130, meta: { from: 1000 }, cell: ({ row: { original: a } }) => <Val className="mono truncate">{a.model}</Val> },
  { id: "time", header: tx("Duration"), size: 76, meta: { align: "right", from: 700 }, cell: ({ row: { original: a } }) => <Duration from={a.started_at} to={a.ended_at} running={isLive(a.status)} /> },
  number("steps", tx("Step count"), (a) => a.tool_call_count, 700),
  number("errors", tx("Errors"), (a) => a.error_count, 860, true),
  number("files", tx("Changed"), (a) => a.files_modified, 1000),
  { id: "last", header: tx("Last activity"), size: 112, meta: { align: "right", from: 1150 }, cell: ({ row: { original: a } }) => <RelTime at={a.last_activity_at} /> },
];
/** Grouped by task, the task is the heading of the group. */
const BY_TASK = COLUMNS.filter((c) => c.id !== "task");

export function AgentTable({ agents, place, by, waiting, selected, onSelect }: ListProps) {
  const live = useMemo(() => ({ waiting, onSelect, place }), [waiting, onSelect, place]);
  const rows = useMemo(() => groupAgents(agents, place, by).flatMap((g) => g.agents), [agents, place, by]);
  const groupBy = useCallback((a: Agent) => {
    const group = groupOf(a, place(a), by);
    return { id: group.id, label: <GroupTitle group={group} />, order: group.order };
  }, [place, by]);
  return <Live value={live}><DataTable label={tx("Agents")} columns={by === "task" ? BY_TASK : COLUMNS} rows={rows} groupBy={groupBy} selectedId={selected} onOpen={(a) => onSelect(a.id)} empty={null} /></Live>;
}
