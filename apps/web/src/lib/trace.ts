import type { Span } from "@/api/types";
import { ms } from "./format";
import { tr } from "./i18n";
import { statusMeta } from "./status";

/** A span of the API, or one built from a task. `kind` is open so that both fit. */
export type TraceSpan = Omit<Span, "kind"> & { kind: string };
export type TraceNode = {
  span: TraceSpan;
  start: number;
  /** For an open span this is "now". */
  end: number;
  open: boolean;
  depth: number;
  children: TraceNode[];
  /** Time not covered by any child. This is what the span itself spent. */
  self: number;
};
export type Trace = { roots: TraceNode[]; all: TraceNode[]; start: number; end: number };
export type View = { start: number; end: number };

/** The server names runs, and agents without a name, in English. */
const named = (s: TraceSpan): TraceSpan => (s.kind === "execution" || s.kind === "agent" ? { ...s, name: tr(s.name) } : s);

/**
 * Builds the tree. A parent that is missing from the list makes the span a root, and a cycle is cut,
 * so every span is shown exactly once.
 */
export function buildTrace(spans: readonly TraceSpan[], now: number): Trace {
  const nodes = new Map<string, TraceNode>();
  for (const span of spans) {
    const start = ms(span.started_at);
    if (start === null || nodes.has(span.id)) continue;
    const ended = ms(span.ended_at);
    nodes.set(span.id, { span: named(span), start, end: Math.max(start, ended ?? now), open: ended === null, depth: 0, children: [], self: 0 });
  }
  const roots: TraceNode[] = [];
  const reachesItself = (n: TraceNode) => {
    const seen = new Set<string>();
    let p = n.span.parent_id;
    while (p && !seen.has(p)) {
      if (p === n.span.id) return true;
      seen.add(p);
      p = nodes.get(p)?.span.parent_id ?? null;
    }
    return false;
  };
  for (const n of nodes.values()) {
    const parent = n.span.parent_id ? nodes.get(n.span.parent_id) : undefined;
    if (!parent || reachesItself(n)) roots.push(n);
    else parent.children.push(n);
  }
  const all: TraceNode[] = [];
  const byStart = (a: TraceNode, b: TraceNode) => a.start - b.start || b.end - a.end;
  const stack: { n: TraceNode; depth: number }[] = roots.sort(byStart).map((n) => ({ n, depth: 0 })).reverse();
  while (stack.length) {
    const top = stack.pop();
    if (!top) break;
    top.n.depth = top.depth;
    top.n.children.sort(byStart);
    top.n.self = selfTime(top.n);
    all.push(top.n);
    for (let i = top.n.children.length - 1; i >= 0; i--) {
      const c = top.n.children[i];
      if (c) stack.push({ n: c, depth: top.depth + 1 });
    }
  }
  let start = Infinity;
  let end = -Infinity;
  for (const n of all) {
    start = Math.min(start, n.start);
    end = Math.max(end, n.end);
  }
  if (!all.length) return { roots, all, start: 0, end: 1 };
  return { roots, all, start, end: Math.max(end, start + 1) };
}

/** Duration minus the union of the children, clipped to the span. Children must be sorted by start. */
export function selfTime(n: Pick<TraceNode, "start" | "end" | "children">): number {
  let covered = 0;
  let cursor = n.start;
  for (const c of n.children) {
    const a = Math.max(c.start, cursor);
    const b = Math.min(c.end, n.end);
    if (b > a) {
      covered += b - a;
      cursor = b;
    }
  }
  return Math.max(0, n.end - n.start - covered);
}

/** Rows in display order, without the descendants of collapsed spans. */
export function visibleRows(trace: Trace, collapsed: ReadonlySet<string>): TraceNode[] {
  if (!collapsed.size) return trace.all;
  const out: TraceNode[] = [];
  let hideBelow = Infinity;
  for (const n of trace.all) {
    if (n.depth > hideBelow) continue;
    hideBelow = collapsed.has(n.span.id) ? n.depth : Infinity;
    out.push(n);
  }
  return out;
}

