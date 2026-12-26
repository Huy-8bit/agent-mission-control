import { Background, BaseEdge, Controls, EdgeLabelRenderer, getBezierPath, Handle, MarkerType, MiniMap, Position, ReactFlow, ReactFlowProvider, useReactFlow, type Edge, type EdgeProps, type Node, type NodeProps } from "@xyflow/react";
import { Hand, Scale, TriangleAlert, X } from "lucide-react";
import { createContext, memo, useContext, useEffect, useMemo, useRef } from "react";
import { toast } from "sonner";
import type { AgentRole, ExecutionTarget } from "@/api/types";
import { cn } from "@/lib/cn";
import { layoutGraph } from "@/lib/graph";
import { tr, tx } from "@/lib/i18n";
import { modelName } from "../factory/models";
import { cannotConnect, connect, disconnect, ordered, type Draft, type Problems } from "./model";

const SIZE = { width: 232, height: 92 };
type StageData = { s: Draft; n: number; role?: AgentRole; model: string; bad?: string[]; edit: boolean };
type StageNode = Node<StageData, "stage">;
type LinkEdge = Edge<{ label: string }, "link">;

const Cut = createContext<((from: string, to: string) => void) | null>(null);
const nodeTypes = { stage: memo(StageCard) };
const edgeTypes = { link: memo(Link) };

// The shared style hides the handles, because elsewhere nobody connects anything.
const handle = "size-3! min-h-3! min-w-3! rounded-full! border-2! border-surface! bg-ink-2! opacity-100! hover:bg-accent! [&.connectingto]:bg-accent!";

function StageCard({ data: { s, n, role, model, bad, edit }, selected }: NodeProps<StageNode>) {
  return (
    <div className={cn("relative flex size-full flex-col justify-center gap-1 rounded-lg border border-line-strong bg-surface px-3", selected && "outline-2 outline-accent", bad && "border-err")}>
      <Handle type="target" position={Position.Left} isConnectable={edit} className={edit ? cn(handle, "pointer-events-auto!") : undefined} />
      <p className="flex items-center gap-1.5"><span className="tnum text-ink-3">{n}</span><span className="min-w-0 flex-1 truncate font-semibold" title={tr(s.name)}>{tr(s.name) || <span className="text-ink-3">{tx("No name yet")}</span>}</span>{bad && <TriangleAlert className="size-3.5 shrink-0 text-err" aria-label={bad.join("\n")} />}</p>
      <p className="truncate text-sm text-ink-2">{role ? tr(role.name) : <span className="text-err">{tx("Agent missing: {0}", s.role)}</span>} <span className="text-ink-3">· {model}</span></p>
      <p className="flex h-4 gap-3 text-xs text-ink-2 [&_svg]:size-3 [&>span]:flex [&>span]:items-center [&>span]:gap-1">{s.gate && <span><Hand aria-hidden />{tx("You approve")}</span>}{s.verdict && <span><Scale aria-hidden />{tx("Needs a PASS")}</span>}</p>
      <Handle type="source" position={Position.Right} isConnectable={edit} className={edit ? cn(handle, "pointer-events-auto!") : undefined} />
    </div>
  );
}

function Link({ source, target, sourceX, sourceY, targetX, targetY, sourcePosition, targetPosition, markerEnd, data }: EdgeProps<LinkEdge>) {
  const cut = useContext(Cut);
  const [path, x, y] = getBezierPath({ sourceX, sourceY, targetX, targetY, sourcePosition, targetPosition });
  return (
    <>
      <BaseEdge path={path} markerEnd={markerEnd} interactionWidth={16} />
      {cut && <EdgeLabelRenderer>
        <button type="button" aria-label={data?.label} title={data?.label} onClick={() => cut(source, target)} style={{ transform: `translate(-50%, -50%) translate(${x}px, ${y}px)` }}
          className="nodrag nopan pointer-events-auto absolute flex size-5 items-center justify-center rounded-full border border-line-strong bg-raised text-ink-3 hover:border-err hover:text-err [&_svg]:size-3"><X /></button>
      </EdgeLabelRenderer>}
    </>
  );
}

const FIT = { maxZoom: 1, padding: 0.15 };

type Props = { stages: Draft[]; roles: readonly AgentRole[]; models: ExecutionTarget["models"]; problems: Problems; selected?: string; onSelect: (uid: string | undefined) => void; /** Absent: read only. */ onChange?: (l: Draft[]) => void };

export const WorkflowCanvas = (p: Props) => <ReactFlowProvider><Canvas {...p} /></ReactFlowProvider>;

