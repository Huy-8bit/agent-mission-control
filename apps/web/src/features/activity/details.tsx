import { ArrowRight, Bot, ListChecks, SquareTerminal } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router";
import type { ActivityItem, ToolCall } from "@/api/types";
import { Md } from "@/components/markdown";
import { ErrorState, RowSkeleton } from "@/components/states";
import { StatusIcon } from "@/components/status";
import { Duration } from "@/components/time";
import { ownWords } from "@/features/chat/text";
import { useCallsById } from "@/features/monitor/calls";
import { stepTitle } from "@/features/panels/steps";
import { ToolCallDetail } from "@/features/panels/tool-calls";
import { cn } from "@/lib/cn";
import { formatDateTime, formatInt } from "@/lib/format";
import { tr, tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";

/** What lies behind one line of the feed: the calls themselves, the whole text, and the way to the work. */
export function ActivityDetails({ a }: { a: ActivityItem }) {
  const { calls, pending, error, retry } = useCallsById(a.tool_call_ids, a.agent_id ? { agent_id: a.agent_id } : { session_id: a.session_id ?? undefined });
  const to = useTo();
  // The sentence about a changed permission mode says what the names and the error below say.
  const text = a.kind !== "permission_changed" && a.text && (a.kind === "asked" ? ownWords(a.text) : a.text);
  const link = "inline-flex min-w-0 max-w-full items-center gap-1.5 text-accent hover:underline [&_svg]:size-3.5 [&_svg]:shrink-0";
  return (
    <div className="space-y-4 p-3">
      <p className="flex flex-wrap gap-x-3 text-sm text-ink-3"><span className="tnum">{formatDateTime(a.at)}</span>{a.until && a.until !== a.at && <Duration from={a.at} to={a.until} />}</p>
      <ul className="space-y-1">
        {a.task_id && <li><Link className={link} to={to(`/tasks/${a.task_id}`)}><ListChecks /><span className="min-w-0 [overflow-wrap:anywhere]">{a.task_title ?? tx("Open task")}</span></Link></li>}
        {a.agent_id && <li><Link className={link} to={to("/agents", { agent: a.agent_id, session: a.session_id ?? undefined })}><Bot /><span className="min-w-0 [overflow-wrap:anywhere]">{a.agent_is_main ? tx("Main agent") : (a.agent_name ?? tx("Sub-agent"))}</span></Link></li>}
        {a.session_id && <li><Link className={link} to={to(`/sessions/${a.session_id}`)}><SquareTerminal />{tx("Open session")}</Link></li>}
      </ul>
      {a.error && <p className="rounded-md border border-err/40 bg-err/8 px-2.5 py-2 whitespace-pre-wrap text-err [overflow-wrap:anywhere]">{tr(a.error)}</p>}
      {text && <div className="rounded-md border bg-bg px-3 py-2"><Md text={text} /></div>}
      {a.tool_call_ids.length > 0 ? (
        <section aria-label={tx("Steps behind it")}>
          <h3 className="mb-1.5 text-sm font-semibold">{tx("Steps behind it")} <span className="tnum font-normal text-ink-3">{formatInt(a.count)}</span></h3>
          {calls.length > 0 && <ul className="divide-y overflow-hidden rounded-md border">{calls.map((c) => <Call key={c.id} c={c} open={calls.length === 1} />)}</ul>}
          {pending ? (error ? <ErrorState error={error} retry={retry} /> : <RowSkeleton rows={Math.min(4, a.tool_call_ids.length)} />)
            : calls.length < a.count && <p className="mt-1.5 text-sm text-ink-3">{tx("{0} steps are not stored any more, or are too far back to show here.", a.count - calls.length)}</p>}
        </section>
      ) : a.names.length > 0 && <ul className="mono space-y-0.5 text-sm [overflow-wrap:anywhere]">{a.names.map((n, i) => <li key={i}>{n}</li>)}</ul>}
    </div>
  );
}

function Call({ c, open: first }: { c: ToolCall; open: boolean }) {
  const [open, setOpen] = useState(first);
  return (
    <li>
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="flex w-full items-center gap-2 px-2.5 py-1.5 text-left hover:bg-hover">
        <StatusIcon status={c.status} /><span className="min-w-0 flex-1 [overflow-wrap:anywhere]">{stepTitle(c)}</span><Duration value={c.duration_ms} /><ArrowRight className={cn("size-3.5 text-ink-3 transition-transform", open && "rotate-90")} aria-hidden />
      </button>
      {open && <div className="border-t bg-bg"><ToolCallDetail call={c} /></div>}
    </li>
  );
}
