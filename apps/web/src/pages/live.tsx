import { EVENT_GROUPS } from "@/lib/status";
import { ArrowUp, History, Pause, Play, Radio, RotateCcw, SkipForward } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { AmcEvent } from "@/api/types";
import { useEvents, useSessions, type EventFilters } from "@/api/queries";
import { Banner, Page, PageHeader } from "@/components/layout";
import { Empty, ErrorState, RowSkeleton } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Segmented, Select, SwitchRow } from "@/components/ui/controls";
import { ClearFilters, MultiFilter, UrlSearch } from "@/features/filters";
import { EventList } from "@/features/panels/events";
import { formatClock, formatDateTime, formatDuration, formatInt, plural, shortId } from "@/lib/format";
import { useFilters, useStored } from "@/lib/hooks";
import { useWorkspaceFilter } from "@/lib/nav";
import { seedActivity } from "@/features/shell/stream-provider";
import { filterEvents } from "@/lib/event-filter";
import { countAt, playbackOffsets } from "@/lib/playback";
import { ACTIVITY_CAPACITY, useLiveView } from "@/stores/activity";
import { useConnection } from "@/stores/ui";
import { sessionTitle } from "./sessions";
import { tx } from "@/lib/i18n";

const SEVERITIES = [{ value: "info", label: tx("Info") }, { value: "warn", label: tx("Warning") }, { value: "error", label: tx("Error") }];
type Mode = "live" | "history" | "replay";
const PARAMS = ["q", "type", "severity", "session", "agent", "correlation"];

export default function LivePage() {
  const { get, set } = useFilters();
  const workspace_id = useWorkspaceFilter();
  const mode = (get("mode") ?? "live") as Mode;
  const sessions = useSessions({ workspace_id }, 100);
  const session_id = get("session");
  const filters = useMemo<EventFilters>(() => ({ workspace_id, session_id, agent_id: get("agent"), correlation_id: get("correlation"), type: get("type"), severity: get("severity"), q: get("q") }), [workspace_id, session_id, get]);
  const known = sessions.rows.some((s) => s.id === session_id);
  return (
    <Page>
      <PageHeader title={tx("Raw events")} intro={tx("The technical record: every event as it arrived. For what the agents did in words, see Activity.")} >
        <Segmented<Mode> label={tx("Mode")} value={mode} onChange={(m) => set({ mode: m === "live" ? undefined : m })} options={[{ value: "live", label: <><Radio />{tx("Live")}</> }, { value: "history", label: <><History />{tx("History")}</> }, { value: "replay", label: <><Play />{tx("Playback")}</> }]} />
        <UrlSearch placeholder={mode === "history" ? tx("Search all stored events") : tx("Search the events below")} className="w-64" />
        <MultiFilter param="type" label={tx("Type")} options={EVENT_GROUPS} />
        <MultiFilter param="severity" label={tx("Severity")} options={SEVERITIES} />
        <Select size="sm" clearable label={tx("Session")} placeholder={mode === "replay" ? tx("Choose a session") : tx("All sessions")} className="max-w-60" value={session_id} onChange={(v) => set({ session: v })}
          options={[...(session_id && !known ? [{ value: session_id, label: tx("Session {0}", shortId(session_id)) }] : []), ...sessions.rows.map((s) => ({ value: s.id, label: sessionTitle(s) }))]} />
        <Chip label={tx("Agent")} param="agent" /><Chip label={tx("Correlation")} param="correlation" />
        <ClearFilters params={PARAMS} />
      </PageHeader>
      {mode === "live" ? <Live filters={filters} /> : mode === "history" ? <Stored filters={filters} /> : <Replay key={session_id} filters={filters} />}
    </Page>
  );
}

function Chip({ label, param }: { label: string; param: string }) {
  const { get, set } = useFilters();
  const v = get(param);
  if (!v) return null;
  return <Button onClick={() => set({ [param]: undefined })} title={tx("Remove this filter")}>{label} <span className="mono">{shortId(v)}</span> ×</Button>;
}

