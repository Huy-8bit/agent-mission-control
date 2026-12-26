import type { ColumnDef } from "@tanstack/react-table";
import { SquareTerminal } from "lucide-react";
import { useMemo } from "react";
import { Link, useNavigate } from "react-router";
import type { Session } from "@/api/types";
import { useSessions } from "@/api/queries";
import { DataTable } from "@/components/data-table";
import { Page, PageHeader } from "@/components/layout";
import { Empty } from "@/components/states";
import { SimulatedBadge, Status, StatusIcon, Unknown, Val } from "@/components/status";
import { Duration, RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { ClearFilters, MachineFilter, MultiFilter, ProviderFilter, RangeFilter, RepositoryFilter, statusOptions, UrlSearch } from "@/features/filters";
import { sessionLabel as sessionTitle } from "@/features/monitor/model";
import { tokensOf } from "@/features/panels/agent-detail";
import { formatInt } from "@/lib/format";
import { useFilters } from "@/lib/hooks";
import { useNames, useTo, useWhere } from "@/lib/nav";
import { useMachineWords } from "@/features/shell/machines";
import { tx } from "@/lib/i18n";

const STATUSES = ["ACTIVE", "IDLE", "WAITING_FOR_APPROVAL", "ENDED", "STALE", "UNKNOWN"];
export { sessionTitle };

export function useSessionColumns(withWorkspace = true): ColumnDef<Session>[] {
  const names = useNames();
  const to = useTo();
  const { many } = useMachineWords();
  return useMemo<ColumnDef<Session>[]>(() => [
    { id: "status", header: tx("Status"), size: 164, cell: ({ row: { original: s } }) => <Status status={s.status} basis={s.status_basis} reason={s.waiting_for} /> },
    { id: "title", header: tx("Session"), size: 240, meta: { grow: 3 }, cell: ({ row: { original: s } }) => (
      <><Link to={to(`/sessions/${s.id}`)} className="truncate font-medium hover:underline">{sessionTitle(s)}</Link>{s.simulated && <SimulatedBadge />}{s.managed && <span className="shrink-0 rounded-sm border px-1 text-2xs text-ink-3" title={tx("Started by Mission Control")}>{tx("managed")}</span>}</>
    ) },
    { id: "repo", header: tx("Repository"), size: 170, meta: { grow: 1, from: 700 }, cell: ({ row: { original: s } }) => s.repository ? <span className="truncate">{s.repository.name}{s.branch && <span className="text-ink-3"> · <span className="mono">{s.branch}</span></span>}</span> : <Unknown why={tx("The working directory is not linked to a repository.")} /> },
    ...(withWorkspace ? [{ id: "ws", header: tx("Workspace"), size: 110, meta: { from: 1000 }, cell: ({ row: { original: s } }) => <span className="truncate text-ink-2">{s.workspace.name}</span> } satisfies ColumnDef<Session>] : []),
    { id: "provider", header: tx("Provider"), size: 104, meta: { from: 860 }, cell: ({ row: { original: s } }) => <span className="truncate text-ink-2">{names.provider(s.provider)}</span> },
    ...(many ? [{ id: "machine", header: tx("Machine"), size: 104, meta: { from: 1150 }, cell: ({ row: { original: s } }) => <span className="truncate text-ink-2">{s.machine.name}</span> } satisfies ColumnDef<Session>] : []),
    { id: "agents", header: tx("Agents"), size: 64, meta: { align: "right", from: 560 }, cell: ({ row: { original: s } }) => <span className="tnum flex items-center gap-1" title={tx("{0} active of {1}", s.active_agent_count, s.agent_count)}>{s.active_agent_count > 0 && <StatusIcon status="ACTIVE" className="size-3" />}{s.agent_count}</span> },
    { id: "calls", header: tx("Calls"), size: 92, meta: { align: "right", from: 860 }, cell: ({ row: { original: s } }) => <span className="tnum whitespace-nowrap">{formatInt(s.tool_call_count)}{s.error_count > 0 && <span className="text-err" title={tx("Errors of all agents of the session")}> / {formatInt(s.error_count)}</span>}</span> },
    { id: "tokens", header: tx("Tokens"), size: 70, meta: { align: "right", from: 1150 }, cell: ({ row: { original: s } }) => <Val className="tnum" why={tx("The provider has not reported token usage.")}>{tokensOf(s.usage)}</Val> },
    { id: "dur", header: tx("Duration"), size: 104, meta: { align: "right", from: 700 }, cell: ({ row: { original: s } }) => <Duration from={s.started_at} to={s.ended_at} running={s.status === "ACTIVE" || s.status === "IDLE" || s.status === "WAITING_FOR_APPROVAL"} /> },
    { id: "last", header: tx("Last activity"), size: 116, meta: { align: "right" }, cell: ({ row: { original: s } }) => <RelTime at={s.last_activity_at} /> },
  ], [names, to, withWorkspace, many]);
}

export default function SessionsPage() {
  const { get } = useFilters();
  const to = useTo();
  const navigate = useNavigate();
  const params = ["q", "status", "provider", "machine", "repository", "range"];
  const where = useWhere();
  const paged = useSessions({ ...where, repository_id: get("repository"), provider: get("provider"), machine_id: get("machine"), status: get("status"), q: get("q"), range: get("range") });
  const columns = useSessionColumns(!where.workspace_id);
  const filtered = params.some((p) => get(p));
  return (
    <Page>
      <PageHeader title={tx("Sessions")} intro={tx("One session is one conversation with an agent. Open a row to see everything it did.")}>
        <UrlSearch placeholder={tx("Search title, directory or ID")} className="w-64" />
        <MultiFilter param="status" label={tx("Status")} options={statusOptions(STATUSES)} status />
        <RepositoryFilter /><ProviderFilter /><MachineFilter /><RangeFilter /><ClearFilters params={params} />
      </PageHeader>
      <DataTable label={tx("Sessions")} columns={columns} paged={paged} rows={paged.rows} onOpen={(s) => void navigate(to(`/sessions/${s.id}`))}
        empty={<Empty icon={SquareTerminal} title={filtered ? tx("No sessions match") : tx("No sessions yet")} action={filtered ? undefined : <Button asChild><Link to={to("/integrations")}>{tx("Set up a provider")}</Link></Button>}>{filtered ? tx("Remove a filter or choose a longer time range.") : tx("Sessions appear by themselves when a connected provider starts one.")}</Empty>} />
    </Page>
  );
}
