import { Bot, Hourglass, ListChecks, type LucideIcon, Moon, Play, ShieldQuestionMark, SquareTerminal, Terminal, Wrench, ZoomIn } from "lucide-react";
import { useMemo, useRef, type ReactNode } from "react";
import { Link } from "react-router";
import { KV } from "@/components/layout";
import { Status } from "@/components/status";
import { Button } from "@/components/ui/button";
import { CallById } from "@/features/monitor/calls";
import { cn } from "@/lib/cn";
import { formatClock, formatDateTime, formatDuration, formatPercent } from "@/lib/format";
import { tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { statusMeta, TONE_VAR } from "@/lib/status";
import { clampView, density, isStep, placeSpan, type Strip, type TraceNode, type TraceRow, type TraceSpan, type View } from "@/lib/trace";

const KINDS: Record<string, { label: string; icon: LucideIcon }> = {
  session: { label: tx("Session"), icon: SquareTerminal },
  execution: { label: tx("Attempt"), icon: Play },
  agent: { label: tx("Agent"), icon: Bot },
  tool: { label: tx("Tool call"), icon: Wrench },
  command: { label: tx("Command"), icon: Terminal },
  approval: { label: tx("Waiting for approval"), icon: ShieldQuestionMark },
  idle: { label: tx("Idle"), icon: Moon },
  task: { label: tx("Task"), icon: ListChecks },
};
export const kindOf = (k: string) => KINDS[k] ?? { label: k, icon: Wrench };
export const STEP_FILTERS = ["tool", "command", "approval", "idle"].map((value) => ({ value, label: kindOf(value).label }));

/** Colour is state: failures, waiting and running stand out, finished work stays neutral. */
export function barColor(s: TraceSpan): string {
  if (s.kind === "approval") return "var(--warn)";
  const tone = statusMeta(s.status).tone;
  return tone === "ok" || tone === "idle" || tone === "muted" ? "var(--ink-3)" : TONE_VAR[tone];
}
const mix = (color: string, percent: number) => `color-mix(in oklab, ${color} ${percent}%, transparent)`;
const OPACITY = { 1: 0.45, 2: 0.7, 3: 1 } as const;
const HATCH = (color: string) => `repeating-linear-gradient(135deg, ${mix(color, 55)} 0 2px, transparent 2px 5px)`;

/** One path per colour keeps hundreds of steps cheap. */
function StripPaths({ blocks, live }: { blocks: Strip[]; live: boolean }) {
  const paths = new Map<string, { d: string; fill: string; opacity: number }>();
  for (const b of blocks) {
    const fill = b.tone === "error" ? "var(--err)" : b.tone === "wait" ? "var(--warn)" : b.tone === "idle" ? "var(--ink-3)" : live ? "var(--run)" : "var(--ink-3)";
    const key = `${b.tone}${b.level}`;
    const p = paths.get(key) ?? { d: "", fill, opacity: b.tone === "idle" ? 0.3 : OPACITY[b.level] };
    p.d += `M${b.left.toFixed(3)} 0h${b.width.toFixed(3)}v10h${(-b.width).toFixed(3)}z`;
    paths.set(key, p);
  }
  return (
    <svg viewBox="0 0 100 10" preserveAspectRatio="none" className="absolute inset-x-0 top-[9px] h-2.5 w-full" aria-hidden>
      {[...paths].map(([k, p]) => <path key={k} d={p.d} fill={p.fill} opacity={p.opacity} />)}
    </svg>
  );
}

/**
 * The pale band is the time in which a span was open. Only the blocks in it are steps that somebody
 * observed: between them nothing is known, so nothing is drawn as work.
 */
export function Bar({ row, view, width, selected }: { row: TraceRow; view: View; width: number; selected: boolean }) {
  const { node: n, steps } = row;
  const step = isStep(n);
  const blocks = useMemo(() => (steps.length ? density(steps, view, width / 3) : []), [steps, view, width]);
  const p = placeSpan(n, view);
  if (!p) return <Outside n={n} view={view} />;
  const color = barColor(n.span);
  const text = formatDuration(n.end - n.start);
  const right = p.left + p.width;
  const guess = n.span.estimated_end && !n.open;
  // A span that is idle now has been so since its last step; when exactly is not known better.
  const last = Math.max(n.start, ...n.children.map((c) => c.end));
  const rest = n.open && n.span.status === "IDLE" && last < n.end ? placeSpan({ start: last, end: n.end }, view) : null;
  const solid = step || n.span.kind === "task";
  return (
    <>
      <span
        className={cn("absolute min-w-0.5", step ? "top-[9px] h-2.5" : "top-1.5 h-4", !p.cutLeft && "rounded-l-sm", !p.cutRight && !n.open && "rounded-r-sm", n.open && !p.cutRight && "border-r-2", selected && "outline-1 outline-offset-1 outline-accent")}
        style={{
          left: `${p.left}%`, width: `${p.width}%`, borderColor: color,
          backgroundColor: n.span.kind === "idle" ? mix(color, 30) : solid && !guess ? color : guess ? undefined : mix(color, 20),
          backgroundImage: guess || n.span.kind === "approval" ? HATCH(color) : undefined,
        }}
      />
      {rest && <span className="absolute top-3.5 border-t-2 border-dotted border-ink-3" style={{ left: `${rest.left}%`, width: `${rest.width}%` }} />}
      {blocks.length > 0 && <StripPaths blocks={blocks} live={n.open && n.span.status !== "IDLE"} />}
      <span className="tnum pointer-events-none absolute top-1.5 rounded-sm bg-surface/80 px-0.5 text-2xs whitespace-nowrap text-ink-3" style={right < 86 ? { left: `calc(${right}% + 5px)` } : { right: `calc(${100 - p.left}% + 5px)`, display: p.left < 12 ? "none" : undefined }}>
        {n.open ? tx("{0}, open", text) : n.span.estimated_end ? `~${text}` : text}
      </span>
    </>
  );
}
/** Says on which side a span lies that the zoom does not show. */
function Outside({ n, view }: { n: TraceNode; view: View }) {
  return n.end < view.start ? <span aria-hidden className="absolute left-1 text-xs leading-7 text-ink-3">‹</span> : <span aria-hidden className="absolute right-1 text-xs leading-7 text-ink-3">›</span>;
}

const Swatch = ({ style, className }: { style?: React.CSSProperties; className?: string }) => <span aria-hidden className={cn("inline-block h-2.5 w-4 rounded-sm", className)} style={style} />;
export function Legend() {
  const items: [ReactNode, string][] = [
    [<Swatch key="1" style={{ background: "var(--run)" }} />, tx("Step observed")],
    [<Swatch key="2" style={{ background: mix("var(--run)", 20) }} />, tx("Open, no step seen")],
    [<Swatch key="3" style={{ backgroundImage: HATCH("var(--warn)"), outline: "1px solid var(--warn)" }} />, tx("Needs you")],
    [<Swatch key="4" className="h-0 rounded-none border-t-2 border-dotted border-ink-3" />, tx("Idle")],
    [<Swatch key="5" style={{ background: "var(--err)" }} />, tx("Error")],
    [<Swatch key="6" style={{ backgroundImage: HATCH("var(--ink-3)") }} />, tx("End not observed")],
  ];
  return <ul aria-label={tx("Legend")} className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-ink-3">{items.map(([icon, text]) => <li key={text} className="flex items-center gap-1.5">{icon}{text}</li>)}</ul>;
}

export function Minimap({ nodes, bounds, view, onChange }: { nodes: TraceNode[]; bounds: View; view: View; onChange: (v: View | null) => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const w = bounds.end - bounds.start;
  const H = 26;
  // One path per colour keeps thousands of spans cheap.
  const paths = useMemo(() => {
    const depth = Math.max(1, ...nodes.map((n) => n.depth + 1));
    const h = Math.max(1.5, (H - 4) / Math.min(depth, 12));
    const by = new Map<string, string>();
    for (const n of nodes) {
      const c = barColor(n.span);
      const x = ((n.start - bounds.start) / w) * 1000;
      const width = Math.max(1, ((n.end - n.start) / w) * 1000);
      const y = 2 + Math.min(n.depth, 11) * h;
      by.set(c, `${by.get(c) ?? ""}M${x.toFixed(1)} ${y.toFixed(1)}h${width.toFixed(1)}v${(h - 0.6).toFixed(1)}h${(-width).toFixed(1)}z`);
    }
    return [...by];
  }, [nodes, bounds, w]);
  const start = (e: React.PointerEvent) => {
    const r = ref.current?.getBoundingClientRect();
    if (!r?.width) return;
    const f = (x: number) => Math.min(1, Math.max(0, (x - r.left) / r.width));
    const a = f(e.clientX);
    const move = (m: PointerEvent) => {
      const b = f(m.clientX);
      if (Math.abs(b - a) > 0.004) onChange(clampView({ start: bounds.start + Math.min(a, b) * w, end: bounds.start + Math.max(a, b) * w }, bounds));
    };
    const up = () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
  };
  const l = ((view.start - bounds.start) / w) * 100;
  const r = ((bounds.end - view.end) / w) * 100;
  return (
    <div ref={ref} onPointerDown={start} onDoubleClick={() => onChange(null)} title={tx("Drag to choose a time range. Double-click to show everything.")} className="relative cursor-crosshair touch-none border-b bg-bg" style={{ height: H }}>
      <svg viewBox={`0 0 1000 ${H}`} preserveAspectRatio="none" className="absolute inset-0 size-full" aria-hidden>
        {paths.map(([c, d]) => <path key={c} d={d} fill={c} opacity={c === "var(--ink-3)" ? 0.45 : 0.9} />)}
      </svg>
      <div className="absolute inset-y-0 left-0 bg-bg/75" style={{ width: `${l}%` }} />
      <div className="absolute inset-y-0 right-0 bg-bg/75" style={{ width: `${r}%` }} />
      {(l > 0 || r > 0) && <div className="absolute inset-y-0 border-x-2 border-accent" style={{ left: `${l}%`, right: `${r}%` }} />}
    </div>
  );
}

export function SpanDetail({ n, parent, trace, onZoom, children }: { n: TraceNode; parent?: TraceNode; trace: View; onZoom: () => void; children?: ReactNode }) {
  const to = useTo();
  const s = n.span;
  const call = (s.kind === "tool" || s.kind === "command") && s.ref_id && parent?.span.ref_id ? { id: s.ref_id, scope: { agent_id: parent.span.ref_id } } : null;
  const steps = n.children.filter(isStep).length;
  const waited = n.children.filter((c) => c.span.kind === "approval").reduce((sum, c) => sum + c.end - c.start, 0);
  return (
    <div className="space-y-3">
      <div>
        <p className={cn("font-semibold [overflow-wrap:anywhere]", s.kind === "command" && "mono font-normal")}>{s.kind === "command" && s.detail ? tx("Run a command") : s.name}</p>
        {s.detail && s.detail !== s.name && !call && <p className={cn("mt-1 [overflow-wrap:anywhere] text-ink-2", s.kind !== "agent" && "mono")}>{s.detail}</p>}
      </div>
      <KV items={[
        // The details of a call, below, say these two themselves.
        ...(call ? [] : [[tx("Kind"), kindOf(s.kind).label], [tx("Status"), <Status key="s" status={s.status} />]] as [ReactNode, ReactNode][]),
        [tx("Start"), <span key="a" className="tnum" title={formatDateTime(s.started_at) ?? ""}>{formatClock(n.start, true)}</span>],
        [tx("End"), n.open ? tx("Still open") : <span key="e" className="tnum">{s.estimated_end && "~"}{formatClock(n.end, true)}</span>],
        [tx("Duration"), <span key="d" className="tnum">{formatDuration(n.end - n.start)} <span className="text-ink-3">({formatPercent((n.end - n.start) / (trace.end - trace.start))})</span></span>],
        ...(n.children.length ? [[tx("No step seen"), <span key="o" className="tnum" title={tx("Time in which none of its steps or sub-agents was open. The agent may have been thinking, or nothing was observed.")}>{formatDuration(n.self)}</span>] as [ReactNode, ReactNode]] : []),
        ...(waited > 0 ? [[tx("Waited for you"), <span key="w" className="tnum inline-flex items-center gap-1 text-warn"><Hourglass className="size-3" />{formatDuration(waited)}</span>] as [ReactNode, ReactNode]] : []),
        ...(steps ? [[tx("Steps"), <span key="n" className="tnum">{steps}</span>] as [ReactNode, ReactNode]] : []),
      ]} />
      {s.estimated_end && <p className="text-xs text-ink-3">{tx("The end was not observed. The time of the last activity is used.")}</p>}
      <div className="flex flex-wrap gap-2">
        <Button size="sm" onClick={onZoom}><ZoomIn />{tx("Zoom to span")}</Button>
        {s.kind === "agent" && s.ref_id && <Button asChild size="sm"><Link to={to("/agents", { agent: s.ref_id })}><Bot />{tx("Open in the monitor")}</Link></Button>}
        {s.kind === "session" && s.ref_id && <Button asChild size="sm"><Link to={to(`/sessions/${s.ref_id}`)}><SquareTerminal />{tx("Open session")}</Link></Button>}
      </div>
      {children}
      {call && <div className="-mx-3 border-t"><CallById {...call} /></div>}
    </div>
  );
}

export function Longest({ items, total, onPick }: { items: TraceNode[]; total: number; onPick: (id: string) => void }) {
  const max = items[0]?.self ?? 1;
  return (
    <div>
      <h3 className="font-semibold">{tx("Longest")}</h3>
      <p className="mb-2 text-xs text-ink-3">{tx("Spans by their own time: duration without the time covered by children.")}</p>
      <ol className="-mx-1.5 space-y-0.5">
        {items.map((n) => (
          <li key={n.span.id}>
            <button type="button" onClick={() => onPick(n.span.id)} className="w-full rounded-md px-1.5 py-1 text-left hover:bg-hover">
              <span className="flex items-baseline gap-2">
                <span className={cn("min-w-0 flex-1 [overflow-wrap:anywhere]", n.span.kind === "command" && "mono line-clamp-3")} title={n.span.name}>{n.span.name}</span>
                <span className="tnum text-sm">{formatDuration(n.self)}</span>
              </span>
              <span className="mt-1 flex items-center gap-2">
                <span className="h-1 flex-1 rounded-full bg-line"><span className="block h-full rounded-full" style={{ width: `${(n.self / max) * 100}%`, background: barColor(n.span) }} /></span>
                <span className="tnum text-right text-2xs text-ink-3">{kindOf(n.span.kind).label} · {formatPercent(n.self / total)}</span>
              </span>
            </button>
          </li>
        ))}
      </ol>
    </div>
  );
}