function Canvas({ stages, roles, models, problems, selected, onSelect, onChange }: Props) {
  const flow = useReactFlow();
  const list = useMemo(() => ordered(stages) ?? stages, [stages]);
  const links = useMemo(() => list.flatMap((s) => s.after.map((from) => ({ id: `${from}>${s.uid}`, from, to: s.uid }))), [list]);
  const shape = `${list.map((s) => s.uid).join()}|${links.map((l) => l.id).join()}`;
  // The place of a stage follows from the order alone, so it is never stored and never out of date.
  // eslint-disable-next-line react-hooks/exhaustive-deps -- texts do not move a stage
  const pos = useMemo(() => layoutGraph(list.map((s) => s.uid), links, () => ({ ...SIZE, height: SIZE.height + 16 }), 72), [shape]);
  const nodes = useMemo<StageNode[]>(() => list.map((s, i) => {
    const role = roles.find((r) => r.key === s.role);
    const usual = s.model || role?.model;
    const bad = problems.stages[s.uid];
    return { id: s.uid, type: "stage", position: pos.get(s.uid) ?? { x: 0, y: 0 }, ...SIZE, selected: s.uid === selected, draggable: false, deletable: false, ariaLabel: `${tx("Stage {0}", i + 1)}: ${tr(s.name)}${bad ? `. ${bad.join(" ")}` : ""}`, data: { s, n: i + 1, role, model: usual ? modelName(usual, models) : tx("The usual model"), bad, edit: !!onChange } };
  }), [list, roles, models, problems, pos, selected, onChange]);
  const edges = useMemo<LinkEdge[]>(() => {
    const name = (uid: string) => tr(stages.find((s) => s.uid === uid)?.name) || uid;
    return links.map((l) => ({ id: l.id, source: l.from, target: l.to, type: "link", focusable: false, markerEnd: { type: MarkerType.ArrowClosed, color: "var(--line-strong)" }, data: { label: tx("Disconnect {0} from {1}", name(l.to), name(l.from)) } }));
  }, [links, stages]);

  // All stages stay in view, also when the canvas gets another size, until the person moves it.
  const box = useRef<HTMLDivElement>(null);
  const moved = useRef(false);
  useEffect(() => {
    if (moved.current) return;
    const t = setTimeout(() => void flow.fitView(FIT), 30);
    return () => clearTimeout(t);
  }, [list.length, flow]);
  useEffect(() => {
    if (!box.current) return;
    const ro = new ResizeObserver(() => { if (!moved.current) requestAnimationFrame(() => void flow.fitView(FIT)); });
    ro.observe(box.current);
    return () => ro.disconnect();
  }, [flow]);
  const cut = useMemo(() => (onChange ? (from: string, to: string) => onChange(disconnect(stages, from, to)) : null), [onChange, stages]);

  return (
    <Cut.Provider value={cut}>
      <div ref={box} className="h-full" onKeyDown={(e) => {
        const el = (e.target as HTMLElement).closest<HTMLElement>(".react-flow__node");
        if (el?.dataset.id && e.target === el && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); onSelect(el.dataset.id); }
      }}>
        <ReactFlow nodes={nodes} edges={edges} nodeTypes={nodeTypes} edgeTypes={edgeTypes} onNodeClick={(_, n) => onSelect(n.id)} onPaneClick={() => onSelect(undefined)}
          onConnect={(c) => {
            const why = cannotConnect(stages, c.source, c.target);
            if (why) toast.error(why);
            else onChange?.(connect(stages, c.source, c.target));
          }}
          nodesDraggable={false} nodesConnectable={!!onChange} edgesFocusable={false} deleteKeyCode={null} minZoom={0.2} maxZoom={1.5} fitView fitViewOptions={FIT} onMoveStart={(e) => { if (e) moved.current = true; }}
          aria-label={tx("Stages as a graph. The list shows the same and can do the same.")}>
          <Background gap={24} size={1} />
          <Controls showInteractive={false} fitViewOptions={FIT} onFitView={() => { moved.current = false; }} className="overflow-hidden rounded-md border border-line-strong [&_button]:flex! [&_button]:size-6.5! [&_button]:items-center! [&_button]:justify-center! [&_button]:border-b! [&_button]:border-line! [&_button]:bg-surface! [&_button:hover]:bg-hover! [&_svg]:size-3! [&_svg]:fill-ink-2!" />
          {list.length > 8 && <MiniMap pannable zoomable className="max-md:hidden" style={{ width: 168, height: 100 }} nodeColor="var(--line-strong)" />}
        </ReactFlow>
      </div>
    </Cut.Provider>
  );
}