function Live({ filters }: { filters: EventFilters }) {
  const view = useLiveView();
  const state = useConnection((s) => s.state);
  // Scrolling away holds the list still, so rows do not move under the pointer.
  const [away, setAway] = useState(false);
  const [byHand, setByHand] = useState(false);
  const { pause, resume } = view;
  useEffect(() => { if (byHand || away) pause(); else resume(); }, [byHand, away, pause, resume]);
  const [top, setTop] = useState(0);

  const [seed, setSeed] = useState<"loading" | "done" | "failed">("loading");
  useEffect(() => {
    const ctl = new AbortController();
    seedActivity(ctl.signal).then(() => setSeed("done")).catch(() => { if (!ctl.signal.aborted) setSeed("failed"); });
    return () => ctl.abort();
  }, []);
  const shown = useMemo(() => filterEvents(view.events, filters).reverse(), [view.events, filters]);
  return (
    <>
      <div className="flex min-h-9 shrink-0 flex-wrap items-center gap-3 border-b bg-surface px-4 py-1">
        <Button size="sm" onClick={() => setByHand(!byHand)} aria-pressed={byHand}>{byHand ? <Play /> : <Pause />}{byHand ? tx("Resume view") : tx("Pause view")}</Button>
        {view.paused ? (
          <span className="flex items-center gap-2 text-sm" role="status">
            <span className="tnum font-medium">{plural(view.buffered, "new event")}</span>
            <span className="text-ink-3">{byHand ? tx("Only this view is paused. Agents keep working.") : tx("The list holds still while you are scrolled down.")}</span>
            {!byHand && <Button size="sm" variant="ghost" onClick={() => { setTop((n) => n + 1); setAway(false); }}><ArrowUp />{tx("Back to the newest")}</Button>}
          </span>
        ) : <span className="text-sm text-ink-3">{state === "live" ? tx("Newest first.") : tx("Not connected. New events are missing until the connection is back.")}</span>}
        <span className="tnum ml-auto text-sm text-ink-3" title={tx("This view keeps the newest {0} events. Older ones are in History.", formatInt(ACTIVITY_CAPACITY))}>{formatInt(shown.length)} {tx("of")} {formatInt(view.events.length)} {tx("in view")}</span>
      </div>
      {shown.length ? <EventList events={shown} onScrolledFromTop={setAway} scrollKey={top} />
        : seed === "loading" ? <RowSkeleton rows={12} />
        : <Empty icon={Radio} title={view.events.length ? tx("No recent event matches") : seed === "failed" ? tx("Stored events could not be loaded") : tx("Waiting for events")}>{view.events.length ? tx("Live search covers only what is in view. Switch to History to search everything.") : tx("Events appear here within a second of happening.")}</Empty>}
    </>
  );
}

function Stored({ filters }: { filters: EventFilters }) {
  const q = useEvents(filters, { live: false });
  const more = useCallback(() => { if (q.hasNextPage && !q.isFetchingNextPage) void q.fetchNextPage(); }, [q]);
  return (
    <>
      <div className="flex min-h-9 shrink-0 items-center gap-3 border-b bg-surface px-4 py-1">
        <Button size="sm" onClick={() => void q.refetch()} disabled={q.isFetching}><RotateCcw />{tx("Refresh")}</Button>
        <span className="text-sm text-ink-3">{tx("Stored events, newest first. This list does not update by itself.")}</span>
        <span className="tnum ml-auto text-sm text-ink-3">{formatInt(q.rows.length)} {tx("loaded")}{q.hasNextPage && ` · ${tx("more below")}`}</span>
      </div>
      {!q.data ? (q.error ? <ErrorState error={q.error} retry={() => void q.refetch()} /> : <RowSkeleton rows={14} />)
        : q.rows.length ? <EventList events={q.rows} onEndReached={more} footer={q.isFetchingNextPage ? <RowSkeleton rows={3} /> : !q.hasNextPage ? <p className="py-3 text-center text-sm text-ink-3">{tx("The oldest stored event is above. Older ones may have been removed by retention.")}</p> : null} />
        : <Empty icon={History} title={tx("No stored event matches")}>{tx("Remove a filter to see more.")}</Empty>}
    </>
  );
}

