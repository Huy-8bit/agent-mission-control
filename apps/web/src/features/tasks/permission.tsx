import { CircleAlert, CircleCheck, Clock, LoaderCircle, ShieldAlert, ShieldCheck } from "lucide-react";
import { useRef, useState } from "react";
import { errorText, useChangePermission, useIsAdmin } from "@/api/queries";
import type { PermissionChange, PermissionMode, PermissionState, TaskDetail } from "@/api/types";
import { Unknown } from "@/components/status";
import { Button } from "@/components/ui/button";
import { Dialog } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { ms } from "@/lib/format";
import { useNow } from "@/lib/hooks";
import { tr, tx } from "@/lib/i18n";
import { ModePicker } from "./exec-fields";
import { modeName } from "./permission-log";

/** What a change does at this moment. Said before the choice. */
export function effectText(p: Pick<PermissionState, "effect" | "reason">, run?: string): string {
  const queued = run === "QUEUED";
  if (p.effect === "now") {
    return queued ? tx("The run has not started yet. It starts with the new mode.")
      : tx("Applies at once to the running agent and its sub-agents. Requests that wait for your answer now are taken back; the agent asks again if it still needs to.");
  }
  // The server's sentence says why and from when. An agent that works keeps what it has.
  return [run && !queued && tx("The agent that runs now keeps its mode."), tr(p.reason) || tx("The new mode applies from the next run.")].filter(Boolean).join(" ");
}

/** modes[0] is the most careful one. Every other one gets a word of warning. */
export function LooserWarning({ modes, mode, className }: { modes: PermissionMode[]; mode: string; className?: string }) {
  const first = modes[0];
  if (!first || mode === first.id) return null;
  return (
    <p role="note" className={cn("flex items-start gap-2 rounded-md border border-warn/50 bg-warn-soft px-2.5 py-2 text-sm text-ink", className)}>
      <ShieldAlert className="mt-0.5 size-3.5 shrink-0 text-warn" aria-hidden />
      <span className="min-w-0 [overflow-wrap:anywhere]">{tx("This is not the most careful mode in the list. Read what the agent may do without asking.")}</span>
    </p>
  );
}

const RECENT = 10 * 60_000;

/**
 * The latest change, while it still says something about the mode: it waits, it did not happen, or it is yet to come.
 * A mode that came with one message says something only while that run goes on.
 */
function useShownChange(t: TaskDetail): PermissionChange | undefined {
  const now = useNow();
  if (t.permission?.pending) return t.permission.pending;
  const c = t.permission_changes.find((x) => !x.one_run || (!!x.execution_id && x.execution_id === t.active_execution_id));
  if (!c || c.status === "PENDING") return undefined;
  if (c.one_run) return c;
  if (c.status === "APPLIED") return now - (ms(c.resolved_at ?? c.requested_at) ?? 0) < RECENT ? c : undefined;
  return t.executions.some((x) => (ms(x.requested_at) ?? 0) > (ms(c.requested_at) ?? 0)) ? undefined : c;
}

/** The permission mode of the task, what became of the last change, and the way to change it. */
export function PermissionControl({ task }: { task: TaskDetail }) {
  const admin = useIsAdmin();
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const change = useShownChange(task);
  const p = task.permission;
  if (!p) return null;
  const pending = !!p.pending;
  const close = () => {
    setOpen(false);
    // The dialog has no trigger of its own to go back to.
    setTimeout(() => button.current?.focus());
  };
  return (
    <div className="flex max-w-full min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-sm">
      <span className="flex min-w-0 items-center gap-1.5">
        <ShieldCheck className="size-3.5 shrink-0 text-ink-3" aria-hidden />
        <span className="shrink-0 text-ink-3">{tx("Permission mode")}:</span>
        {p.mode ? <span className="min-w-0 font-medium [overflow-wrap:anywhere]" title={tr(p.modes.find((m) => m.id === p.mode)?.description) ?? undefined}>{modeName(p.modes, p.mode)}</span> : <Unknown why={tx("The mode of this task is not known.")} />}
      </span>
      {p.next_mode && !(change?.status === "NEXT_RUN" && change.to_mode === p.next_mode) && <span className="min-w-0 text-ink-2 [overflow-wrap:anywhere]">{tx("Next run: {0}", modeName(p.modes, p.next_mode))}</span>}
      {admin && p.modes.length > 1 && (
        // aria-disabled keeps it reachable by keyboard, where the reason is read next to it.
        <Button ref={button} size="sm" aria-haspopup="dialog" aria-disabled={pending} className={cn(pending && "opacity-50")} onClick={() => !pending && setOpen(true)}>{tx("Change mode")}</Button>
      )}
      <div role="status" className="min-w-0 basis-full empty:hidden">{change && <Outcome c={change} modes={p.modes} />}</div>
      {open && <ModeDialog task={task} p={p} onClose={close} />}
    </div>
  );
}

