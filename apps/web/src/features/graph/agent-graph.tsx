import { Background, Controls, Handle, MiniMap, Position, ReactFlow, ReactFlowProvider, useReactFlow, type Edge, type Node, type NodeProps } from "@xyflow/react";
import { Bot, BotMessageSquare, ChevronDown, ChevronRight, CircleQuestionMark, GitFork, Layers2, SquareTerminal } from "lucide-react";
import { createContext, memo, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Link } from "react-router";
import type { Agent, Graph } from "@/api/types";
import { Empty } from "@/components/states";
import { SimulatedBadge, StatusIcon } from "@/components/status";
import { Duration } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { ancestors, autoCollapse, buildForest, foldFinished, hiddenBelow, NO_PLACEMENT, placeNodes, visibleGraph, type Cluster, type Forest, type GNode, type Hidden, type Placement } from "@/lib/graph";
import { useMachineWords } from "@/features/shell/machines";
import { tx } from "@/lib/i18n";
import { plainStep } from "@/lib/plain";
import { useTo } from "@/lib/nav";
import { isLive, statusMeta, TONE_TEXT, TONE_VAR } from "@/lib/status";
import { agentLabel, groupOf, isWorking, placesOf, sessionLabel, type Group, type GroupBy } from "../monitor/model";
import { agentStatus, useWaitingAgents } from "../monitor/status";

export { agentLabel };

/** One cell of the layout, and the node in it. The rest is the space for the lines. */
const CELL = { w: 296, h: 86 };
const NODE = { width: 240, height: 70 };
const HEAD = 30;
const PAD = 12;
/** So many finished agents of one parent are counted in one node instead of drawn. */
const FOLD_FROM = 6;

type AgentData = { g: GNode; hidden: Hidden | null; hasChildren: boolean; collapsed: boolean; dim: boolean; status: string };
type FrameData = { group: Group; agents: number };
type FlowNode = Node<AgentData, "agent"> | Node<FrameData, "frame">;

const Toggle = createContext<(id: string) => void>(() => undefined);
const nodeTypes = { agent: memo(NodeCard), frame: memo(Frame) };

const statusOf = (g: GNode) => (g.kind === "agent" ? g.agent.status : g.kind === "session" ? g.session.status : g.kind === "task" ? g.task.status : "COMPLETED");
function labelOf(g: GNode): string {
  if (g.kind === "agent") return agentLabel(g.agent);
  if (g.kind === "session") return sessionLabel(g.session);
  if (g.kind === "task") return g.task.title;
  return tx("{0} finished agents", g.agents.length);
}

/** The border of one task or session, with its name. */
function Frame({ data: { group, agents } }: NodeProps<Node<FrameData, "frame">>) {
  const to = useTo();
  const path = group.kind === "task" ? `/tasks/${group.id}` : group.kind === "session" ? `/sessions/${group.id}` : group.id && `/workspaces/${group.id}`;
  const kind = group.kind === "task" ? tx("Task") : group.kind === "session" ? tx("Session") : tx("Workspace");
  return (
    <div className="pointer-events-none size-full rounded-lg border bg-surface/50">
      <p className="flex h-7.5 items-center gap-2 px-3 text-sm">
        <span className="shrink-0 text-ink-3">{kind}</span>
        {path ? <Link to={to(path)} className="nodrag nopan pointer-events-auto truncate font-semibold hover:underline" title={group.label}>{group.label}</Link> : <span className="truncate font-semibold">{group.label}</span>}
        <span className="tnum shrink-0 text-xs text-ink-3">{tx("{0} agents", agents)}</span>
      </p>
    </div>
  );
}

