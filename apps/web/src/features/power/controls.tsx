import { Moon, Power, RotateCw } from "lucide-react";
import { useState } from "react";
import { ApiError } from "@/api/client";
import { errorText, useCancelPower, useIsAdmin, useMachinePower, useRequestPower } from "@/api/queries";
import type { Machine, PowerAction, PowerRequest } from "@/api/types";
import { Disclosure } from "@/components/layout";
import { ErrorState, RowSkeleton } from "@/components/states";
import { StatusIcon } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/overlay";
import { tx } from "@/lib/i18n";
import { PowerWarning } from "./warning";
import { ACTIONS, actionName, confirmName, isOpen, outcome, reasonText, STATUS_ICON, viaName } from "./words";

const ICONS = { sleep: Moon, restart: RotateCw, shutdown: Power };

/** Sleep, restart and shut down of one machine, and who asked for it lately. */
export function PowerControls({ m }: { m: Machine }) {
  const q = useMachinePower(m.id);
  const admin = useIsAdmin();
  const cancel = useCancelPower();
  const [ask, setAsk] = useState<PowerAction>();
  const name = m.display_name || m.hostname;
  const p = q.data;
  const busy = !!(p?.active ?? m.power);
  const open = p?.active ?? m.power;
  return (
    <div role="group" aria-label={tx("Power of {0}", name)} className="mb-4 space-y-2 border-b pb-3">
      <h3 className="text-sm font-semibold">{tx("Power")}</h3>
      {!p ? (q.error ? <ErrorState className="py-3" error={q.error} retry={() => void q.refetch()} /> : <RowSkeleton rows={1} />) : <>
        {admin && p.actions.length > 0 && (
          <div className="flex flex-wrap gap-2">
            {ACTIONS.filter((a) => p.actions.includes(a)).map((a) => {
              const Icon = ICONS[a];
              // aria-disabled keeps the focus on the button when the dialog closes.
              return <Button key={a} variant={a === "sleep" ? "default" : "danger"} aria-disabled={busy} aria-label={`${actionName(a)}: ${name}`} onClick={() => !busy && setAsk(a)}><Icon />{actionName(a)}…</Button>;
            })}
          </div>
        )}
        {p.actions.length === 0 ? <p className="text-sm text-ink-2">{p.reason ? reasonText(p.reason) : tx("Nothing can be done with its power now.")}</p>
          : <p className="text-sm text-ink-3">{tx("For the whole computer. After sleep or shutdown it cannot be woken or switched on from here.")}
            {m.os === "darwin" && p.actions.some((a) => a !== "sleep") && <> {tx("On macOS, shutting down and restarting need a one-time permission on that computer (System Settings > Privacy & Security > Automation > System Events). Sleep needs none.")}</>}</p>}
        {open && (
          <p className="flex flex-wrap items-center gap-2 text-sm">
            <StatusIcon status={STATUS_ICON[open.status]} />{actionName(open.action)} · {outcome(open)}
            {admin && open.status !== "RUNNING" && <Button size="sm" disabled={cancel.isPending} aria-label={tx("Cancel: {0} of {1}", actionName(open.action), name)} onClick={() => cancel.mutate({ id: m.id, request_id: open.id })}>{tx("Cancel")}</Button>}
          </p>
        )}
        <History rows={p.recent.filter((r) => !isOpen(r))} />
      </>}
      {ask && <PowerDialog m={m} name={name} action={ask} onClose={() => setAsk(undefined)} />}
    </div>
  );
}

function History({ rows }: { rows: PowerRequest[] }) {
  if (!rows.length) return null;
  const line = (r: PowerRequest) => (
    <li key={r.id} className="flex items-start gap-2">
      <StatusIcon status={STATUS_ICON[r.status]} className="mt-0.5 shrink-0" />
      <span className="min-w-0 [overflow-wrap:anywhere]">
        <span className="font-medium">{actionName(r.action)}</span> · {outcome(r)}
        <span className="block text-ink-3">{tx("Asked by {0} through {1}", r.requested_by, viaName(r.via))} · <RelTime at={r.requested_at} className="tnum" /></span>
      </span>
    </li>
  );
  return (
    <div className="space-y-1.5 text-sm">
      <ul aria-label={tx("Latest power actions")}>{line(rows[0] as PowerRequest)}</ul>
      {rows.length > 1 && <Disclosure summary={tx("Earlier ({0})", rows.length - 1)}><ul className="space-y-1.5">{rows.slice(1).map(line)}</ul></Disclosure>}
    </div>
  );
}

function PowerDialog({ m, name, action, onClose }: { m: Machine; name: string; action: PowerAction; onClose: () => void }) {
  const q = useMachinePower(m.id, { fresh: true });
  const send = useRequestPower();
  // The list of an earlier look is never confirmed: wait for one that was read after the dialog opened.
  const p = q.isFetchedAfterMount ? q.data : undefined;
  // The runs as first shown. One that appears later is sent only after the person has seen it.
  const [shown, setShown] = useState<string[]>();
  const runs = p?.tasks.map((t) => t.execution_id) ?? [];
  if (p && !shown) setShown(runs);
  const added = !!shown && runs.some((id) => !shown.includes(id));
  const refused = send.error instanceof ApiError && send.error.code === "power_runs_changed";
  const changed = added || refused;
  const blocked = p && !send.isPending && !send.isSuccess && (p.active ? tx("Another power action is on its way for this machine.") : p.actions.includes(action) ? null : p.reason ? reasonText(p.reason) : tx("This machine cannot do that."));
  return (
    <ConfirmDialog open onOpenChange={(v) => !v && onClose()} danger={action !== "sleep"}
      title={{ sleep: tx("Put {0} to sleep?", name), restart: tx("Restart {0}?", name), shutdown: tx("Shut down {0}?", name) }[action]}
      confirmLabel={confirmName(action, name)} busy={!p || !shown || added || !!blocked || q.isFetching || !!q.error || send.isPending}
      onConfirm={() => shown && send.mutate({ id: m.id, action, execution_ids: shown }, { onSuccess: onClose })}>
      <div className="space-y-2.5">
        {changed && (
          <div role="alert" className="space-y-1.5 rounded-md bg-warn-soft p-2 text-ink">
            <p>{tx("The list of running tasks changed. Read it again and confirm once more.")}</p>
            {added && <Button size="sm" disabled={q.isFetching} onClick={() => { setShown(runs); send.reset(); }}>{tx("I have read the new list")}</Button>}
          </div>
        )}
        {send.error && !changed && <p role="alert" className="rounded-md bg-err-soft p-2 text-ink">{errorText(send.error)}</p>}
        {q.error ? <ErrorState className="py-3" error={q.error} retry={() => void q.refetch()} />
          : !p ? <RowSkeleton rows={3} />
          : blocked ? <p role="alert">{blocked}</p>
          : <PowerWarning action={action} delay={p.delay_sec} tasks={p.tasks.map((t) => ({ key: t.execution_id, task_id: t.task_id, title: t.title }))} sessions={p.sessions} />}
      </div>
    </ConfirmDialog>
  );
}