function Outcome({ c, modes }: { c: PermissionChange; modes: PermissionMode[] }) {
  const to = modeName(modes, c.to_mode);
  const [Icon, cls, text] = c.status === "PENDING" ? [LoaderCircle, "text-run", tx("Waiting for the agent's program to confirm “{0}”.", to)] as const
    : c.status === "FAILED" ? [CircleAlert, "text-err", c.error ? tx("Not changed to “{0}”: {1}", to, tr(c.error)) : tx("Not changed to “{0}”. No reason was given.", to)] as const
    : c.one_run ? [Clock, "text-ink-2", tx("“{0}” is for this run only.", to)] as const
    : c.status === "NEXT_RUN" ? [Clock, "text-ink-2", tx("“{0}” applies from the next run.", to)] as const
    : [CircleCheck, "text-ok", tx("The mode is now “{0}”.", to)] as const;
  return (
    <p className="flex items-start gap-1.5">
      <Icon className={cn("mt-0.5 size-3.5 shrink-0", cls, c.status === "PENDING" && "animate-spin motion-reduce:animate-none")} aria-hidden />
      <span className={cn("min-w-0 [overflow-wrap:anywhere]", c.status === "FAILED" && "text-err")}>{text}{c.withdrawn > 0 && ` ${tx("Waiting requests taken back: {0}", c.withdrawn)}`}</span>
    </p>
  );
}

function ModeDialog({ task, p, onClose }: { task: TaskDetail; p: PermissionState; onClose: () => void }) {
  const send = useChangePermission();
  const [chosen, setChosen] = useState(p.mode ?? "");
  const run = task.executions.find((x) => x.id === task.active_execution_id)?.status;
  // Where the next run has another mode, choosing the present one takes that back.
  const same = chosen === p.mode && !p.next_mode;
  const blocked = !chosen || same || !!p.pending || send.isPending;
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()} title={tx("Change permission mode")}
      description={<>{effectText(p, run)}{task.workflow && ` ${p.effect === "now" && run !== "QUEUED" ? tx("The other stages of this task change once the running agent has confirmed it.") : tx("This covers every stage of this task.")}`}</>}
      footer={<>
        <Button onClick={onClose}>{tx("Cancel")}</Button>
        <Button variant="primary" disabled={blocked} onClick={() => send.mutate({ id: task.id, permission_mode: chosen }, { onSuccess: onClose })}>
          {send.isPending && <LoaderCircle className="animate-spin motion-reduce:animate-none" />}{send.isPending ? tx("Sending") : p.effect === "now" ? tx("Change now") : tx("Use from the next run")}
        </Button>
      </>}>
      <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); if (!blocked) send.mutate({ id: task.id, permission_mode: chosen }, { onSuccess: onClose }); }}
        onKeyDown={(e) => { if (e.key === "Enter" && e.target instanceof HTMLInputElement) { e.preventDefault(); e.currentTarget.requestSubmit(); } }}>
        <ModePicker modes={p.modes} value={chosen} current={p.mode} autoFocus onChange={(v) => { setChosen(v); send.reset(); }} />
        {chosen && chosen !== p.mode && <LooserWarning modes={p.modes} mode={chosen} />}
        {p.pending && <p className="text-sm text-ink-2">{tx("Another change waits for confirmation.")}</p>}
        {send.isError && <p role="alert" className="text-sm text-err [overflow-wrap:anywhere]">{errorText(send.error)}</p>}
      </form>
    </Dialog>
  );
}
