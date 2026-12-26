import { eventLabel } from "@/lib/status";
import type { AmcEvent } from "@/api/types";

export type LocalFilter = { workspace_id?: string; session_id?: string; agent_id?: string; task_id?: string; correlation_id?: string; type?: string; severity?: string; q?: string };

/** The same meaning as the parameters of GET /events, applied to events that are already here. */
export function filterEvents(events: readonly AmcEvent[], f: LocalFilter): AmcEvent[] {
  const types = f.type?.split(",").filter(Boolean) ?? [];
  const severities = f.severity?.split(",").filter(Boolean) ?? [];
  const q = f.q?.trim().toLowerCase();
  return events.filter((e) => {
    if (f.workspace_id && e.workspace_id !== f.workspace_id) return false;
    if (f.session_id && e.session_id !== f.session_id) return false;
    if (f.agent_id && e.agent_id !== f.agent_id) return false;
    if (f.task_id && e.task_id !== f.task_id) return false;
    if (f.correlation_id && e.correlation_id !== f.correlation_id) return false;
    if (severities.length && !severities.includes(e.severity)) return false;
    if (types.length && !types.some((t) => (t.endsWith(".*") ? e.event_type.startsWith(t.slice(0, -1)) : e.event_type === t))) return false;
    if (q && ![e.summary, e.event_type, eventLabel(e.event_type), e.agent_name, e.session_title, e.event_id].some((x) => x?.toLowerCase().includes(q))) return false;
    return true;
  });
}
