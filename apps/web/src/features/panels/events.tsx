import { BASIS, eventLabel } from "@/lib/status";
import { useVirtualizer } from "@tanstack/react-virtual";
import { ChevronRight, Info, Link2, OctagonAlert, ShieldCheck, TriangleAlert } from "lucide-react";
import { memo, useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Link } from "react-router";
import type { AmcEvent } from "@/api/types";
import { useEvent, useEvents, type EventFilters } from "@/api/queries";
import { CopyText, Json } from "@/components/layout";
import { Empty, ErrorState, Gate, RowSkeleton, Skeleton } from "@/components/states";
import { SimulatedBadge } from "@/components/status";
import { cn } from "@/lib/cn";
import { formatClock, formatDateTime, shortId } from "@/lib/format";
import { useListKeys } from "@/lib/hooks";
import { useTo } from "@/lib/nav";
import { tx } from "@/lib/i18n";

const SEVERITY = {
  info: { icon: Info, cls: "text-ink-3", label: tx("Info") },
  warn: { icon: TriangleAlert, cls: "text-warn", label: tx("Warning") },
  error: { icon: OctagonAlert, cls: "text-err", label: tx("Error") },
} as const;

/** Virtualized event rows. `events` are in display order. */
export function EventList({
  events, footer, onScrolledFromTop, onEndReached, scrollKey,
}: { events: readonly AmcEvent[]; footer?: ReactNode; onScrolledFromTop?: (away: boolean) => void; onEndReached?: () => void; scrollKey?: unknown }) {
  const scroll = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  const toggle = useCallback((id: string) => setOpen((s) => {
    const n = new Set(s);
    if (!n.delete(id)) n.add(id);
    return n;
  }), []);
  const v = useVirtualizer({
    count: events.length, getScrollElement: () => scroll.current, estimateSize: () => 28, overscan: 14,
    getItemKey: (i) => events[i]?.event_id ?? i, initialRect: { width: 1000, height: 640 },
  });
  const [active, setActive] = useListKeys(events.length, (i) => { const e = events[i]; if (e) toggle(e.event_id); }, (i) => v.scrollToIndex(i));
  const items = v.getVirtualItems();
  const last = items[items.length - 1]?.index ?? 0;
  useEffect(() => { if (events.length && last >= events.length - 10) onEndReached?.(); }, [last, events.length, onEndReached]);
  useEffect(() => { scroll.current?.scrollTo({ top: 0 }); }, [scrollKey]);
  return (
    <div ref={scroll} className="@container min-h-0 flex-1 overflow-auto" onScroll={(e) => onScrolledFromTop?.(e.currentTarget.scrollTop > 40)}>
      <div role="list" aria-label={tx("Events")} className="relative" style={{ height: v.getTotalSize() }}>
        {items.map((it) => {
          const e = events[it.index];
          return e ? (
            <div key={it.key} role="listitem" data-index={it.index} ref={v.measureElement} className="absolute inset-x-0" style={{ transform: `translateY(${it.start}px)` }}>
              <EventRow e={e} open={open.has(e.event_id)} active={it.index === active} onToggle={toggle} onFocusRow={() => setActive(it.index)} />
            </div>
          ) : null;
        })}
      </div>
      {footer}
    </div>
  );
}

