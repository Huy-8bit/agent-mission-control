import { useVirtualizer } from "@tanstack/react-virtual";
import { ArrowRightToLine, ChartNoAxesColumn, ChevronRight, ChevronsDownUp, ChevronsUpDown, CircleX, Play, Radio, Scan, X, ZoomIn, ZoomOut } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Empty } from "@/components/states";
import { StatusIcon } from "@/components/status";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/controls";
import { Menu, MenuCheck, MenuContent, MenuTrigger } from "@/components/ui/menu";
import { Tip } from "@/components/ui/overlay";
import { Panel, PanelGroup, ResizeHandle } from "@/components/ui/resizable";
import { cn } from "@/lib/cn";
import { formatClock, formatDateTime, formatDay, formatDuration } from "@/lib/format";
import { useListKeys, useNow, useStored } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { statusMeta } from "@/lib/status";
import { bottlenecks, buildTrace, clampView, clockTicks, isStep, mostAtOnce, panView, problems, traceRows, zoomView, type StateFilter, type TraceNode, type TraceSpan, type View } from "@/lib/trace";
import { lastPart } from "@/components/path";
import { Bar, kindOf, Legend, Longest, Minimap, SpanDetail, STEP_FILTERS } from "./parts";

const ROW = 28;
/** Narrower than this, the details lie below the rows and not beside them. */
const WIDE = 860;
const FOLLOW = 10 * 60_000;

/** The time of a tick, as exact as the distance between two ticks asks for. */
function tickText(t: number, step: number, before: number | undefined): string {
  if (step >= 864e5) return formatDay(t);
  const clock = formatClock(t, step < 1000);
  const text = step < 1000 ? clock : step < 60_000 ? clock : clock.slice(0, 5);
  return before !== undefined && new Date(before).getDate() !== new Date(t).getDate() ? `${formatDay(t)} ${text}` : text;
}

