import { useMemo } from "react";
import { useApprovals, type ScopeIds, type Where } from "@/api/queries";
import type { Agent } from "@/api/types";
import { Status } from "@/components/status";
import { isWorking } from "./model";

/** Agents that wait for the answer of a person to a permission request. */
export function useWaitingAgents(scope: ScopeIds & Where): ReadonlySet<string> {
  const { rows } = useApprovals({ ...scope, status: "PENDING" });
  return useMemo(() => new Set(rows.flatMap((a) => a.agent_id ?? [])), [rows]);
}

/** An agent that waits for permission reports that it runs. What it waits for is the more useful half. */
export const agentStatus = (a: Pick<Agent, "id" | "status" | "ended_at">, waiting: ReadonlySet<string>): string => (waiting.has(a.id) && isWorking(a) ? "WAITING_FOR_APPROVAL" : a.status);

export function AgentStatus({ a, waiting }: { a: Agent; waiting: ReadonlySet<string> }) {
  const status = agentStatus(a, waiting);
  return <Status status={status} basis={status === a.status ? a.status_basis : "reported"} />;
}
