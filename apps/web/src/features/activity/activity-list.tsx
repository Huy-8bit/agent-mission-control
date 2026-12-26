import { Bot, BotOff, ChevronRight, CircleCheck, CirclePlay, CircleStop, FilePenLine, FileSearch, FlaskConical, GitFork, MessageSquareText, Package, Search, SquareTerminal, type LucideIcon, UserRound, Wrench } from "lucide-react";
import { useState, type ReactNode } from "react";
import { Link } from "react-router";
import type { useActivity } from "@/api/queries";
import type { ActivityItem } from "@/api/types";
import { lastPart } from "@/components/path";
import { Empty, ErrorState, RowSkeleton } from "@/components/states";
import { StatusIcon } from "@/components/status";
import { Duration, RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { ownWords, plainText } from "@/features/chat/text";
import { cn } from "@/lib/cn";
import { formatInt } from "@/lib/format";
import { tr, tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { statusMeta } from "@/lib/status";

const ICON: Record<ActivityItem["kind"], LucideIcon> = {
  edited: FilePenLine, read: FileSearch, searched: Search, tested: FlaskConical, ran: SquareTerminal, delegated: GitFork, tool: Wrench, said: MessageSquareText, asked: UserRound,
  agent_started: Bot, agent_completed: CircleCheck, agent_failed: BotOff, run_started: CirclePlay, run_ended: CircleStop, artifact: Package,
};

/** What happened, in one short sentence. It never says more than the calls behind it do. */
export function activityTitle(a: ActivityItem): string {
  const n = formatInt(a.count), one = a.count === 1, live = a.status === "RUNNING";
  switch (a.kind) {
    case "edited": return one ? tx("Changed a file") : tx("Changed files {0} times", n);
    case "read": return one ? tx("Read a file") : tx("Read {0} files", n);
    case "searched": return one ? tx("Searched") : tx("Searched {0} times", n);
    case "tested": return live ? tx("Runs tests") : one ? tx("Ran tests") : tx("Ran tests {0} times", n);
    case "ran": return live && one ? tx("Runs a command") : one ? tx("Ran a command") : tx("Ran {0} commands", n);
    case "delegated": return one ? tx("Gave work to a sub-agent") : tx("Gave work to {0} sub-agents", n);
    case "tool": return one ? tx("Used a tool") : tx("Used tools {0} times", n);
    case "said": return tx("Agent wrote");
    case "asked": return tx("You wrote");
    case "agent_started": return tx("A sub-agent started");
    case "agent_completed": return tx("A sub-agent finished");
    case "agent_failed": return tx("A sub-agent failed");
    case "run_started": return tx("Run started");
    case "run_ended": return tx("Run ended");
    case "artifact": return tx("Made a result");
  }
}

export function ActivityRow({ a, showTask, onOpen, compact, selected }: { a: ActivityItem; showTask?: boolean; onOpen?: (a: ActivityItem) => void; compact?: boolean; selected?: boolean }) {
  const to = useTo();
  const Icon = ICON[a.kind];
  const text = a.text && (a.kind === "asked" ? ownWords(a.text) : a.kind === "run_ended" ? statusMeta(a.text).exact : a.kind === "artifact" ? tr(a.text) : plainText(a.text));
  const files = a.kind === "edited" || a.kind === "read";
  const more = a.count - a.names.length;
  // A page with a drawer for the details needs no second way to them.
  const raw = !onOpen && (a.names.length > 0 || !!a.error);
  const [open, setOpen] = useState(false);
  const bad = a.status === "FAILED" || a.kind === "agent_failed";
  return (
    <li className={cn("relative flex gap-2.5 px-3", compact ? "py-1.5" : "py-2", onOpen && "hover:bg-hover", selected && "bg-selected")}>
      <span className={cn("mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-full border bg-surface", bad ? "border-err/50 text-err" : a.status === "RUNNING" ? "border-run/50 text-run" : "text-ink-2")}><Icon className="size-3.5" strokeWidth={1.75} aria-hidden /></span>
      <div className="min-w-0 flex-1">
        <p className="flex flex-wrap items-baseline gap-x-1.5">
          {onOpen ? <button type="button" aria-pressed={selected} onClick={() => onOpen(a)} className="text-left font-medium after:absolute after:inset-0">{activityTitle(a)}</button>
            : raw ? <button type="button" aria-expanded={open} title={open ? tx("Hide the details") : tx("Technical details")} onClick={() => setOpen(!open)} className="inline-flex items-center gap-1 text-left font-medium hover:underline">{activityTitle(a)}<ChevronRight className={cn("size-3 shrink-0 text-ink-3 transition-transform", open && "rotate-90")} aria-hidden /></button>
            : <span className="font-medium">{activityTitle(a)}</span>}
          {a.status === "RUNNING" && <span className="inline-flex items-center gap-1 text-xs text-run"><StatusIcon status="RUNNING" className="size-3" />{tx("still running")}</span>}
          {a.failed > 0 && <span className="text-xs text-err">{a.failed === a.count ? tx("failed") : tx("{0} failed", formatInt(a.failed))}</span>}
          <span className="text-xs text-ink-3">{a.agent_is_main ? tx("Main agent") : (a.agent_name ?? tx("Sub-agent"))}</span>
          <span className="ml-auto flex items-center gap-2 text-xs text-ink-3">{!compact && a.until && a.count > 0 && a.at !== a.until && <Duration from={a.at} to={a.until} />}<RelTime at={a.until ?? a.at} className="tnum" /></span>
        </p>
        {files && a.names.length > 0 && <p className="truncate text-sm text-ink-2">{a.names.map(lastPart).join(", ")}{more > 0 && ` +${formatInt(more)}`}</p>}
        {text && <p className={cn("text-sm text-ink-2 [overflow-wrap:anywhere]", compact ? "line-clamp-1" : "line-clamp-3")}>{text}</p>}
        {open && <div className="relative z-1 mt-1 max-h-60 space-y-1 overflow-y-auto rounded-md border bg-bg px-2 py-1.5">{a.names.map((x, n) => <p key={n} className="mono text-xs whitespace-pre-wrap [overflow-wrap:anywhere]">{x}</p>)}{a.error && <p className="text-sm whitespace-pre-wrap text-err [overflow-wrap:anywhere]">{tr(a.error)}</p>}</div>}
        {showTask && a.task_id && <Link to={to(`/tasks/${a.task_id}`)} className="relative z-1 block w-fit max-w-full truncate text-xs text-ink-3 hover:text-ink hover:underline">{a.task_title}</Link>}
      </div>
    </li>
  );
}

/** The feed of `useActivity`: a history that a person can follow, not a log. */
export function ActivityList({ q, showTask, compact, onOpen, empty, max }: { q: ReturnType<typeof useActivity>; showTask?: boolean; compact?: boolean; onOpen?: (a: ActivityItem) => void; empty?: ReactNode; max?: number }) {
  if (!q.data) return q.error ? <ErrorState error={q.error} retry={() => void q.refetch()} /> : <RowSkeleton rows={5} />;
  const rows = max ? q.rows.slice(0, max) : q.rows;
  if (!rows.length) return <>{empty ?? <Empty title={tx("Nothing happened yet")}>{tx("Steps appear here as soon as an agent works.")}</Empty>}</>;
  return (
    <>
      <ol aria-label={tx("Activity")} className="divide-y">{rows.map((a) => <ActivityRow key={a.id} a={a} showTask={showTask} compact={compact} onOpen={onOpen} />)}</ol>
      {!max && q.hasNextPage && <div className="flex justify-center border-t p-2"><Button size="sm" disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>{tx("Show earlier steps")}</Button></div>}
    </>
  );
}
