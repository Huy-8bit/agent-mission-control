import { useState } from "react";
import { useNavigate } from "react-router";
import { useGraph, useTimeline } from "@/api/queries";
import { Gate } from "@/components/states";
import { useTo } from "@/lib/nav";
import { AgentGraph } from "../graph/agent-graph";
import { TraceViewer } from "../trace/trace-viewer";
import { AgentDrawer } from "./agent-detail";

type Scope = { session_id?: string; task_id?: string };

export function GraphPanel({ scope }: { scope: Scope }) {
  const q = useGraph(scope);
  const [agent, setAgent] = useState<string>();
  const navigate = useNavigate();
  const to = useTo();
  return (
    <div className="h-full">
      <Gate q={q}>{(g) => <AgentGraph graph={g} selected={agent} onSelect={(s) => { if (s?.kind === "session" && !scope.session_id) void navigate(to(`/sessions/${s.id}`)); else setAgent(s?.kind === "agent" ? s.id : undefined); }} />}</Gate>
      <AgentDrawer id={agent} onClose={() => setAgent(undefined)} onAgent={setAgent} hideSession={!!scope.session_id} />
    </div>
  );
}

export function TimelinePanel({ scope }: { scope: Scope }) {
  const q = useTimeline(scope);
  return <Gate q={q}>{(t) => <TraceViewer spans={t.spans} truncated={t.truncated} />}</Gate>;
}
