import { Check, ExternalLink, Timer, X } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router";
import type { Approval } from "@/api/types";
import { useApprovals, useDecideApproval, useIsAdmin } from "@/api/queries";
import { KV, TextBlock, Json, Disclosure } from "@/components/layout";
import { Empty, ErrorState, RowSkeleton } from "@/components/states";
import { MORE, RiskTag, SimulatedBadge, Status, Val } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Dialog, Tip } from "@/components/ui/overlay";
import { Field, Textarea } from "@/components/ui/input";
import { cn } from "@/lib/cn";
import { formatDuration, ms } from "@/lib/format";
import { useNow } from "@/lib/hooks";
import { useNames, useTo } from "@/lib/nav";
import { tr, tx } from "@/lib/i18n";
import { PowerAsk, usePowerAsk } from "../power/ask";
import { useSupervisor } from "../team/use-supervisor";

export function Countdown({ at }: { at: string }) {
  const now = useNow("second");
  const left = (ms(at) ?? now) - now;
  return (
    <Tip content={tx("After this time nobody can answer here, and the provider falls back to its own behaviour.")}>
      <span className={cn("tnum inline-flex items-center gap-1 text-sm", left < 30_000 ? "text-err" : "text-ink-2")}><Timer className="size-3.5" aria-hidden />{left > 0 ? tx("{0} left", formatDuration(Math.ceil(left / 1000) * 1000)) : tx("Time is up")}</span>
    </Tip>
  );
}

/** Buttons exist only while a decision can really reach the provider. */
export function ApprovalActions({ a, size = "md", hold }: { a: Approval; size?: "sm" | "md"; /** No yes yet: the card cannot say what it does. */ hold?: boolean }) {
  const [ask, setAsk] = useState<"approve" | "reject" | null>(null);
  const [reason, setReason] = useState("");
  const decide = useDecideApproval();
  const admin = useIsAdmin();
  // No yes before the card can say what it does. A no is always possible.
  const asks = usePowerAsk(a);
  const ready = asks.ready && !hold;
  const now = useNow(a.status === "PENDING" && a.decidable && a.expires_at ? "second" : "off");
  if (a.status !== "PENDING") return null;
  if (!a.decidable) {
    return (
      <Tip content={tx("Mission Control only observed this request. The provider's own client is waiting for the answer.")}>
        <span className="inline-flex items-center gap-1 text-sm text-ink-2"><ExternalLink className="size-3.5" aria-hidden />{tx("Answer in the provider's client")}</span>
      </Tip>
    );
  }
  if (!admin) return <span className="text-sm text-ink-3">{tx("Only an admin can answer")}</span>;
  if (a.expires_at && (ms(a.expires_at) ?? now) <= now) return <span className="text-sm text-ink-3">{tx("Too late to answer here. The provider decides.")}</span>;
  const high = a.risk?.level === "high";
  const send = (decision: "approve" | "reject") => decide.mutate({ id: a.id, decision, reason: reason.trim() }, { onSettled: () => setAsk(null) });
  return (
    <span className="inline-flex gap-1.5">
      <Button size={size} variant={high ? "default" : "primary"} disabled={decide.isPending || !ready} onClick={() => (high ? setAsk("approve") : send("approve"))}><Check />{tx("Approve")}{high && "…"}</Button>
      <Button size={size} variant="danger" disabled={decide.isPending} onClick={() => setAsk("reject")}><X />{tx("Reject…")}</Button>
      <Dialog open={ask !== null} onOpenChange={(v) => !v && setAsk(null)} title={ask === "approve" ? tx("Approve a high-risk action?") : tx("Reject this action?")}
        description={ask === "approve" ? tx("The agent runs this as soon as you approve. It cannot be taken back here.") : tx("The agent is told that the action was refused, and continues without it.")}
        footer={<><Button onClick={() => setAsk(null)}>{tx("Cancel")}</Button><Button variant={ask === "approve" ? "dangerSolid" : "primary"} disabled={decide.isPending || (ask === "approve" && !ready)} onClick={() => ask && send(ask)}>{ask === "approve" ? tx("Approve and run") : tx("Reject")}</Button></>}>
        <div className="space-y-3">
          <TextBlock mono text={commandOf(a)} max={2000} />
          {ask === "approve" && a.risk && <RiskReasons risk={a.risk} />}
          <Field label={tx("Reason")} help={ask === "reject" ? tx("Optional. The provider passes it on to the agent.") : tx("Optional. Kept in the audit log.")}>{(p) => <Textarea {...p} value={reason} onChange={(e) => setReason(e.target.value)} />}</Field>
        </div>
      </Dialog>
    </span>
  );
}

