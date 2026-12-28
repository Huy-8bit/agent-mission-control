import { ArrowLeft, ShieldCheck } from "lucide-react";
import { useEffect, useState } from "react";
import { Link } from "react-router";
import type { Approval } from "@/api/types";
import { useApprovals } from "@/api/queries";
import { Page, PageHeader } from "@/components/layout";
import { Empty, ErrorState, RowSkeleton } from "@/components/states";
import { statusMeta, TONE_SOFT } from "@/lib/status";
import { RiskTag, SimulatedBadge, StatusIcon } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Panel, PanelGroup, ResizeHandle } from "@/components/ui/resizable";
import { wish } from "@/features/inbox/kinds";
import { ApprovalCard, Countdown } from "@/features/panels/approvals";
import { cn } from "@/lib/cn";
import { useFilters, useListKeys } from "@/lib/hooks";
import { useTo, useWhere } from "@/lib/nav";
import { tx } from "@/lib/i18n";

const RESOLVED = "APPROVED,REJECTED,EXPIRED,RESOLVED_EXTERNALLY,WITHDRAWN";
const RANK = { high: 0, medium: 1, low: 2 } as const;

export default function ApprovalsPage() {
  const { get, set } = useFilters();
  const to = useTo();
  const where = useWhere();
  const pending = useApprovals({ ...where, status: "PENDING" });
  const history = useApprovals({ ...where, status: RESOLVED }, 50);
  // What can be answered here comes first, then what runs out soonest, then the risk.
  const open = [...pending.rows].sort((a, b) => Number(b.decidable) - Number(a.decidable) || (a.expires_at ?? "9").localeCompare(b.expires_at ?? "9") || RANK[a.risk?.level ?? "low"] - RANK[b.risk?.level ?? "low"]);
  const all = [...open, ...history.rows];
  const id = get("id");
  // The selected request stays on screen after it is answered.
  const [kept, setKept] = useState<Approval>();
  const current = all.find((a) => a.id === id) ?? (id && kept?.id === id ? kept : (open[0] ?? all[0]));
  useEffect(() => { if (current) setKept(current); }, [current]);
  const pick = (i: number) => { const a = all[i]; if (a) set({ id: a.id }); };
  const [active, setActive] = useListKeys(all.length, pick, pick);
  const row = (a: Approval, i: number) => (
    <li key={a.id}>
      <button type="button" aria-current={a.id === current?.id} onClick={() => { setActive(i); pick(i); }} className={cn("flex w-full items-start gap-3 border-b px-4 py-3 text-left hover:bg-hover", a.id === current?.id && "bg-selected", i === active && "shadow-[inset_2px_0_0_var(--accent)]")}>
        <span className={cn("flex size-9 shrink-0 items-center justify-center rounded-lg", TONE_SOFT[statusMeta(a.status).tone])}><StatusIcon status={a.status} className="size-4.5" /></span>
        <span className="min-w-0 flex-1">
          <span className="flex flex-wrap items-center gap-x-1.5"><span className="font-medium">{wish(a.tool_name)}</span>{a.risk && a.status === "PENDING" && <RiskTag level={a.risk.level} />}{a.simulated && <SimulatedBadge />}{a.status !== "PENDING" && <span className="text-xs text-ink-2">{statusMeta(a.status).exact}</span>}</span>
          <span className="flex items-center gap-2 text-xs text-ink-3"><span className="min-w-0 [overflow-wrap:anywhere]">{a.agent_name ?? a.task_title ?? tx("Unknown agent")}</span>{a.status === "PENDING" && !a.decidable && <span className="shrink-0">{tx("· answer in client")}</span>}</span>
        </span>
        <span className="shrink-0 text-right text-xs">{a.status === "PENDING" && a.expires_at ? <Countdown at={a.expires_at} /> : <RelTime at={a.resolved_at ?? a.requested_at} className="tnum text-ink-3" />}</span>
      </button>
    </li>
  );
  const head = (text: string, n?: number) => <h2 className="sticky top-0 z-5 flex h-9 items-center gap-2 border-b bg-bg px-4 text-sm font-semibold">{text}{n !== undefined && <span className="tnum font-normal text-ink-3">{n}</span>}</h2>;
  return (
    <Page>
      <PageHeader title={tx("Approvals")} intro={tx("When an agent needs permission, for example to run a command, it asks here. Without an answer, the provider decides as usual.")}>
        <p className="text-sm text-ink-3">{tx("Open requests are in the inbox too, next to everything else that waits for you.")} <Link to={to("/inbox")} className="text-accent hover:underline">{tx("Open inbox")}</Link></p>
      </PageHeader>
      <PanelGroup direction="horizontal" autoSaveId="amc.approvals" className="min-h-0 flex-1 bg-surface">
        <Panel id="list" order={1} defaultSize={32} minSize={22} maxSize={60} className={cn(id && "max-lg:hidden")}>
          <div className="h-full overflow-y-auto">
            {head(tx("Waiting for your answer"), pending.rows.length)}
            {!pending.data ? (pending.error ? <ErrorState error={pending.error} retry={() => void pending.refetch()} /> : <RowSkeleton rows={3} />) : open.length ? <ul>{open.map((a, i) => row(a, i))}</ul> : <Empty icon={ShieldCheck} title={tx("Nothing is waiting")} className="border-b py-7">{tx("New requests appear here at once.")}</Empty>}
            {head(tx("Answered earlier"))}
            {!history.data ? (history.error ? <ErrorState error={history.error} retry={() => void history.refetch()} /> : <RowSkeleton rows={6} />) : history.rows.length ? <ul>{history.rows.map((a, i) => row(a, open.length + i))}</ul> : <p className="px-3 py-3 text-ink-3">{tx("No earlier requests.")}</p>}
            {history.hasNextPage && <div className="p-2 text-center"><Button size="sm" disabled={history.isFetchingNextPage} onClick={() => void history.fetchNextPage()}>{tx("Load more")}</Button></div>}
          </div>
        </Panel>
        <ResizeHandle className="max-lg:hidden" />
        <Panel id="detail" order={2} minSize={35} className={cn(!id && "max-lg:hidden")}>
          <div className="h-full overflow-y-auto bg-bg p-4">
            <Button variant="ghost" size="sm" className="mb-2 lg:hidden" onClick={() => set({ id: undefined })}><ArrowLeft />{tx("Back to the list")}</Button>
            {current && <ApprovalCard key={current.id} a={current} />}
          </div>
        </Panel>
      </PanelGroup>
    </Page>
  );
}