const EventRow = memo(function EventRow({ e, open, active, onToggle, onFocusRow }: { e: AmcEvent; open: boolean; active: boolean; onToggle: (id: string) => void; onFocusRow: () => void }) {
  const s = SEVERITY[e.severity];
  return (
    <div className={cn("border-b", open && "bg-hover/50")}>
      <button type="button" aria-expanded={open} onClick={() => { onFocusRow(); onToggle(e.event_id); }}
        className={cn("flex h-7 w-full items-center gap-2 px-3 text-left hover:bg-hover", active && "bg-hover shadow-[inset_2px_0_0_var(--accent)]")}>
        <ChevronRight className={cn("size-3 shrink-0 text-ink-3 transition-transform", open && "rotate-90")} aria-hidden />
        <span className="mono tnum w-21 shrink-0 text-ink-3" title={formatDateTime(e.timestamp) ?? ""}>{formatClock(e.timestamp, true)}</span>
        <s.icon className={cn("size-3.5 shrink-0", s.cls)} aria-label={s.label} />
        <span className="flex w-38 shrink-0 items-center gap-1 @max-md:w-24 @6xl:w-56" title={e.event_type}>{e.event_type === "permission.changed" && <ShieldCheck className="size-3.5 shrink-0 text-ink-2" aria-hidden />}<span className="truncate">{eventLabel(e.event_type)}</span></span>
        <span className="w-44 shrink-0 truncate text-ink-2 @max-2xl:hidden @6xl:w-72" title={e.session_title ?? ""}>{e.agent_name ?? e.session_title ?? (e.session_id ? shortId(e.session_id) : "")}</span>
        <span className="min-w-0 flex-1 truncate">{e.summary}</span>
        {e.simulated && <SimulatedBadge />}
      </button>
      {open && <EventDetail e={e} />}
    </div>
  );
});

function EventDetail({ e }: { e: AmcEvent }) {
  const q = useEvent(e.event_id);
  const to = useTo();
  const link = "inline-flex items-center gap-1 text-accent hover:underline";
  return (
    <div className="space-y-2 border-t bg-bg px-8 py-2.5 @max-md:px-3">
      {/* The row shows one line of this; here it is whole. */}
      {e.summary && <p className="[overflow-wrap:anywhere] whitespace-pre-wrap">{e.summary}</p>}
      {(e.agent_name ?? e.session_title) && <p className="text-sm [overflow-wrap:anywhere] text-ink-2">{[e.agent_name, e.session_title].filter(Boolean).join(" · ")}</p>}
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
        <span className="text-ink-3">seq <span className="mono tnum text-ink-2">{e.seq}</span></span>
        <span className="text-ink-3">{tx("source")} <span className="mono text-ink-2">{e.source}</span></span>
        <span className="flex items-center gap-1 text-ink-3">{tx("basis")} <span className="text-ink-2" title={BASIS[e.basis].help}>{BASIS[e.basis].label}</span></span>
        <span className="flex items-center gap-1 text-ink-3">id <CopyText text={e.event_id} short /></span>
        {e.session_id && <Link className={link} to={to(`/sessions/${e.session_id}`)}>{tx("Session")}</Link>}
        {e.task_id && <Link className={link} to={to(`/tasks/${e.task_id}`)}>{tx("Task")}</Link>}
        {e.agent_id && <Link className={link} to={to("/live", { mode: "history", agent: e.agent_id })}>{tx("Same agent")}</Link>}
        {e.correlation_id && <Link className={link} to={to("/live", { mode: "history", correlation: e.correlation_id })}><Link2 className="size-3" />{tx("Correlated events")}</Link>}
        {e.causation_id && <span className="flex items-center gap-1 text-ink-3">{tx("caused by")} <CopyText text={e.causation_id} short /></span>}
      </div>
      <Gate q={q} skeleton={<Skeleton className="h-20 w-full" />}>{(full) => <Json value={full} />}</Gate>
    </div>
  );
}

/** Newest first, for a session, task or agent. */
export function EventsPanel({ filters }: { filters: EventFilters }) {
  const q = useEvents(filters);
  if (!q.data) return q.error ? <ErrorState error={q.error} retry={() => void q.refetch()} /> : <RowSkeleton rows={12} />;
  if (!q.rows.length) return <Empty title={tx("No events")}>{tx("Events that belong here appear as they arrive.")}</Empty>;
  return <div className="flex h-full min-h-0 flex-col"><EventList events={q.rows} onEndReached={() => { if (q.hasNextPage && !q.isFetchingNextPage) void q.fetchNextPage(); }} footer={q.isFetchingNextPage ? <RowSkeleton rows={2} /> : null} /></div>;
}
