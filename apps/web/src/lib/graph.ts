import dagre from "@dagrejs/dagre";
import type { Agent, Graph, Session, Task, TaskDependency } from "@/api/types";
import { isLive } from "./status";

export type GNode =
  | { id: string; kind: "session"; session: Session }
  | { id: string; kind: "agent"; agent: Agent; parentState: "known" | "unknown" | "not_loaded" }
  | { id: string; kind: "task"; task: Task }
  /** Finished agents of one parent, counted instead of drawn. */
  | { id: string; kind: "done"; of: string; agents: Agent[] };
export type GEdge = { id: string; from: string; to: string; kind: "spawn" | "unknown" | "task" };
export type Forest = { nodes: Map<string, GNode>; children: Map<string, string[]>; parent: Map<string, string>; roots: string[]; taskEdges: GEdge[] };

/**
 * Sessions are roots. An agent hangs under its parent; if the provider has not reported the parent,
 * or the parent is not part of this answer, it hangs under the session and says so.
 */
export function buildForest(g: Graph, withTasks = true): Forest {
  const nodes = new Map<string, GNode>();
  const children = new Map<string, string[]>();
  const parent = new Map<string, string>();
  const agents = new Map(g.agents.map((a) => [a.id, a]));
  for (const session of g.sessions) nodes.set(session.id, { id: session.id, kind: "session", session });

  const cyclic = (a: Agent) => {
    const seen = new Set<string>([a.id]);
    let p = a.parent_agent_id;
    while (p) {
      if (seen.has(p)) return true;
      seen.add(p);
      p = agents.get(p)?.parent_agent_id ?? null;
    }
    return false;
  };
  const attach = (id: string, to: string) => {
    parent.set(id, to);
    const list = children.get(to);
    if (list) list.push(id);
    else children.set(to, [id]);
  };
  const byTime = [...g.agents].sort((a, b) => (a.started_at ?? "").localeCompare(b.started_at ?? "") || a.id.localeCompare(b.id));
  for (const a of byTime) {
    const hasParent = !!a.parent_agent_id && agents.has(a.parent_agent_id) && !cyclic(a);
    const parentState = a.is_main || hasParent ? "known" : a.parent_known && a.parent_agent_id ? "not_loaded" : "unknown";
    nodes.set(a.id, { id: a.id, kind: "agent", agent: a, parentState });
    if (hasParent && a.parent_agent_id) attach(a.id, a.parent_agent_id);
    else if (nodes.has(a.session_id)) attach(a.id, a.session_id);
  }
  const roots = [...nodes.keys()].filter((id) => !parent.has(id));

  const taskEdges: GEdge[] = [];
  if (withTasks) {
    const known = new Set(g.tasks.map((t) => t.id));
    const link = (from: string, to: string) => {
      const id = `${from}>${to}`;
      if (known.has(to) && !taskEdges.some((e) => e.id === id)) taskEdges.push({ id, from, to, kind: "task" });
    };
    for (const s of g.sessions) for (const t of s.task_ids) link(s.id, t);
    for (const a of byTime) if (a.task_id && !g.sessions.some((s) => s.id === a.session_id && a.task_id && s.task_ids.includes(a.task_id))) link(a.id, a.task_id);
    const used = new Set(taskEdges.map((e) => e.to));
    for (const task of g.tasks) if (used.has(task.id)) nodes.set(task.id, { id: task.id, kind: "task", task });
  }
  return { nodes, children, parent, roots, taskEdges };
}

export type Hidden = { total: number; live: number; failed: number };
export function hiddenBelow(f: Forest, id: string): Hidden {
  const out: Hidden = { total: 0, live: 0, failed: 0 };
  const stack = [...(f.children.get(id) ?? [])];
  while (stack.length) {
    const n = f.nodes.get(stack.pop() ?? "");
    if (n?.kind === "done") {
      out.total += n.agents.length;
      out.failed += n.agents.filter((a) => a.status === "FAILED").length;
    }
    if (n?.kind !== "agent") continue;
    out.total++;
    if (isLive(n.agent.status)) out.live++;
    if (n.agent.status === "FAILED") out.failed++;
    stack.push(...(f.children.get(n.id) ?? []));
  }
  return out;
}

export const AUTO_COLLAPSE_ABOVE = 150;
/**
 * What to fold when a graph is large: levels are opened breadth first until `budget` nodes are
 * visible, so the top of every tree stays readable. Below the budget nothing is folded.
 */