/** Single steps of an agent. They are drawn as one strip on the row of the agent until somebody opens them. */
const STEP_KINDS = new Set(["tool", "command", "approval", "idle"]);
export const isStep = (n: TraceNode) => STEP_KINDS.has(n.span.kind);
export const isProblem = (n: TraceNode) => n.span.kind !== "approval" && statusMeta(n.span.status).tone === "err";
/** An answer of the person is missing. */
export const isWaiting = (n: TraceNode) => n.span.kind === "approval" ? n.open : /^WAITING_FOR_(USER|APPROVAL)$/.test(n.span.status);

export type StateFilter = "running" | "waiting" | "problem";
export type TraceFilter = { hidden?: ReadonlySet<string>; state?: StateFilter; agent?: string };
export type TraceRow = { node: TraceNode; depth: number; steps: TraceNode[]; /** Runs, sessions and agents below it. */ parts: number };

const STATE: Record<StateFilter, (n: TraceNode) => boolean> = { running: (n) => n.open && !isWaiting(n) && statusMeta(n.span.status).tone === "run", waiting: isWaiting, problem: isProblem };

/**
 * Rows in display order. The steps of a span become rows of their own only when it is in `opened`.
 * A filter keeps what matches and everything above it.
 */
export function traceRows(trace: Trace, collapsed: ReadonlySet<string>, opened: ReadonlySet<string>, f: TraceFilter = {}): TraceRow[] {
  const match = f.state ? STATE[f.state] : null;
  const out: TraceRow[] = [];
  const walk = (n: TraceNode, depth: number, inside: boolean): boolean => {
    const here = inside || n.span.id === f.agent;
    const steps = n.children.filter((c) => isStep(c) && !f.hidden?.has(c.span.kind) && (!match || match(c)));
    const parts = n.children.filter((c) => !isStep(c));
    const at = out.length;
    out.push({ node: n, depth, steps, parts: parts.length });
    if (opened.has(n.span.id)) for (const s of steps) out.push({ node: s, depth: depth + 1, steps: [], parts: 0 });
    let kept = here && (!match || match(n) || steps.length > 0);
    const folded = collapsed.has(n.span.id);
    const from = out.length;
    for (const c of parts) kept = walk(c, depth + 1, here) || kept;
    if (folded) out.length = from;
    if (!kept) out.length = at;
    return kept;
  };
  for (const r of trace.roots) walk(r, 0, !f.agent);
  return out;
}

export type Strip = { left: number; width: number; tone: "step" | "error" | "wait" | "idle"; level: 1 | 2 | 3 };
/** Many steps as few blocks: where work was observed, how dense it was, and where it failed or waited. */
export function density(steps: readonly TraceNode[], v: View, buckets: number): Strip[] {
  const n = Math.max(1, Math.floor(buckets));
  const w = (v.end - v.start) / n;
  const cover = new Float64Array(n);
  const mark = new Uint8Array(n); // 1 idle, 2 step, 3 waiting, 4 error; the highest one wins
  for (const s of steps) {
    if (s.end < v.start || s.start > v.end) continue;
    const m = isProblem(s) ? 4 : s.span.kind === "approval" ? 3 : s.span.kind === "idle" ? 1 : 2;
    const a = Math.max(0, Math.min(n - 1, Math.floor((s.start - v.start) / w)));
    const b = Math.max(a, Math.min(n - 1, Math.ceil((s.end - v.start) / w) - 1));
    for (let i = a; i <= b; i++) {
      const from = v.start + i * w;
      cover[i] = (cover[i] ?? 0) + Math.max(0, Math.min(s.end, from + w) - Math.max(s.start, from));
      mark[i] = Math.max(mark[i] ?? 0, m);
    }
  }
  const out: Strip[] = [];
  const TONE = ["step", "idle", "step", "wait", "error"] as const;
  for (let i = 0; i < n; i++) {
    const m = mark[i] ?? 0;
    if (!m) continue;
    const share = (cover[i] ?? 0) / w;
    const level = m !== 2 || share > 0.66 ? 3 : share > 0.25 ? 2 : 1;
    const last = out.at(-1);
    const left = (i / n) * 100;
    if (last && last.tone === TONE[m] && last.level === level && Math.abs(last.left + last.width - left) < 1e-6) last.width = ((i + 1) / n) * 100 - last.left;
    else out.push({ left, width: 100 / n, tone: TONE[m] ?? "step", level });
  }
  return out;
}