export function commandOf(a: Approval): string {
  const i = a.input ?? {};
  for (const k of ["command", "file_path", "path", "url"]) if (typeof i[k] === "string") return i[k];
  return a.action;
}
function RiskReasons({ risk }: { risk: NonNullable<Approval["risk"]> }) {
  return (
    <div className="text-sm">
      <Tip content={tx("A reading aid from simple rules over the command text. It is not a security control and the provider did not say it.")}>
        <span {...MORE} className="inline-flex flex-wrap items-center gap-x-2 gap-y-1 rounded-sm"><RiskTag level={risk.level} /><span className="text-ink-2">{risk.reasons.map((r) => tr(r)).join(". ") || tx("No rule matched")}</span></span>
      </Tip>
    </div>
  );
}

export function ApprovalCard({ a, hideTask }: { a: Approval; hideTask?: boolean }) {
  const names = useNames();
  const to = useTo();
  const pending = a.status === "PENDING";
  const cmd = commandOf(a);
  // Names and the warning in place of the raw request.
  const asksPower = usePowerAsk(a);
  const power = asksPower.power;
  // The provider names every main agent alike.
  const main = a.agent_name === "Main agent";
  const leads = useSupervisor(main ? a.task_id : undefined);
  const asker = main && leads(a.session_id) ? tx("Supervisor") : a.agent_name;
  return (
    <article aria-label={a.action} className={cn("rounded-lg border bg-surface", pending && "border-line-strong")}>
      <header className="flex flex-wrap items-center gap-x-3 gap-y-1 border-b px-3 py-2">
        <Status status={a.status} />
        <span className="font-medium [overflow-wrap:anywhere]">{power ? tx("Sleep, restart or shut down a computer") : a.tool_name}</span>
        {power && <span className="mono text-xs text-ink-3 [overflow-wrap:anywhere]">{a.tool_name}</span>}
        {a.simulated && <SimulatedBadge />}
        <span className="ml-auto flex items-center gap-3">{pending && a.expires_at && <Countdown at={a.expires_at} />}<RelTime at={a.requested_at} /></span>
      </header>
      <div className="space-y-2.5 px-3 py-2.5">
        {power ? <PowerAsk a={a} ask={asksPower} /> : <>
          {a.action !== cmd && <p className="[overflow-wrap:anywhere]">{a.action}</p>}
          <TextBlock mono text={cmd} max={600} />
        </>}
        {a.risk && <RiskReasons risk={a.risk} />}
        <KV items={[
          [tx("Agent"), <Val key="a" why={tx("The provider did not say which agent asked.")}>{asker}</Val>],
          ...(hideTask ? [] : [[tx("Task"), a.task_id ? <Link key="t" className="min-w-0 [overflow-wrap:anywhere] text-accent hover:underline" to={to(`/tasks/${a.task_id}`)}>{a.task_title ?? tx("Open task")}</Link> : <span key="t" className="text-ink-3">{tx("Not linked to a task")}</span>] as [string, React.ReactNode]]),
          [tx("Session"), <Link key="s" className="text-accent hover:underline" to={to(`/sessions/${a.session_id}`)}>{tx("Session of {0}", names.provider(a.provider))}</Link>],
          ...(a.reason ? [[tx("Reason given"), a.reason] as [string, React.ReactNode]] : []),
          ...(!pending ? [[a.status === "WITHDRAWN" ? tx("Taken back") : tx("Answered"), <span key="r">{a.resolved_by ? tx("by {0}, ", a.resolved_by) : ""}<RelTime at={a.resolved_at} />{a.resolution_reason && <span className="text-ink-2"> · {tr(a.resolution_reason)}</span>}</span>] as [string, React.ReactNode]] : []),
        ]} />
        {a.input && <Disclosure summary={tx("Full input")}><Json value={a.input} /></Disclosure>}
      </div>
      {/* A long request scrolls under the answer, which stays in view. */}
      {pending && <footer className="sticky bottom-0 z-1 flex items-center justify-end rounded-b-lg border-t bg-surface px-3 py-2"><ApprovalActions a={a} /></footer>}
    </article>
  );
}

export function ApprovalsPanel({ scope }: { scope: { session_id?: string; task_id?: string } }) {
  const q = useApprovals(scope);
  if (!q.data) return q.error ? <ErrorState error={q.error} retry={() => void q.refetch()} /> : <RowSkeleton />;
  if (!q.rows.length) return <Empty title={tx("No approval requests")}>{tx("When the agent asks for permission, the request appears here.")}</Empty>;
  const sorted = [...q.rows].sort((a, b) => Number(b.status === "PENDING") - Number(a.status === "PENDING"));
  return <div className="@container h-full overflow-y-auto p-4"><div className="max-w-400 space-y-3"><div className={cn("grid items-start gap-3", sorted.length > 1 && "@6xl:grid-cols-2")}>{sorted.map((a) => <ApprovalCard key={a.id} a={a} hideTask={!!scope.task_id} />)}</div>{q.hasNextPage && <Button onClick={() => void q.fetchNextPage()}>{tx("Load more")}</Button>}</div></div>;
}