export function autoCollapse(f: Forest, budget = AUTO_COLLAPSE_ABOVE): Set<string> {
  const collapsed = new Set<string>();
  const total = [...f.nodes.values()].filter((n) => n.kind !== "task").length;
  if (total <= budget) return collapsed;
  let visible = f.roots.length;
  const queue = [...f.roots];
  for (let i = 0; i < queue.length; i++) {
    const id = queue[i];
    if (!id) continue;
    const kids = f.children.get(id) ?? [];
    if (!kids.length) continue;
    if (visible + kids.length > budget) collapsed.add(id);
    else {
      visible += kids.length;
      queue.push(...kids);
    }
  }
  return collapsed;
}

export function visibleGraph(f: Forest, collapsed: ReadonlySet<string>): { ids: string[]; edges: GEdge[] } {
  const ids: string[] = [];
  const edges: GEdge[] = [];
  const stack = [...f.roots].reverse();
  while (stack.length) {
    const id = stack.pop();
    if (!id) continue;
    ids.push(id);
    if (collapsed.has(id)) continue;
    const kids = f.children.get(id) ?? [];
    for (const k of kids) {
      const n = f.nodes.get(k);
      edges.push({ id: `${id}>${k}`, from: id, to: k, kind: n?.kind === "agent" && n.parentState !== "known" ? "unknown" : "spawn" });
    }
    stack.push(...[...kids].reverse());
  }
  const shown = new Set(ids);
  for (const e of f.taskEdges) {
    if (!shown.has(e.from)) continue;
    if (!shown.has(e.to)) {
      shown.add(e.to);
      ids.push(e.to);
    }
    edges.push(e);
  }
  return { ids, edges };
}

export const doneId = (parent: string) => `done:${parent}`;
/**
 * Replaces finished children by one counted node per parent. A child stays when something below it
 * still works, when it is in `keep`, or when there are fewer than `min` of them.
 */
export function foldFinished(f: Forest, p: { active: (a: Agent) => boolean; min: number; open?: ReadonlySet<string>; keep?: ReadonlySet<string> }): Forest {
  const busy = new Map<string, boolean>();
  const isBusy = (id: string): boolean => {
    const known = busy.get(id);
    if (known !== undefined) return known;
    const n = f.nodes.get(id);
    const own = n?.kind !== "agent" || p.active(n.agent) || !!p.keep?.has(id);
    // Every child is asked, so that the answer is known for all of them.
    const v = (f.children.get(id) ?? []).map(isBusy).some(Boolean) || own;
    busy.set(id, v);
    return v;
  };
  const nodes = new Map<string, GNode>();
  const children = new Map<string, string[]>();
  const parent = new Map<string, string>();
  const below = (id: string): Agent[] => {
    const n = f.nodes.get(id);
    return [...(n?.kind === "agent" ? [n.agent] : []), ...(f.children.get(id) ?? []).flatMap(below)];
  };
  const add = (id: string, to?: string) => {
    const n = f.nodes.get(id);
    if (!n) return;
    nodes.set(id, n);
    if (to) {
      parent.set(id, to);
      children.set(to, [...(children.get(to) ?? []), id]);
    }
    const kids = f.children.get(id) ?? [];
    const done = p.open?.has(id) ? [] : kids.filter((k) => !isBusy(k));
    const fold = done.length >= p.min;
    for (const k of kids) if (!fold || isBusy(k)) add(k, id);
    if (fold) {
      const d = doneId(id);
      nodes.set(d, { id: d, kind: "done", of: id, agents: done.flatMap(below) });
      parent.set(d, id);
      children.set(id, [...(children.get(id) ?? []), d]);
    }
  };
  for (const r of f.roots) add(r);
  for (const n of f.nodes.values()) if (n.kind === "task") nodes.set(n.id, n);
  return { nodes, children, parent, roots: f.roots, taskEdges: f.taskEdges };
}

/** Everything that must be opened so that `id` can be seen. */
export function ancestors(f: Forest, id: string): string[] {
  const out: string[] = [];
  let p = f.parent.get(id);
  while (p && !out.includes(p)) {
    out.push(p);
    p = f.parent.get(p);
  }
  return out;
}

export type Size = { width: number; height: number };
/** Left to right, deterministic for the same input. Returns top-left corners. */
export function layoutGraph(ids: readonly string[], edges: readonly { from: string; to: string }[], size: (id: string) => Size, ranksep = 56): Map<string, { x: number; y: number }> {
  const g = new dagre.graphlib.Graph();
  g.setGraph({ rankdir: "LR", nodesep: 10, ranksep, marginx: 16, marginy: 16 });
  g.setDefaultEdgeLabel(() => ({}));
  for (const id of ids) g.setNode(id, { ...size(id) });
  const have = new Set(ids);
  for (const e of edges) if (have.has(e.from) && have.has(e.to)) g.setEdge(e.from, e.to);
  dagre.layout(g);
  return new Map(ids.map((id) => {
    const n = g.node(id);
    const s = size(id);
    return [id, { x: n.x - s.width / 2, y: n.y - s.height / 2 }];
  }));
}