export function TraceViewer({
  spans, truncated, renderDetail, emptyText = tx("Spans appear when an agent starts working."),
}: { spans: readonly TraceSpan[]; truncated?: boolean; renderDetail?: (span: TraceSpan) => ReactNode; emptyText?: string }) {
  const live = useMemo(() => spans.some((s) => s.ended_at === null), [spans]);
  const now = useNow(live ? "second" : "off");
  const trace = useMemo(() => buildTrace(spans, now), [spans, now]);
  const [view, setView] = useState<View | null>(null); // null: everything, and it grows with time
  const [follow, setFollow] = useState(false);
  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(new Set());
  const [opened, setOpened] = useState<ReadonlySet<string>>(new Set());
  const [hidden, setHidden] = useState<ReadonlySet<string>>(new Set());
  const [state, setState] = useState<StateFilter>();
  const [agent, setAgent] = useState<string>();
  const [selected, setSelected] = useState<string | null>(null);
  const [longest, setLongest] = useState(false);
  const [nameWidth, setNameWidth] = useStored("amc.trace.nameWidth", 280);

  const bounds = useMemo<View>(() => ({ start: trace.start, end: trace.end }), [trace.start, trace.end]);
  const v = useMemo(() => {
    if (!view) return bounds;
    const w = view.end - view.start;
    return clampView(follow ? { start: bounds.end - w, end: bounds.end } : view, bounds);
  }, [view, bounds, follow]);
  const rows = useMemo(() => traceRows(trace, collapsed, opened, { hidden, state, agent }), [trace, collapsed, opened, hidden, state, agent]);
  const byId = useMemo(() => new Map(trace.all.map((n) => [n.span.id, n])), [trace]);
  const node = selected ? byId.get(selected) : undefined;
  const bad = useMemo(() => problems(trace), [trace]);
  const refused = useMemo(() => trace.all.filter((n) => n.span.status === "DENIED").length, [trace]);
  const agents = useMemo(() => trace.all.filter((n) => n.span.kind === "agent"), [trace]);
  const withSteps = useMemo(() => trace.all.filter((n) => n.children.some(isStep)).map((n) => n.span.id), [trace]);

  const scroll = useRef<HTMLDivElement>(null);
  const virt = useVirtualizer({ count: rows.length, getScrollElement: () => scroll.current, estimateSize: () => ROW, overscan: 16, initialRect: { width: 1000, height: 600 } });
  const select = useCallback((id: string | null) => { setSelected(id); setLongest(false); }, []);
  const flip = (set: typeof setCollapsed) => (id: string) => set((c) => {
    const next = new Set(c);
    if (!next.delete(id)) next.add(id);
    return next;
  });
  const toggle = flip(setCollapsed);
  const toggleSteps = flip(setOpened);
  const [active, setActive] = useListKeys(rows.length, (i) => { const r = rows[i]; if (r) select(r.node.span.id); }, (i) => virt.scrollToIndex(i));

  /** Moves by hand end the following; a zoom keeps it. */
  const move = useCallback((next: View | null) => { setFollow(false); setView(next); }, []);

  // Widths: of the whole, for the place of the details; of the track, for ticks and for turning pixels into time.
  const box = useRef<HTMLDivElement>(null);
  const [wide, setWide] = useState(true);
  const track = useRef<HTMLDivElement>(null);
  const [trackWidth, setTrackWidth] = useState(600);
  const hasRows = trace.all.length > 0;
  useEffect(() => {
    if (!box.current || !track.current || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver((all) => { for (const e of all) if (e.target === box.current) setWide(e.contentRect.width >= WIDE); else setTrackWidth(Math.max(1, e.contentRect.width)); });
    ro.observe(box.current);
    ro.observe(track.current);
    return () => ro.disconnect();
  }, [hasRows, wide]);
  const fraction = (clientX: number) => {
    const r = track.current?.getBoundingClientRect();
    return r?.width ? Math.min(1, Math.max(0, (clientX - r.left) / r.width)) : 0;
  };

  const last = useRef({ v, bounds });
  last.current = { v, bounds };
  useEffect(() => {
    const el = scroll.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      const { v: cur, bounds: b } = last.current;
      if (e.ctrlKey || e.metaKey) {
        e.preventDefault();
        move(zoomView(cur, Math.exp(e.deltaY * 0.004), fraction(e.clientX), b));
      } else {
        const dx = e.shiftKey && !e.deltaX ? e.deltaY : e.deltaX;
        if (Math.abs(dx) <= Math.abs(e.shiftKey ? 0 : e.deltaY)) return;
        e.preventDefault();
        move(panView(cur, dx / 800, b));
      }
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, [hasRows, wide, move]);

  // Drag across the rows to zoom into that time range; a plain click selects the row.
  const [drag, setDrag] = useState<{ a: number; b: number } | null>(null);
  const startDrag = (e: React.PointerEvent) => {
    if (e.button !== 0) return;
    const a = fraction(e.clientX);
    const x0 = e.clientX;
    let b = a;
    let moved = false;
    const onMove = (m: PointerEvent) => {
      if (Math.abs(m.clientX - x0) > 4) moved = true;
      b = fraction(m.clientX);
      if (moved) setDrag({ a: Math.min(a, b), b: Math.max(a, b) });
    };
    const up = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", up);
      setDrag(null);
      if (!moved || Math.abs(a - b) < 0.004) return;
      const { v: cur, bounds: bo } = last.current;
      const w = cur.end - cur.start;
      move(clampView({ start: cur.start + Math.min(a, b) * w, end: cur.start + Math.max(a, b) * w }, bo));
    };
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", up);
  };
  const resizeName = (e: React.PointerEvent) => {
    e.preventDefault();
    const x0 = e.clientX;
    const onMove = (m: PointerEvent) => setNameWidth(Math.max(140, Math.min(620, nameWidth + m.clientX - x0)));
    const up = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", up);
    };
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", up);
  };

  // The line under the pointer and its time. It is moved directly, so the rows are not drawn again.
  const cursor = useRef<HTMLDivElement>(null);
  const label = useRef<HTMLSpanElement>(null);
  const onHover = (e: React.PointerEvent) => {
    const r = track.current?.getBoundingClientRect();
    if (!r || !cursor.current || !label.current) return;
    const inside = e.clientX >= r.left && e.clientX <= r.right;
    cursor.current.style.display = inside ? "block" : "none";
    if (!inside) return;
    const f = fraction(e.clientX);
    const t = v.start + f * (v.end - v.start);
    cursor.current.style.left = `${nameWidth + f * r.width}px`;
    label.current.textContent = `${formatClock(t, v.end - v.start < 20_000)} · +${formatDuration(t - bounds.start) ?? ""}`;
    label.current.style.transform = f > 0.8 ? "translateX(-100%)" : "";
  };

  /** Opens what hides a step, brings it into the picture and selects it. */
  const reveal = (n: TraceNode) => {
    const up: string[] = [];
    for (let p = n.span.parent_id ? byId.get(n.span.parent_id) : undefined; p && !up.includes(p.span.id); p = p.span.parent_id ? byId.get(p.span.parent_id) : undefined) up.push(p.span.id);
    const nextCollapsed = new Set([...collapsed].filter((id) => !up.includes(id)));
    const nextOpened = isStep(n) && up[0] ? new Set([...opened, up[0]]) : opened;
    const known = traceRows(trace, nextCollapsed, nextOpened, { hidden, state, agent });
    const free = known.some((r) => r.node === n);
    if (!free) { setState(undefined); setAgent(undefined); setHidden(new Set()); }
    setCollapsed(nextCollapsed);
    setOpened(nextOpened);
    const list = free ? known : traceRows(trace, nextCollapsed, nextOpened);
    const index = list.findIndex((r) => r.node === n);
    const t = isStep(n) ? n.start : n.end;
    if (t < v.start || t > v.end) {
      const w = v.end - v.start;
      move(clampView({ start: t - w / 2, end: t + w / 2 }, bounds));
    }
    select(n.span.id);
    setActive(index);
    setTimeout(() => virt.scrollToIndex(index, { align: "center" }), 0);
  };
  const nextProblem = () => {
    const at = bad.findIndex((n) => n.span.id === selected);
    const n = bad[(at + 1) % bad.length];
    if (n) reveal(n);
  };
  const toNow = () => {
    const w = Math.min(bounds.end - bounds.start, view ? v.end - v.start : FOLLOW);
    setView({ start: bounds.end - w, end: bounds.end });
    setFollow(live);
  };
  const zoom = (factor: number) => setView(zoomView(v, factor, follow ? 1 : 0.5, bounds));

  if (!trace.all.length) return <Empty icon={Play} title={tx("No spans yet")}>{emptyText}</Empty>;

  const onKey = (e: React.KeyboardEvent) => {
    if (e.metaKey || e.ctrlKey || e.altKey || (e.target as HTMLElement).closest("button")) return;
    const r = rows[active];
    const id = r?.node.span.id;
    const done = () => { e.preventDefault(); e.stopPropagation(); };
    if (e.shiftKey && (e.key === "ArrowLeft" || e.key === "ArrowRight")) { move(panView(v, e.key === "ArrowLeft" ? -0.2 : 0.2, bounds)); done(); }
    else if (e.key === "+" || e.key === "=") { zoom(0.5); done(); }
    else if (e.key === "-") { zoom(2); done(); }
    else if (e.key === "0") { move(null); done(); }
    else if (e.key === "ArrowRight" && id && r) { if (collapsed.has(id)) toggle(id); else if (r.steps.length && !opened.has(id)) toggleSteps(id); done(); }
    else if (e.key === "ArrowLeft" && id && r) { if (opened.has(id)) toggleSteps(id); else if (r.parts && !collapsed.has(id)) toggle(id); done(); }
  };

  const ticks = clockTicks(v, Math.max(2, Math.floor(trackWidth / 92)));
  const pct = (t: number) => ((t - v.start) / (v.end - v.start)) * 100;
  const zoomed = v.start > bounds.start || v.end < bounds.end;
  const atOnce = mostAtOnce(trace);
  const filtered = !!(hidden.size || state || agent);
  const side = longest || !!node;
  const names = Math.min(nameWidth, wide ? 620 : 190);

  return (
    <div ref={box} className="flex h-full min-h-0 flex-col bg-surface">
      <div className="flex min-h-9 shrink-0 flex-wrap items-center gap-x-2 gap-y-1 border-b px-3 py-1">
        <p className="mr-1 text-sm text-ink-3">
          <span className="tnum font-semibold text-ink">{formatDuration(bounds.end - bounds.start)}</span>
          {live && <> · {tx("still running")}</>}
          {agents.length > 0 && <> · <span title={tx("The most agents that worked at the same time")}>{atOnce > 1 ? tx("{0} agents, {1} at once", agents.length, atOnce) : tx("{0} agents", agents.length)}</span></>}
          {truncated && <span className="text-warn"> · {tx("older steps are not shown")}</span>}
        </p>
        <Select size="sm" clearable label={tx("State")} placeholder={tx("Any state")} value={state} onChange={(s) => setState(s as StateFilter | undefined)}
          options={[{ value: "running", label: tx("Running") }, { value: "waiting", label: tx("Needs you") }, { value: "problem", label: tx("Error") }]} />
        {withSteps.length > 0 && (
          <Menu>
            <MenuTrigger asChild><Button className="bg-surface font-normal">{tx("Kinds of step")}{hidden.size > 0 && <span className="font-medium">{STEP_FILTERS.length - hidden.size}/{STEP_FILTERS.length}</span>}</Button></MenuTrigger>
            <MenuContent>{STEP_FILTERS.map((k) => <MenuCheck key={k.value} checked={!hidden.has(k.value)} onSelect={(e) => e.preventDefault()} onCheckedChange={() => flip(setHidden)(k.value)}>{k.label}</MenuCheck>)}</MenuContent>
          </Menu>
        )}
        {agents.length > 1 && <Select size="sm" clearable className="max-w-44" label={tx("Agent")} placeholder={tx("All agents")} value={agent} onChange={setAgent} options={agents.map((n) => ({ value: n.span.id, label: n.span.name }))} />}
        {filtered && <Button variant="ghost" onClick={() => { setHidden(new Set()); setState(undefined); setAgent(undefined); }}><X />{tx("Clear")}</Button>}
        <div className="ml-auto flex items-center gap-1">
          {refused > 0 && <span className="tnum mr-1 text-sm text-ink-3" title={tx("Somebody or a rule said no. That is not an error, so it is counted apart.")}>{tx("{0} refused", refused)}</span>}
          {bad.length > 0 && <Button size="sm" title={tx("Failed steps and agents of this whole timeline")} onClick={nextProblem}><CircleX className="text-err" />{tx("Next error")}<span className="tnum text-ink-3">{bad.length}</span></Button>}
          {live && <Button size="sm" aria-pressed={follow} className={cn(follow && "border-run text-run")} onClick={() => (follow ? setFollow(false) : toNow())}>{follow ? <Radio /> : <ArrowRightToLine />}{follow ? tx("Following") : tx("Follow live")}</Button>}
          {withSteps.length > 0 && (
            <Tip content={opened.size ? tx("Hide the steps") : tx("Show every step")}>
              <Button variant="ghost" size="iconSm" aria-label={opened.size ? tx("Hide the steps") : tx("Show every step")} onClick={() => setOpened(opened.size ? new Set() : new Set(withSteps))}>{opened.size ? <ChevronsDownUp /> : <ChevronsUpDown />}</Button>
            </Tip>
          )}
          <Tip content={tx("Longest steps")}><Button variant="ghost" size="iconSm" aria-label={tx("Longest steps")} aria-pressed={longest} onClick={() => { setSelected(null); setLongest(!longest); }}><ChartNoAxesColumn /></Button></Tip>
          <Tip content={tx("Zoom out")}><Button variant="ghost" size="iconSm" aria-label={tx("Zoom out")} disabled={!zoomed} onClick={() => zoom(2)}><ZoomOut /></Button></Tip>
          <Tip content={tx("Zoom in\nDrag across the rows, or Ctrl/⌘ + wheel. Shift + wheel moves.")}><Button variant="ghost" size="iconSm" aria-label={tx("Zoom in")} onClick={() => zoom(0.5)}><ZoomIn /></Button></Tip>
          <Tip content={tx("Show the whole time")}><Button size="sm" disabled={!zoomed} onClick={() => move(null)}><Scan />{tx("Fit")}</Button></Tip>
        </div>
      </div>
      <PanelGroup key={wide ? "h" : "v"} direction={wide ? "horizontal" : "vertical"} autoSaveId={`amc.trace.${wide ? "h" : "v"}`} className="min-h-0 flex-1">
        <Panel id="rows" order={1} minSize={35} className="flex min-w-0 flex-col">
          <div className="flex shrink-0 border-b">
            <div style={{ width: names }} className="flex shrink-0 items-end px-3 pb-1 text-xs text-ink-3">{tx("Who and what")}</div>
            <div className="relative min-w-0 flex-1 border-l">
              <Minimap nodes={trace.all} bounds={bounds} view={v} onChange={move} />
              <div className="relative h-5.5 overflow-hidden" aria-label={tx("Time of day")}>
                {ticks.at.map((t, i) => <time key={t} dateTime={new Date(t).toISOString()} title={formatDateTime(new Date(t).toISOString()) ?? ""} className="tnum absolute inset-y-0 border-l border-line-strong pt-0.5 pl-1 text-xs whitespace-nowrap text-ink-2" style={{ left: `${pct(t)}%` }}>{tickText(t, ticks.step, ticks.at[i - 1])}</time>)}
              </div>
            </div>
          </div>
          <div className="relative flex min-h-0 flex-1 flex-col" onPointerMove={onHover} onPointerLeave={() => { if (cursor.current) cursor.current.style.display = "none"; }}>
            <div ref={scroll} role="tree" tabIndex={0} aria-label={tx("Timeline")} onKeyDown={onKey} className="relative min-h-0 flex-1 overflow-x-hidden overflow-y-auto -outline-offset-2">
              <div className="relative" style={{ height: virt.getTotalSize() }}>
                <div className="pointer-events-none absolute inset-y-0 right-0" style={{ left: names }} ref={track}>
                  {ticks.at.map((t) => <span key={t} className="absolute inset-y-0 border-l border-line" style={{ left: `${pct(t)}%` }} />)}
                  {live && v.end >= bounds.end && <span className="absolute inset-y-0 right-0 border-r-2 border-run/60" />}
                </div>
                {virt.getVirtualItems().map((item) => {
                  const row = rows[item.index];
                  if (!row) return null;
                  const { node: n } = row;
                  const { span } = n;
                  const Kind = kindOf(span.kind).icon;
                  const folded = collapsed.has(span.id);
                  const open = opened.has(span.id);
                  const step = isStep(n);
                  const text = span.kind === "command" ? tx("Run a command") : step && span.detail && !span.name.includes(span.detail) ? `${span.name} ${lastPart(span.detail)}` : span.name;
                  return (
                    <div
                      key={span.id}
                      role="treeitem"
                      aria-level={row.depth + 1}
                      aria-selected={span.id === selected}
                      aria-expanded={row.parts ? !folded : row.steps.length ? open : undefined}
                      data-active={item.index === active || undefined}
                      onClick={() => { setActive(item.index); select(span.id); }}
                      className="absolute inset-x-0 flex cursor-pointer items-stretch hover:bg-hover/60 aria-selected:bg-selected data-active:shadow-[inset_2px_0_0_var(--accent)]"
                      style={{ height: ROW, transform: `translateY(${item.start}px)` }}
                    >
                      <div style={{ width: names, paddingLeft: 8 + Math.min(row.depth, 12) * (wide ? 14 : 8) }} className="flex shrink-0 items-center gap-1.5 overflow-hidden pr-2">
                        {row.parts ? (
                          <button type="button" aria-label={folded ? tx("Expand") : tx("Collapse")} onClick={(e) => { e.stopPropagation(); toggle(span.id); }} className="shrink-0 rounded-sm text-ink-3 hover:text-ink">
                            <ChevronRight className={cn("size-3.5 transition-transform", !folded && "rotate-90")} />
                          </button>
                        ) : <span className="w-3.5 shrink-0" />}
                        {statusMeta(span.status).tone === "err" || n.open ? <StatusIcon status={span.status} /> : <Kind className="size-3.5 shrink-0 text-ink-3" aria-label={kindOf(span.kind).label} />}
                        <span title={text} className={cn("truncate", !step && "font-medium", step && "text-ink-2")}>{text}</span>
                        {row.steps.length > 0 && (
                          <button type="button" aria-expanded={open} aria-label={open ? tx("Hide the {0} steps of {1}", row.steps.length, span.name) : tx("Show the {0} steps of {1}", row.steps.length, span.name)}
                            onClick={(e) => { e.stopPropagation(); toggleSteps(span.id); }} className={cn("tnum ml-auto shrink-0 rounded-sm border px-1 text-2xs whitespace-nowrap hover:border-line-strong hover:text-ink", open ? "bg-hover text-ink" : "text-ink-3")}>
                            {wide ? tx("{0} steps", row.steps.length) : row.steps.length}
                          </button>
                        )}
                      </div>
                      <div className="relative min-w-0 flex-1 touch-none overflow-hidden" onPointerDown={startDrag}>
                        <Bar row={row} view={v} width={trackWidth} selected={span.id === selected} />
                      </div>
                    </div>
                  );
                })}
                {drag && (
                  <div className="pointer-events-none absolute inset-y-0 right-0" style={{ left: names }}>
                    <div className="absolute inset-y-0 border-x border-accent bg-accent/12" style={{ left: `${drag.a * 100}%`, width: `${(drag.b - drag.a) * 100}%` }} />
                  </div>
                )}
              </div>
              {!rows.length && <Empty className="py-8" title={tx("Nothing matches the filter")} />}
            </div>
            <div ref={cursor} aria-hidden className="pointer-events-none absolute inset-y-0 z-5 hidden border-l border-ink-3/70">
              <span ref={label} className="tnum absolute bottom-1 left-0 rounded-sm bg-raised px-1 text-2xs whitespace-nowrap text-ink-2 shadow-pop" />
            </div>
            <div role="separator" aria-orientation="vertical" aria-label={tx("Resize names")} onPointerDown={resizeName} className="absolute inset-y-0 w-2 -translate-x-1 cursor-col-resize" style={{ left: names }}>
              <div className="mx-auto h-full w-px bg-line" />
            </div>
          </div>
          <div className="shrink-0 border-t px-3 py-1.5"><Legend /></div>
        </Panel>
        {side && <ResizeHandle className={cn(!wide && "h-px w-full")} />}
        {side && (
          <Panel id="side" order={2} defaultSize={wide ? 28 : 42} minSize={18} className="min-w-0">
            <aside aria-label={tx("Details")} className="relative h-full overflow-y-auto p-3">
              <Button variant="ghost" size="iconSm" className="float-right -mt-1 -mr-1" aria-label={tx("Close")} onClick={() => { setSelected(null); setLongest(false); }}><X /></Button>
              {node ? <SpanDetail n={node} parent={node.span.parent_id ? byId.get(node.span.parent_id) : undefined} trace={bounds} onZoom={() => move(clampView({ start: node.start - (node.end - node.start) * 0.1, end: node.end + (node.end - node.start) * 0.1 }, bounds))}>{renderDetail?.(node.span)}</SpanDetail>
                : <Longest items={bottlenecks(trace)} total={bounds.end - bounds.start} onPick={(id) => { const n = byId.get(id); if (n) reveal(n); }} />}
            </aside>
          </Panel>
        )}
      </PanelGroup>
    </div>
  );
}