const SPEEDS = ["1", "5", "20", "100"];
const MAX_EVENTS = 5000;
function Replay({ filters }: { filters: EventFilters }) {
  const ready = !!filters.session_id;
  const q = useEvents({ session_id: filters.session_id, order: "asc" }, { live: false, enabled: ready, limit: 500 });
  const { hasNextPage, isFetchingNextPage, fetchNextPage, rows } = q;
  const loading = !!hasNextPage && rows.length < MAX_EVENTS;
  useEffect(() => { if (loading && !isFetchingNextPage) void fetchNextPage(); }, [loading, isFetchingNextPage, fetchNextPage]);
  if (!ready) return <Empty icon={Play} title={tx("Choose a session to play back")}>{tx("Its stored events are shown in the order they happened. Nothing is executed again.")}</Empty>;
  if (q.error && !rows.length) return <ErrorState error={q.error} retry={() => void q.refetch()} />;
  if (!q.data || loading) return <><p className="px-4 pt-3 text-sm text-ink-3" role="status">{tx("Loading events")}{rows.length ? tx(", {0} so far", formatInt(rows.length)) : ""}</p><RowSkeleton rows={12} /></>;
  if (!rows.length) return <Empty icon={Play} title={tx("No stored events")}>{tx("The events of this session may have been removed by retention.")}</Empty>;
  return <Player events={rows} filters={filters} cut={!!hasNextPage} />;
}

function Player({ events, filters, cut }: { events: AmcEvent[]; filters: EventFilters; cut: boolean }) {
  const [skip, setSkip] = useStored("amc.live.shortenPauses", true);
  const [speed, setSpeed] = useStored("amc.live.speed", "5");
  const [playing, setPlaying] = useState(true);
  const [pos, setPos] = useState(0);
  const offsets = useMemo(() => playbackOffsets(events.map((e) => Date.parse(e.timestamp)), skip ? 2000 : Infinity), [events, skip]);
  const total = offsets[offsets.length - 1] ?? 0;
  const n = countAt(offsets, pos);
  const posRef = useRef(pos);
  posRef.current = pos;
  useEffect(() => {
    if (!playing) return;
    let last = performance.now();
    const t = setInterval(() => {
      const now = performance.now();
      const next = Math.min(total, posRef.current + (now - last) * Number(speed));
      last = now;
      setPos(next);
      if (next >= total) setPlaying(false);
    }, 80);
    return () => clearInterval(t);
  }, [playing, speed, total]);
  const shown = useMemo(() => filterEvents(events.slice(0, n), { ...filters, workspace_id: undefined }).reverse(), [events, n, filters]);
  const current = events[Math.max(0, n - 1)];
  const step = () => { setPlaying(false); setPos(offsets[n] ?? total); };
  return (
    <>
      <Banner icon={<History />}>{tx("Playback of recorded events. Nothing is executed, and the session is not affected.")}{cut && tx(" Only the first {0} events are loaded.", formatInt(events.length))}</Banner>
      <div className="flex shrink-0 flex-wrap items-center gap-3 border-b bg-surface px-4 py-2">
        <Button variant="primary" onClick={() => { if (n >= events.length && !playing) setPos(0); setPlaying(!playing); }}>{playing ? <Pause /> : <Play />}{playing ? tx("Pause") : n >= events.length ? tx("Play again") : tx("Play")}</Button>
        <Button size="icon" aria-label={tx("Next event")} title={tx("Next event")} disabled={n >= events.length} onClick={step}><SkipForward /></Button>
        <input type="range" aria-label={tx("Playback position")} aria-valuetext={tx("Event {0} of {1}", n, events.length)} min={0} max={Math.max(1, total)} value={pos} onChange={(e) => setPos(Number(e.target.value))} className="h-1 min-w-40 flex-1 accent-(--accent)" />
        <span className="tnum text-sm text-ink-2">{formatInt(n)} / {formatInt(events.length)}</span>
        <Segmented label={tx("Speed")} value={speed} onChange={setSpeed} options={SPEEDS.map((s) => ({ value: s, label: `${s}×` }))} />
        <SwitchRow label={tx("Shorten pauses")} checked={skip} onCheckedChange={(v) => { setSkip(v); setPos(0); }} />
        {current && <span className="w-full text-sm text-ink-3">{tx("At")} <span className="mono tnum text-ink-2" title={formatDateTime(current.timestamp) ?? ""}>{formatClock(current.timestamp, true)}</span> {tx("in the recording.")} {formatDuration(total / Number(speed))} {tx("to play at this speed.")}</span>}
      </div>
      <EventList events={shown} />
    </>
  );
}