function NodeCard({ data, selected }: NodeProps<Node<AgentData, "agent">>) {
  const toggle = useContext(Toggle);
  const { many } = useMachineWords();
  const { g, hidden, hasChildren, collapsed, dim, status } = data;
  const m = statusMeta(status);
  const box = cn("relative flex h-full w-full flex-col justify-center gap-0.5 rounded-md border border-line-strong bg-surface px-2.5 text-left", selected && "outline-2 outline-accent", dim && "opacity-25");
  const handles = <><Handle type="target" position={Position.Left} isConnectable={false} /><Handle type="source" position={Position.Right} isConnectable={false} /></>;
  if (g.kind === "done") {
    const failed = g.agents.filter((a) => a.status === "FAILED").length;
    return (
      <div className={cn(box, "border-dashed bg-bg text-ink-2")}>
        {handles}
        <span className="flex items-center gap-1.5 font-medium"><Layers2 className="size-3.5 text-ink-3" aria-hidden />{labelOf(g)}<ChevronRight className="ml-auto size-3.5 text-ink-3" aria-hidden /></span>
        <span className="flex gap-2 text-xs text-ink-3">{failed > 0 && <span className="flex items-center gap-1 text-err"><StatusIcon status="FAILED" className="size-3" />{tx("{0} failed", failed)}</span>}{tx("Click to show them")}</span>
      </div>
    );
  }
  const a = g.kind === "agent" ? g.agent : null;
  const Icon = a ? (a.is_main ? BotMessageSquare : Bot) : SquareTerminal;
  const now = a?.activity ? plainStep(a.activity) : null;
  const sub = a ? (isWorking(a) ? (now ?? a.description) : (a.description ?? now)) ?? (a.is_main ? null : a.agent_type) : g.kind === "session" ? [g.session.repository?.name, many && g.session.machine.name].filter(Boolean).join(" · ") : null;
  return (
    <div style={a ? { borderLeftColor: TONE_VAR[m.tone] } : undefined} className={cn(box, a ? "border-l-3" : "bg-hover", g.kind === "agent" && g.parentState !== "known" && "border-dashed")}>
      {handles}
      <div className="flex items-center gap-1.5">
        <Icon className="size-3.5 shrink-0 text-ink-3" aria-hidden />
        <span className="min-w-0 flex-1 truncate font-medium" title={labelOf(g)}>{labelOf(g)}</span>
        {g.kind === "session" && g.session.simulated && <SimulatedBadge />}
        {g.kind === "agent" && g.parentState !== "known" && (
          <Tip content={g.parentState === "unknown" ? tx("Parent unknown: the provider has not reported which agent started this one.") : tx("The parent agent is not part of the loaded data.")}>
            <span className="flex items-center gap-0.5 text-2xs text-ink-3"><CircleQuestionMark className="size-3" />{tx("parent")}</span>
          </Tip>
        )}
      </div>
      {sub && <p className="truncate text-xs text-ink-2" title={sub}>{sub}</p>}
      <p className="flex items-center gap-1.5 overflow-hidden text-2xs whitespace-nowrap text-ink-3">
        <span className={cn("flex items-center gap-1", TONE_TEXT[m.tone])}><StatusIcon status={status} className="size-3" />{m.label}</span>
        {a && <><Duration from={a.started_at} to={a.ended_at} running={isLive(a.status)} /><span className="tnum">{tx("{0} steps", a.tool_call_count)}</span></>}
        {a && a.error_count > 0 && <span className="tnum text-err" title={tx("Only the steps of this agent itself")}>{tx("{0} errors", a.error_count)}</span>}
      </p>
      {hasChildren && (
        <button
          type="button"
          onClick={(e) => { e.stopPropagation(); toggle(g.id); }}
          aria-expanded={!collapsed}
          aria-label={collapsed ? tx("Expand, {0} agents hidden", hidden?.total ?? 0) : tx("Collapse")}
          className="nodrag tnum absolute top-1/2 -right-2.5 z-10 flex h-5 min-w-5 -translate-y-1/2 items-center justify-center gap-0.5 rounded-full border border-line-strong bg-raised px-1 text-2xs text-ink-2 hover:text-ink"
        >
          {collapsed && hidden ? <>{hidden.total}{hidden.live > 0 && <StatusIcon status="RUNNING" className="size-2.5" />}{hidden.failed > 0 && <StatusIcon status="FAILED" className="size-2.5" />}<ChevronRight className="size-3" /></> : <ChevronDown className="size-3 -rotate-90" />}
        </button>
      )}
    </div>
  );
}

export type GraphSelection = { kind: "agent" | "session"; id: string };
type Props = {
  graph: Graph;
  selected?: string;
  onSelect: (s: GraphSelection | null) => void;
  /** Agents that a filter found. The others are dimmed. Null or absent: no filter. */
  matches?: ReadonlySet<string> | null;
  /** Finished agents are drawn too. Without it they are only counted, and work that is over is left out. */
  finished?: boolean;
  by?: Exclude<GroupBy, "status">;
  onShowFinished?: () => void;
};

export function AgentGraph(props: Props) {
  return <ReactFlowProvider><Flow {...props} /></ReactFlowProvider>;
}

/** Leaves out the sessions in which nobody works. */
function onlyWorking(f: Forest, keep: ReadonlySet<string>): Forest {
  const works = (id: string): boolean => {
    const n = f.nodes.get(id);
    return (n?.kind === "agent" && (isWorking(n.agent) || keep.has(id))) || (f.children.get(id) ?? []).some(works);
  };
  return { ...f, roots: f.roots.filter(works) };
}

