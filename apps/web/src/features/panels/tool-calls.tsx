import type { ColumnDef } from "@tanstack/react-table";
import { Terminal, Wrench } from "lucide-react";
import { useMemo, useState } from "react";
import type { ToolCall } from "@/api/types";
import { useToolCalls, type ScopeIds } from "@/api/queries";
import { DataTable } from "@/components/data-table";
import { CopyText, Json, KV, TextBlock } from "@/components/layout";
import { Empty } from "@/components/states";
import { Status, Unknown } from "@/components/status";
import { Duration, RelTime } from "@/components/time";
import { Segmented, Select } from "@/components/ui/controls";
import { Drawer } from "@/components/ui/overlay";
import { useStored } from "@/lib/hooks";
import { statusMeta } from "@/lib/status";
import { tx } from "@/lib/i18n";

const KINDS = [
  { value: "file_read", label: tx("File reads") }, { value: "file_write", label: tx("File writes") }, { value: "search", label: tx("Search") },
  { value: "agent", label: tx("Agent calls") }, { value: "mcp", label: "MCP" }, { value: "web", label: tx("Web") }, { value: "other", label: tx("Other") },
];
const STATUSES = ["RUNNING", "COMPLETED", "FAILED", "DENIED", "CANCELLED", "UNKNOWN"];

export function ExitCode({ call }: { call: Pick<ToolCall, "exit_code" | "command"> }) {
  if (call.command === null) return null;
  if (call.exit_code === null) return <Unknown why={tx("The provider did not report the exit code.")} />;
  return <span className={`mono tnum ${call.exit_code === 0 ? "text-ink-2" : "text-err"}`}>{call.exit_code}</span>;
}

export function ToolCallsPanel({ scope, compact }: { scope: ScopeIds; compact?: boolean }) {
  const [storedView, setView] = useStored<"all" | "command">("amc.toolcalls.view", "all");
  const [storedKind, setKind] = useStored("amc.toolcalls.kind", "");
  const [storedStatus, setStatus] = useStored("amc.toolcalls.status", "");
  const view = storedView === "command" ? "command" : "all";
  // The compact panel has no control for the kind, so it must not be narrowed by one.
  const kind = compact ? undefined : KINDS.find((k) => k.value === storedKind)?.value;
  const status = STATUSES.find((s) => s === storedStatus);
  const [open, setOpen] = useState<string>();
  const paged = useToolCalls({ ...scope, kind: view === "command" ? "command" : kind, status });
  const call = paged.rows.find((c) => c.id === open);
  const columns = useMemo<ColumnDef<ToolCall>[]>(() => [
    { id: "status", header: tx("Status"), size: 104, cell: ({ row }) => <Status status={row.original.status} /> },
    { id: "name", header: tx("Tool"), size: 110, meta: { from: compact ? 560 : 0 }, cell: ({ row }) => <span className="truncate font-medium">{row.original.name}</span> },
    { id: "what", header: view === "command" ? tx("Command") : tx("Input"), size: 240, meta: { grow: 1 }, cell: ({ row }) => {
      const t = row.original.command ?? row.original.input_summary;
      return t ? <span className="mono truncate" title={t.slice(0, 400)}>{t}</span> : <Unknown why={tx("The input was not captured.")} />;
    } },
    { id: "exit", header: tx("Exit"), size: 48, meta: { align: "right", from: 700 }, cell: ({ row }) => <ExitCode call={row.original} /> },
    { id: "dur", header: tx("Duration"), size: 84, meta: { align: "right" }, cell: ({ row }) => <Duration from={row.original.started_at} to={row.original.ended_at} value={row.original.duration_ms} running={row.original.status === "RUNNING"} /> },
    { id: "at", header: tx("Started"), size: 104, meta: { align: "right", from: 560 }, cell: ({ row }) => <RelTime at={row.original.started_at} /> },
  ], [view, compact]);
  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex shrink-0 flex-wrap items-center gap-2 border-b px-3 py-1.5">
        <Segmented label={tx("Kind of call")} value={view} onChange={setView} options={[{ value: "all", label: <><Wrench />{tx("All calls")}</> }, { value: "command", label: <><Terminal />{tx("Commands")}</> }]} />
        {view === "all" && !compact && <Select size="sm" clearable label={tx("Kind")} placeholder={tx("All kinds")} value={kind} onChange={(v) => setKind(v ?? "")} options={KINDS} />}
        <Select size="sm" clearable label={tx("Status")} placeholder={tx("Any status")} value={status} onChange={(v) => setStatus(v ?? "")} options={STATUSES.map((s) => ({ value: s, label: statusMeta(s).label }))} />
      </div>
      <DataTable label={tx("Tool calls")} columns={columns} paged={paged} rows={paged.rows} selectedId={open} onOpen={(r) => setOpen(r.id)}
        empty={<Empty icon={Wrench} title={status || kind || view === "command" ? tx("No calls match") : tx("No tool calls")}>{status || kind ? tx("Choose another kind or status.") : tx("Calls appear here when an agent uses a tool.")}</Empty>} />
      <Drawer open={!!call} onClose={() => setOpen(undefined)} title={<span className="truncate">{call?.name}</span>}>{call && <ToolCallDetail call={call} />}</Drawer>
    </div>
  );
}

export function ToolCallDetail({ call }: { call: ToolCall }) {
  return (
    <div className="space-y-4 p-3">
      <KV items={[
        [tx("Status"), <Status key="s" status={call.status} />],
        [tx("Kind"), call.kind],
        [tx("Started"), <RelTime key="a" at={call.started_at} />],
        [tx("Duration"), <Duration key="d" from={call.started_at} to={call.ended_at} value={call.duration_ms} running={call.status === "RUNNING"} />],
        ...(call.command !== null ? [[tx("Exit code"), <ExitCode key="e" call={call} />] as [string, React.ReactNode]] : []),
        ["ID", <CopyText key="i" text={call.id} short />],
      ]} />
      {call.command !== null && <Part title={tx("Command")}><TextBlock mono text={call.command} /></Part>}
      {call.error && <Part title={tx("Error")}><TextBlock mono text={call.error} /></Part>}
      {call.output_excerpt && <Part title={tx("Output")}><TextBlock mono text={call.output_excerpt} truncated={call.truncated} /></Part>}
      {call.input && <Part title={tx("Input")}><Json value={call.input} /></Part>}
      {!call.input && !call.output_excerpt && call.command === null && <p className="text-sm text-ink-3">{tx("The content of this call was not captured. The capture level of the collector decides what is stored.")}</p>}
    </div>
  );
}
export function Part({ title, children }: { title: string; children: React.ReactNode }) {
  return <div><h3 className="mb-1 text-sm font-semibold text-ink-2">{title}</h3>{children}</div>;
}
