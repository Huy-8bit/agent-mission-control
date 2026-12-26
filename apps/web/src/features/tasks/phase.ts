import type { TaskDetail } from "@/api/types";
import type { Phase } from "../panels/steps";

export function phaseOf(t: TaskDetail): Phase {
  const x = t.executions.find((e) => e.id === t.active_execution_id);
  if (x) return x.status === "QUEUED" || x.status === "DISPATCHED" ? "waiting" : "live";
  if (t.sessions.some((s) => s.status === "ACTIVE" || s.status === "WAITING_FOR_APPROVAL")) return "live";
  return t.sessions.some((s) => s.status === "IDLE") ? "idle" : "over";
}
