import { useConversations, useMachinePower } from "@/api/queries";
import type { Approval, PowerAction } from "@/api/types";
import { ErrorState, RowSkeleton } from "@/components/states";
import { shortId } from "@/lib/format";
import { tx } from "@/lib/i18n";
import { PowerWarning } from "./warning";
import { ACTIONS, actionName, reasonText } from "./words";

const TOOL = "mcp__mission-control__power_machine";

/**
 * A request is shown in names only when it is the tool of the assistant, asked in one of its
 * conversations. Anything else stays as it is. `ready` is false until the card says by name
 * what a yes would do.
 */
export function usePowerAsk(a: Approval) {
  const candidate = a.tool_name === TOOL && ACTIONS.includes(a.input?.action as PowerAction);
  const conversations = useConversations(candidate);
  const power = candidate && !!a.task_id && !!conversations.data?.some((c) => c.id === a.task_id);
  const q = useMachinePower(power ? String(a.input?.machine_id ?? "") : undefined, { fresh: true });
  const ids = Array.isArray(a.input?.execution_ids) ? (a.input.execution_ids as unknown[]).map(String) : [];
  const p = q.data;
  const known = new Map(p ? [...p.recent.flatMap((r) => r.tasks), ...(p.active?.tasks ?? []), ...p.tasks].map((t) => [t.execution_id, t]) : []);
  // Before the conversations are read nobody can tell which card this is. A run that ended
  // meanwhile has no name here; the card says so, and it does not stand in the way of a yes.
  const ready = !candidate || (!!conversations.data && (!power || !!p));
  return { power, ready, q, ids, known };
}

/** The request of the assistant in names: which machine, what, and which tasks. */
export function PowerAsk({ a, ask }: { a: Approval; ask: ReturnType<typeof usePowerAsk> }) {
  const action = a.input?.action as PowerAction;
  const { q, ids, known } = ask;
  const p = q.data;
  if (!p) return q.error ? <ErrorState className="py-3" error={q.error} retry={() => void q.refetch()} /> : <RowSkeleton rows={3} />;
  const tasks = ids.map((x) => {
    const t = known.get(x);
    return { key: x, task_id: t?.task_id, title: t?.title ?? tx("A run that is not active any more ({0})", shortId(x)) };
  });
  const pending = a.status === "PENDING";
  const more = pending && p.tasks.some((t) => !ids.includes(t.execution_id));
  return (
    <div className="space-y-2.5 text-sm text-ink-2 [overflow-wrap:anywhere]">
      <p className="text-base font-semibold text-ink">{actionName(action)} · {p.machine_name}</p>
      {pending && !p.actions.includes(action) && <p role="note" className="rounded-md bg-warn-soft p-2 text-ink">{p.reason ? reasonText(p.reason) : tx("This machine cannot do that.")}</p>}
      {more && <p role="note" className="rounded-md bg-warn-soft p-2 text-ink">{tx("More tasks run there now than the assistant saw, so a yes would be refused. Ask the assistant again.")}</p>}
      {/* Sessions are those of this moment; after the answer they would say nothing. */}
      <PowerWarning action={action} delay={pending ? p.delay_sec : undefined} tasks={tasks} sessions={pending ? p.sessions : []} />
    </div>
  );
}
