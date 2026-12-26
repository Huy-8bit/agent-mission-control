import type { Agent, Graph, Session, Task } from "@/api/types";
import { shortId } from "@/lib/format";
import { tx } from "@/lib/i18n";
import { statusMeta } from "@/lib/status";

export const GROUPS = ["task", "workspace", "status"] as const;
export type GroupBy = (typeof GROUPS)[number];
export type Group = { id: string; kind: GroupBy | "session"; label: string; order: number };

export const agentLabel = (a: Pick<Agent, "name" | "agent_type" | "is_main" | "id">) => a.name ?? a.agent_type ?? (a.is_main ? tx("Main agent") : tx("Agent {0}", shortId(a.id)));
export const sessionLabel = (s: Pick<Session, "title" | "external_id">) => s.title ?? tx("Session {0}", shortId(s.external_id));

/** Not finished as far as anybody knows. An agent of unknown status is not shown as working. */
export const isWorking = (a: Pick<Agent, "status" | "ended_at">) => !a.ended_at && (a.status === "RUNNING" || a.status === "IDLE");

const STATUS_ORDER = ["RUNNING", "IDLE", "FAILED", "DENIED", "UNKNOWN", "CANCELLED", "COMPLETED"];

export type Place = { session?: Session; task?: Task };
/** Where an agent belongs. Most agents have no task of their own; then it is the task of their session. */
export function placesOf(g: Graph): (a: Agent) => Place {
  const sessions = new Map(g.sessions.map((s) => [s.id, s]));
  const tasks = new Map(g.tasks.map((t) => [t.id, t]));
  return (a) => {
    const session = sessions.get(a.session_id);
    return { session, task: tasks.get(a.task_id ?? "") ?? tasks.get(session?.task_ids[0] ?? "") };
  };
}

/** Work without a task is grouped by its session, so that it is never mixed with other work. */
export function groupOf(a: Agent, p: Place, by: GroupBy): Group {
  if (by === "status") return { id: a.status, kind: "status", label: statusMeta(a.status).label, order: (STATUS_ORDER.indexOf(a.status) + 1) || 99 };
  if (by === "workspace") return { id: p.session?.workspace.id ?? "", kind: "workspace", label: p.session?.workspace.name ?? tx("Unknown workspace"), order: 0 };
  if (p.task) return { id: p.task.id, kind: "task", label: p.task.title, order: 0 };
  return { id: a.session_id, kind: "session", label: p.session ? sessionLabel(p.session) : tx("Session {0}", shortId(a.session_id)), order: 1 };
}

export type AgentFilter = { q?: string; statuses?: readonly string[]; provider?: string; session?: string; task?: string };
/** Null: no filter is set. */
export function matchAgents(g: Graph, f: AgentFilter): ReadonlySet<string> | null {
  const needle = f.q?.trim().toLowerCase();
  if (!needle && !f.statuses?.length && !f.provider) return null;
  const place = placesOf(g);
  return new Set(g.agents.filter((a) => {
    if (f.statuses?.length && !f.statuses.includes(a.status)) return false;
    if (f.provider && a.provider !== f.provider) return false;
    if (!needle) return true;
    const p = place(a);
    return [agentLabel(a), a.agent_type, a.role, a.description, a.activity, a.model, a.id, p.task?.title, p.session?.title].join(" ").toLowerCase().includes(needle);
  }).map((a) => a.id));
}
