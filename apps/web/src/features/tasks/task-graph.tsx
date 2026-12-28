import { Background, Controls, Handle, MiniMap, Position, ReactFlow, type Edge, type Node, type NodeProps } from "@xyflow/react";
import { Network } from "lucide-react";
import { memo, useMemo } from "react";
import type { Task, TaskDependency } from "@/api/types";
import { Empty } from "@/components/states";
import { SimulatedBadge, StatusIcon } from "@/components/status";
import { cn } from "@/lib/cn";
import { layoutGraph, taskEdges } from "@/lib/graph";
import { statusMeta, TONE_VAR } from "@/lib/status";
import { tx } from "@/lib/i18n";

type TaskNode = Node<{ task: Task; focus: boolean }, "task">;
const SIZE = { width: 224, height: 54 };
const nodeTypes = { task: memo(Card) };

function Card({ data: { task, focus } }: NodeProps<TaskNode>) {
  const m = statusMeta(task.status);
  return (
    <div style={{ ...SIZE, borderLeftColor: TONE_VAR[m.tone] }} className={cn("flex flex-col justify-center gap-0.5 rounded-md border border-l-3 border-line-strong bg-surface px-2", focus && "outline-2 outline-accent")}>
      <Handle type="target" position={Position.Left} isConnectable={false} />
      <span className="truncate font-medium" title={task.title}>{task.title}</span>
      <span className="flex items-center gap-1.5 text-xs text-ink-3"><StatusIcon status={task.status} className="size-3" /><span className="truncate">{m.label}</span>{task.simulated && <SimulatedBadge />}</span>
      <Handle type="source" position={Position.Right} isConnectable={false} />
    </div>
  );
}

/** Arrows go from a prerequisite to the task that waits for it. Dashed lines go from parent to child. */
export function TaskGraphView({ tasks, dependencies, focus, onOpen, all, truncated }: { tasks: Task[]; dependencies: TaskDependency[]; focus?: string; onOpen: (id: string) => void; all?: boolean; truncated?: boolean }) {
  const { nodes, edges, loose } = useMemo(() => {
    const e = taskEdges(tasks, dependencies);
    const linked = new Set(e.flatMap((x) => [x.from, x.to]));
    const shown = all ? tasks : tasks.filter((t) => linked.has(t.id) || t.id === focus);
    const pos = layoutGraph(shown.map((t) => t.id), e, () => SIZE);
    const status = new Map(tasks.map((t) => [t.id, t.status]));
    return {
      loose: tasks.length - shown.length,
      nodes: shown.map<TaskNode>((task) => ({ id: task.id, type: "task", position: pos.get(task.id) ?? { x: 0, y: 0 }, ...SIZE, data: { task, focus: task.id === focus }, ariaLabel: tx("Task {0}, {1}", task.title, statusMeta(task.status).label) })),
      edges: e.map<Edge>((x) => {
        const open = x.kind === "dependency" && status.get(x.from) !== "COMPLETED";
        return { id: x.id, source: x.from, target: x.to, className: x.kind === "child" ? "unknown" : undefined, style: open ? { stroke: "var(--warn)" } : undefined, markerEnd: x.kind === "dependency" ? { type: "arrowclosed" as const, color: open ? "var(--warn)" : "var(--line-strong)" } : undefined, focusable: false };
      }),
    };
  }, [tasks, dependencies, focus, all]);
  if (!nodes.length) return <Empty icon={Network} title={tx("No dependencies")} className="h-full">{tx("Tasks that depend on each other, or that have child tasks, are drawn here. Add a dependency on a task's page.")}</Empty>;
  return (
    <ReactFlow nodes={nodes} edges={edges} nodeTypes={nodeTypes} onNodeClick={(_, n) => onOpen(n.id)} onlyRenderVisibleElements nodesDraggable={false} nodesConnectable={false} edgesFocusable={false} deleteKeyCode={null} minZoom={0.1} maxZoom={1.6} fitView fitViewOptions={{ maxZoom: 1, minZoom: 0.4, padding: 0.1 }}>
      <Background gap={24} size={1} />
      <Controls showInteractive={false} className="overflow-hidden rounded-md border border-line-strong [&_button]:flex! [&_button]:size-6.5! [&_button]:items-center! [&_button]:justify-center! [&_button]:border-b! [&_button]:border-line! [&_button]:bg-surface! [&_button:hover]:bg-hover! [&_svg]:size-3! [&_svg]:fill-ink-2!" />
      {nodes.length > 12 && <MiniMap pannable zoomable className="max-md:hidden" style={{ width: 168, height: 108 }} nodeColor={(n) => TONE_VAR[statusMeta((n.data as TaskNode["data"]).task.status).tone]} />}
      <p className="absolute top-2 left-2 z-5 flex flex-wrap gap-x-3 rounded-md border bg-surface/95 px-2 py-1 text-xs text-ink-2">
        <span className="flex items-center gap-1.5"><span className="h-0.5 w-4 bg-block" />{tx("waits for")}</span>
        <span className="flex items-center gap-1.5"><span className="h-0.5 w-4 bg-line-strong" />{tx("dependency met")}</span>
        <span className="flex items-center gap-1.5"><span className="w-4 border-t-2 border-dotted border-line-strong" />{tx("child task")}</span>
        {loose > 0 && <span className="text-ink-3">{loose} {tx("unlinked tasks not shown")}</span>}
        {truncated && <span className="text-warn">{tx("only part of the graph is shown")}</span>}
      </p>
    </ReactFlow>
  );
}