export type Cluster = { id: string; nodes: { id: string; parent: string | null }[] };
export type Slot = { cluster: string; parent: string | null; col: number; row: number };
export type Placement = { slots: ReadonlyMap<string, Slot>; clusters: ReadonlyMap<string, { row: number; rows: number }> };
export const NO_PLACEMENT: Placement = { slots: new Map(), clusters: new Map() };

/** Rows that stay free at the end of a cluster, so that it can grow without moving the next one. */
const SPARE = 1;
/** Rows between clusters, for the title of the next one. */
const GAP = 1;

/**
 * Gives every node a cell: the depth is the column, clusters lie below each other. A node that was
 * placed before keeps its cell; a new one takes the first free cell at or below its parent. Only a
 * cluster that outgrows its room pushes down the ones below it, as a whole.
 * Nodes must come parents first.
 */
export function placeNodes(prev: Placement, clusters: readonly Cluster[]): Placement {
  const slots = new Map<string, Slot>();
  const rooms = new Map<string, { row: number; rows: number }>();
  const used = new Map<string, number>();
  for (const c of clusters) {
    const taken = new Set<string>();
    const mine = new Set(c.nodes.map((n) => n.id));
    const kids = new Map<string | null, string[]>();
    for (const n of c.nodes) {
      const p = n.parent && mine.has(n.parent) ? n.parent : null;
      const list = kids.get(p);
      if (list) list.push(n.id);
      else kids.set(p, [n.id]);
      const old = prev.slots.get(n.id);
      const col = p ? (slots.get(p)?.col ?? 0) + 1 : 0;
      if (old && old.cluster === c.id && old.parent === p && old.col === col) {
        slots.set(n.id, old);
        taken.add(`${col}:${old.row}`);
      }
    }
    if (!taken.size) {
      // A cluster that is new gets a tidy tree: a parent lies in the row of its first child.
      let next = 0;
      const lay = (id: string, p: string | null, col: number) => {
        const row = next;
        slots.set(id, { cluster: c.id, parent: p, col, row });
        const below = kids.get(id) ?? [];
        if (!below.length) next++;
        for (const k of below) lay(k, id, col + 1);
      };
      for (const r of kids.get(null) ?? []) lay(r, null, 0);
    } else {
      for (const n of c.nodes) {
        if (slots.has(n.id)) continue;
        const p = n.parent && mine.has(n.parent) ? n.parent : null;
        const at = p ? slots.get(p) : undefined;
        const col = at ? at.col + 1 : 0;
        let row = at?.row ?? 0;
        while (taken.has(`${col}:${row}`)) row++;
        taken.add(`${col}:${row}`);
        slots.set(n.id, { cluster: c.id, parent: p, col, row });
      }
    }
    used.set(c.id, 1 + Math.max(0, ...c.nodes.map((n) => slots.get(n.id)?.row ?? 0)));
  }
  // The clusters that are there already keep their order and, if there is room, their place.
  const old = clusters.filter((c) => prev.clusters.has(c.id)).sort((a, b) => (prev.clusters.get(a.id)?.row ?? 0) - (prev.clusters.get(b.id)?.row ?? 0));
  let end = 0;
  for (const c of old) {
    const was = prev.clusters.get(c.id) ?? { row: 0, rows: 0 };
    const rows = Math.max(was.rows, used.get(c.id) ?? 0);
    const row = Math.max(was.row, end);
    rooms.set(c.id, { row, rows });
    end = row + rows + GAP;
  }
  for (const c of clusters) {
    if (rooms.has(c.id)) continue;
    rooms.set(c.id, { row: end, rows: (used.get(c.id) ?? 1) + SPARE });
    end += (used.get(c.id) ?? 1) + SPARE + GAP;
  }
  return { slots, clusters: rooms };
}

/** Prerequisites point to the tasks that wait for them; children hang below their parent. */
export function taskEdges(tasks: readonly Task[], deps: readonly TaskDependency[]) {
  const have = new Set(tasks.map((t) => t.id));
  return [
    ...deps.filter((d) => have.has(d.task_id) && have.has(d.depends_on_id)).map((d) => ({ id: `d-${d.depends_on_id}-${d.task_id}`, from: d.depends_on_id, to: d.task_id, kind: "dependency" as const })),
    ...tasks.flatMap((t) => (t.parent_task_id && have.has(t.parent_task_id) ? [{ id: `p-${t.id}`, from: t.parent_task_id, to: t.id, kind: "child" as const }] : [])),
  ];
}
