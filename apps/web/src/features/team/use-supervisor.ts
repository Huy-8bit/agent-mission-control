import { useGraph, useTask } from "@/api/queries";
import type { Agent } from "@/api/types";
import { tx } from "@/lib/i18n";
import { agentLabel } from "../monitor/model";
import { supervises } from "./crew";

/** For the sessions of a task: whether the main agent there is its supervisor. */
export function useSupervisor(taskId: string | null | undefined): (session: string | null | undefined) => boolean {
  const id = taskId ?? undefined;
  const task = useTask(id).data;
  const graph = useGraph({ task_id: id }, !!id).data;
  return (session) => !!id && supervises(session, task?.executions ?? [], graph?.agents ?? []);
}

/** The name of an agent, where the main agent of a team is its supervisor. A name of its own stays. */
export const nameOf = (a: Pick<Agent, "name" | "agent_type" | "is_main" | "id">, lead: boolean) => (lead && a.is_main && (!a.name || a.name === "Main agent") ? tx("Supervisor") : agentLabel(a));