const NOTHING: ReadonlySet<string> = new Set();
const EDGE = 16;

function Flow({ graph, selected, onSelect, matches = null, finished = true, by = "task", onShowFinished }: Props) {
  const flow = useReactFlow();
  const box = useRef<HTMLDivElement>(null);
  const [opened, setOpened] = useState<ReadonlySet<string>>(NOTHING);
  // The user's own choices win over the automatic folding.
  const [choice, setChoice] = useState<ReadonlyMap<string, boolean>>(new Map());
  const waiting = useWaitingAgents({ session_id: graph.sessions.length === 1 ? graph.sessions[0]?.id : undefined });

  const forest = useMemo(() => {
    const keep = new Set([...(selected ? [selected] : []), ...(matches ? [...matches].slice(0, 60) : [])]);
    const all = buildForest(graph, false);
    return foldFinished(finished ? all : onlyWorking(all, keep), { active: isWorking, min: finished ? FOLD_FROM : 1, open: opened, keep });
  }, [graph, finished, opened, selected, matches]);
  const auto = useMemo(() => autoCollapse(forest), [forest]);
  const collapsed = useMemo(() => {
    const s = new Set(auto);
    for (const [id, c] of choice) if (c) s.add(id); else s.delete(id);
    if (selected) for (const id of ancestors(forest, selected)) s.delete(id);
    return s;
  }, [auto, choice, forest, selected]);
  const toggle = useCallback((id: string) => setChoice((m) => new Map(m).set(id, !collapsed.has(id))), [collapsed]);
  const vis = useMemo(() => visibleGraph(forest, collapsed), [forest, collapsed]);

  /** Which nodes belong together. Everything below a session lies in the frame of that session's task. */
  const groups = useMemo(() => {
    const place = placesOf(graph);
    const byId = new Map<string, { group: Group; nodes: Cluster["nodes"]; agents: number }>();
    const of = new Map<string, string>();
    for (const id of vis.ids) {
      const n = forest.nodes.get(id);
      const parent = forest.parent.get(id) ?? null;
      let key = parent ? of.get(parent) : undefined;
      if (key === undefined) {
        const first = n?.kind === "agent" ? n.agent : n?.kind === "session" ? ({ id: "", status: "UNKNOWN", session_id: n.id, task_id: null } as Agent) : null;
        if (!first) continue;
        const group = groupOf(first, place(first), by);
        key = group.id;
        if (!byId.has(key)) byId.set(key, { group, nodes: [], agents: 0 });
      }
      of.set(id, key);
      const c = byId.get(key);
      c?.nodes.push({ id, parent });
      if (c) c.agents += n?.kind === "agent" ? 1 : n?.kind === "done" ? n.agents.length : 0;
    }
    return byId;
  }, [graph, forest, vis, by]);

  // Every node keeps its cell while others come and go. Only another way to show the whole starts afresh.
  const layout = `${finished}|${by}`;
  const placed = useRef<{ layout: string; p: Placement }>({ layout, p: NO_PLACEMENT });
  const placement = useMemo(() => {
    const prev = placed.current.layout === layout ? placed.current.p : NO_PLACEMENT;
    const p = placeNodes(prev, [...groups].map(([id, c]) => ({ id, nodes: c.nodes })));
    placed.current = { layout, p };
    return p;
  }, [groups, layout]);

  const nodes = useMemo<FlowNode[]>(() => {
    const out: FlowNode[] = [];
    for (const [id, c] of groups) {
      const top = placement.clusters.get(id)?.row ?? 0;
      let cols = 1, rows = 1;
      for (const n of c.nodes) {
        const s = placement.slots.get(n.id);
        cols = Math.max(cols, (s?.col ?? 0) + 1);
        rows = Math.max(rows, (s?.row ?? 0) + 1);
      }
      out.push({ id: `frame:${id}`, type: "frame", position: { x: -PAD, y: top * CELL.h - HEAD }, width: cols * CELL.w - (CELL.w - NODE.width) + 2 * PAD, height: rows * CELL.h - (CELL.h - NODE.height) + HEAD + PAD, zIndex: -1, selectable: false, focusable: false, draggable: false, style: { pointerEvents: "none" }, data: { group: c.group, agents: c.agents } });
      for (const n of c.nodes) {
        const g = forest.nodes.get(n.id);
        const s = placement.slots.get(n.id);
        if (!g || !s) continue;
        const hasChildren = !!forest.children.get(n.id)?.length;
        const isCollapsed = collapsed.has(n.id);
        const status = g.kind === "agent" ? agentStatus(g.agent, waiting) : statusOf(g);
        out.push({
          id: n.id, type: "agent", position: { x: s.col * CELL.w, y: (top + s.row) * CELL.h }, ...NODE, selected: n.id === selected, draggable: false,
          ariaLabel: `${labelOf(g)}, ${g.kind === "done" ? tx("Click to show them") : statusMeta(status).label}`,
          data: { g, status, hasChildren, collapsed: isCollapsed, hidden: hasChildren && isCollapsed ? hiddenBelow(forest, n.id) : null, dim: matches !== null && !(g.kind === "agent" ? matches.has(g.id) : g.kind === "done" && g.agents.some((a) => matches.has(a.id))) },
        });
      }
    }
    return out;
  }, [groups, placement, forest, collapsed, selected, matches, waiting]);
  const edges = useMemo<Edge[]>(() => vis.edges.map((e) => {
    const to = forest.nodes.get(e.to);
    return { id: e.id, source: e.from, target: e.to, type: "default", focusable: false, className: cn(e.kind === "unknown" && "unknown", to && isLive(statusOf(to)) && "live") };
  }), [vis, forest]);

  // Opens at the top left, as large as it can be read. The button "fit" shows the whole.
  const start = useCallback(() => {
    const el = box.current?.querySelector(".react-flow");
    const all = flow.getNodesBounds(flow.getNodes());
    if (!el?.clientWidth || !all.width) return;
    const zoom = Math.min(1, Math.max(0.7, Math.min((el.clientWidth - 2 * EDGE) / all.width, (el.clientHeight - 2 * EDGE) / all.height)));
    void flow.setViewport({ x: EDGE - all.x * zoom, y: EDGE - all.y * zoom, zoom });
  }, [flow]);
  const seen = useRef(layout);
  useEffect(() => {
    if (seen.current === layout) return;
    seen.current = layout;
    const t = setTimeout(start, 40);
    return () => clearTimeout(t);
  }, [layout, start]);

  // A new filter moves to what it found. Data that arrives later does not.
  const found = matches ? [...matches].filter((id) => forest.nodes.has(id)) : [];
  const foundRef = useRef(found);
  foundRef.current = found;
  const filterKey = matches ? found.slice(0, 5).join() : "";
  const lastFilter = useRef("");
  useEffect(() => {
    if (filterKey === lastFilter.current) return;
    lastFilter.current = filterKey;
    if (!filterKey) return;
    const t = setTimeout(() => void flow.fitView({ nodes: foundRef.current.slice(0, 12).map((id) => ({ id })), maxZoom: 1, duration: 200, padding: 0.3 }), 60);
    return () => clearTimeout(t);
  }, [filterKey, flow]);

  const act = (id: string) => {
    const g = forest.nodes.get(id);
    if (g?.kind === "done") setOpened((o) => new Set(o).add(g.of));
    else if (g?.kind === "agent" || g?.kind === "session") onSelect({ kind: g.kind, id });
  };
  /** Enter opens; the arrows follow the lines and the column. */
  const onKeyDown = (e: React.KeyboardEvent) => {
    const el = (e.target as HTMLElement).closest<HTMLElement>(".react-flow__node");
    const id = el?.dataset.id;
    if (!id || e.target !== el || e.metaKey || e.ctrlKey || e.altKey) return;
    if (e.key === "Enter" || e.key === " ") { e.preventDefault(); act(id); return; }
    const at = placement.slots.get(id);
    const row = (x: string) => (placement.clusters.get(placement.slots.get(x)?.cluster ?? "")?.row ?? 0) + (placement.slots.get(x)?.row ?? 0);
    const column = vis.ids.filter((x) => placement.slots.get(x)?.col === at?.col).sort((a, b) => row(a) - row(b));
    const next = e.key === "ArrowLeft" ? forest.parent.get(id) : e.key === "ArrowRight" ? (collapsed.has(id) ? undefined : forest.children.get(id)?.[0])
      : e.key === "ArrowDown" ? column[column.indexOf(id) + 1] : e.key === "ArrowUp" ? column[column.indexOf(id) - 1] : null;
    if (next === null) return;
    e.preventDefault();
    e.stopPropagation();
    const n = next && flow.getNode(next);
    if (!n) return;
    const focus = () => box.current?.querySelector<HTMLElement>(`[data-id="${CSS.escape(n.id)}"]`)?.focus();
    void flow.setCenter(n.position.x + NODE.width / 2, n.position.y + NODE.height / 2, { zoom: flow.getZoom(), duration: 0 }).then(() => requestAnimationFrame(focus));
  };

  if (!vis.ids.length) {
    const over = graph.agents.length;
    return over
      ? <Empty icon={GitFork} title={tx("No agent is working now")} className="h-full" action={onShowFinished && <Button onClick={onShowFinished}>{tx("Show finished agents ({0})", over)}</Button>}>{tx("Agents appear here as soon as a session or a task starts one.")}</Empty>
      : <Empty icon={GitFork} title={tx("No agents here")} className="h-full">{tx("Agents appear when a session starts. Change the filters to look further back.")}</Empty>;
  }
  const branches = [...forest.children.keys()].filter((id) => forest.nodes.get(id)?.kind === "agent");
  return (
    <Toggle.Provider value={toggle}>
      <div ref={box} className="flex h-full min-h-0 flex-col" onKeyDown={onKeyDown}>
        <div className="min-h-0 flex-1">
          <ReactFlow
            nodes={nodes}
            edges={edges}
            nodeTypes={nodeTypes}
            onNodeClick={(_, n) => act(n.id)}
            onPaneClick={() => onSelect(null)}
            onlyRenderVisibleElements
            nodesConnectable={false}
            nodesDraggable={false}
            edgesFocusable={false}
            deleteKeyCode={null}
            minZoom={0.08}
            maxZoom={1.6}
            onInit={start}
            aria-label={tx("Graph of agents. Tab reaches the agents, the arrow keys follow the lines.")}
          >
            <Background gap={24} size={1} />
            <Controls showInteractive={false} fitViewOptions={{ padding: 0.08, maxZoom: 1 }} className="overflow-hidden rounded-md border border-line-strong [&_button]:flex! [&_button]:size-6.5! [&_button]:items-center! [&_button]:justify-center! [&_button]:border-b! [&_button]:border-line! [&_button]:bg-surface! [&_button:hover]:bg-hover! [&_svg]:size-3! [&_svg]:fill-ink-2!" />
            {vis.ids.length > 12 && <MiniMap pannable zoomable className="max-lg:hidden" style={{ width: 168, height: 108, marginRight: 64 }} nodeColor={(n) => (n.type === "frame" ? "var(--hover)" : (n.data as AgentData).g.kind === "session" ? "var(--line-strong)" : TONE_VAR[statusMeta((n.data as AgentData).status).tone])} />}
          </ReactFlow>
        </div>
        <GraphLegend>
          {graph.truncated && <span className="text-warn">{tx("The server returned only part of the graph.")}</span>}
          {collapsed.size > 0 && <Button variant="ghost" size="sm" className="h-5 px-1.5" onClick={() => setChoice(new Map([...forest.children.keys()].map((id) => [id, false])))}>{tx("Expand all")}</Button>}
          {opened.size > 0 && <Button variant="ghost" size="sm" className="h-5 px-1.5" onClick={() => setOpened(NOTHING)}>{tx("Fold finished agents")}</Button>}
          {branches.some((id) => !collapsed.has(id)) && branches.length > 2 && <Button variant="ghost" size="sm" className="h-5 px-1.5" onClick={() => setChoice(new Map(branches.map((id) => [id, true])))}>{tx("Collapse")}</Button>}
        </GraphLegend>
      </div>
    </Toggle.Provider>
  );
}

function GraphLegend({ children }: { children: ReactNode }) {
  const line = "w-5 border-t-2";
  return (
    <div className="flex min-h-8 shrink-0 flex-wrap items-center gap-x-4 gap-y-1 border-t bg-surface px-3 py-1 text-xs text-ink-3">
      <span className="flex flex-wrap items-center gap-1 empty:hidden">{children}</span>
      <ul aria-label={tx("Legend")} className="flex flex-wrap items-center gap-x-4 gap-y-1">
        {["RUNNING", "WAITING_FOR_APPROVAL", "IDLE", "COMPLETED", "FAILED", "UNKNOWN"].map((s) => <li key={s} className="flex items-center gap-1"><StatusIcon status={s} className="size-3" />{statusMeta(s).label}</li>)}
        <li className="flex items-center gap-1.5"><span aria-hidden className={cn(line, "border-line-strong")} />{tx("started by")}</li>
        <li className="flex items-center gap-1.5"><span aria-hidden className={cn(line, "border-dotted border-ink-3")} />{tx("starter not reported")}</li>
      </ul>
    </div>
  );
}