/** Problems in the order in which they happened. A failed agent stands behind the step that failed in it. */
export const problems = (trace: Trace) => trace.all.filter(isProblem).sort((a, b) => (isStep(a) ? a.start : a.end) - (isStep(b) ? b.start : b.end));

/** The most agents that were open at the same moment. */
export function mostAtOnce(trace: Trace): number {
  const edges = trace.all.filter((n) => n.span.kind === "agent").flatMap((n) => [{ t: n.start, d: 1 }, { t: n.end, d: -1 }]).sort((a, b) => a.t - b.t || a.d - b.d);
  let now = 0;
  let most = 0;
  for (const e of edges) most = Math.max(most, (now += e.d));
  return most;
}

const MIN_VIEW = 5; // ms

/** Keeps the view inside the trace and never narrower than a few milliseconds. */
export function clampView(v: View, bounds: View): View {
  const full = bounds.end - bounds.start;
  const width = Math.min(full, Math.max(Math.min(MIN_VIEW, full), v.end - v.start));
  const start = Math.min(Math.max(v.start, bounds.start), bounds.end - width);
  return { start, end: start + width };
}
/** factor < 1 zooms in. The instant at `anchor` (0..1 of the view) stays where it is. */
export function zoomView(v: View, factor: number, anchor: number, bounds: View): View {
  const at = v.start + (v.end - v.start) * anchor;
  const width = (v.end - v.start) * factor;
  return clampView({ start: at - width * anchor, end: at + width * (1 - anchor) }, bounds);
}
export function panView(v: View, fraction: number, bounds: View): View {
  const d = (v.end - v.start) * fraction;
  return clampView({ start: v.start + d, end: v.end + d }, bounds);
}

/** Position in percent of the view, clipped to it. Null when the span is outside. */
export function placeSpan(n: Pick<TraceNode, "start" | "end">, v: View): { left: number; width: number; cutLeft: boolean; cutRight: boolean } | null {
  if (n.end < v.start || n.start > v.end) return null;
  const w = v.end - v.start;
  const a = Math.max(n.start, v.start);
  const b = Math.min(n.end, v.end);
  return { left: ((a - v.start) / w) * 100, width: ((b - a) / w) * 100, cutLeft: n.start < v.start, cutRight: n.end > v.end };
}

const STEPS = [1, 2, 5, 10, 20, 50, 100, 200, 500, 1e3, 2e3, 5e3, 1e4, 15e3, 3e4, 6e4, 12e4, 3e5, 6e5, 9e5, 18e5, 36e5, 72e5, 108e5, 216e5, 432e5, 864e5, 1728e5, 6048e5];
/** Round offsets from the start of the trace, at most `max` of them. */
export function ticks(v: View, origin: number, max = 8): number[] {
  const span = v.end - v.start;
  const step = STEPS.find((s) => span / s <= max) ?? Math.ceil(span / max / 864e5) * 864e5;
  const out: number[] = [];
  for (let t = Math.ceil((v.start - origin) / step) * step; origin + t <= v.end; t += step) out.push(t);
  return out;
}

/** Round times of the clock, at most `max` of them, with the distance between two. */
export function clockTicks(v: View, max = 8): { step: number; at: number[] } {
  const span = v.end - v.start;
  const step = STEPS.find((s) => span / s <= max) ?? Math.ceil(span / max / 864e5) * 864e5;
  const zone = new Date(v.start).getTimezoneOffset() * 6e4;
  const at: number[] = [];
  for (let t = Math.ceil((v.start - zone) / step) * step + zone; t <= v.end; t += step) at.push(t);
  return { step, at };
}

/** The spans that took the most time themselves. Containers with busy children fall to the bottom by construction. */
export function bottlenecks(trace: Trace, n = 8): TraceNode[] {
  return trace.all.filter((x) => x.self > 0 && x.span.kind !== "session").sort((a, b) => b.self - a.self).slice(0, n);
}
