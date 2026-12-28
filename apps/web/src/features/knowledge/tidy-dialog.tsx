import { useMutation, useQueryClient } from "@tanstack/react-query";
import { LoaderCircle, Undo2 } from "lucide-react";
import { Link } from "react-router";
import { ApiError } from "@/api/client";
import { applyTidy, tidyStep, useStale, useTidy, useUndo, type Tidy } from "@/api/knowledge";
import { errorText, useIsAdmin } from "@/api/queries";
import { Gate } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Dialog } from "@/components/ui/overlay";
import { formatBytes } from "@/lib/format";
import { useFilters } from "@/lib/hooks";
import { tr, tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { Alert, LeftOut } from "./parts";
import { Proposal } from "./proposal";
import { filesText } from "./words";

/** One proposal, from the list of files to the undo. It is in the address, so it can be closed and opened again. */
export function TidyDialog() {
  const { get, set } = useFilters();
  const id = get("tidy");
  const q = useTidy(id);
  if (!id) return null;
  return (
    <Dialog open onOpenChange={(v) => !v && set({ tidy: null })} title={tx("Tidy with AI")} description={q.data && <span className="mono block [overflow-wrap:anywhere]">{q.data.path}</span>} className="w-[min(96vw,1400px)]">
      <Gate q={q}>{(t) => <Steps key={t.id} t={t} />}</Gate>
    </Dialog>
  );
}

function Steps({ t }: { t: Tidy }) {
  const admin = useIsAdmin();
  const to = useTo();
  const qc = useQueryClient();
  const stale = useStale();
  const step = useMutation({
    mutationFn: (what: "start" | "discard" | "apply") => (what === "apply" ? applyTidy(t.id, t.digest ?? "") : tidyStep(t.id, what)),
    onSuccess: (r) => { qc.setQueryData(["knowledge", { tidy_id: t.id }], r); },
    onSettled: stale,
  });
  const undo = useUndo();
  const undoing = !!undo.data?.undoing;
  const changed = step.error instanceof ApiError && step.error.code === "changed";
  const button = (what: "start" | "discard" | "apply", label: string, primary?: boolean) => admin && <Button variant={primary ? "primary" : "default"} disabled={step.isPending} onClick={() => step.mutate(what)}>{label}</Button>;
  return (
    <div className="space-y-4">
      {undoing && <p role="status" className="rounded-md bg-hover px-3 py-2 text-sm">{tx("Undo asked. It happens when the machine answers.")}</p>}
      {step.error && <Alert>{changed ? tx("The files changed since this proposal, so nothing was applied. Discard it and start again.") : errorText(step.error)}</Alert>}
      {undo.error && <Alert>{errorText(undo.error)}</Alert>}

      {t.status === "PREPARED" && (
        <>
          <p role="status" className="rounded-md bg-hover px-3 py-2 text-sm">{tx("Nothing has been sent to an AI yet.")}</p>
          <section aria-label={tx("Would be sent to the AI")} className="rounded-md border">
            <h3 className="border-b bg-bg px-3 py-1.5 text-sm font-semibold">{tx("Would be sent to the AI")} ({filesText(t.files.length)}, {formatBytes(t.bytes)})</h3>
            <ul className="max-h-[40vh] divide-y overflow-y-auto">{t.files.map((f) => <li key={f.path} className="px-3 py-1 text-sm [overflow-wrap:anywhere]"><span className="mono">{f.path}</span>{f.title && <span className="text-ink-3"> · {f.title}</span>}</li>)}</ul>
          </section>
          <LeftOut excluded={t.excluded} title={tx("Not sent")} />
          {t.note && <p className="text-sm [overflow-wrap:anywhere]"><span className="text-ink-3">{tx("Your wish")}: </span>{t.note}</p>}
          <div className="flex flex-wrap justify-end gap-2">{button("discard", tx("Discard"))}{t.files.length > 0 && button("start", tx("Send to the AI"), true)}</div>
        </>
      )}

      {t.status === "RUNNING" && (
        <>
          <p role="status" className="flex items-center gap-2 text-sm"><LoaderCircle className="size-4 animate-spin motion-reduce:animate-none" aria-hidden />{tx("The AI is reading the documents. You can close this window and come back.")}</p>
          <div className="flex flex-wrap items-center justify-end gap-2">{t.task_id && <Link className="mr-auto text-sm text-accent hover:underline" to={to(`/tasks/${t.task_id}`)}>{tx("Open the task")}</Link>}{button("discard", tx("Discard"))}</div>
        </>
      )}

      {t.status === "FAILED" && (
        <>
          {t.unsure && <p role="status" className="rounded-md bg-warn-soft px-3 py-2 text-sm">{tx("The machine did not say whether it finished.")}</p>}
          <Alert>{tr(t.error) ?? tx("The AI gave no usable proposal.")}</Alert>
          <div className="flex justify-end gap-2">
            {button("discard", tx("Discard"))}
            {admin && t.unsure && t.change_id && !undoing && <Button disabled={undo.isPending} onClick={() => undo.mutate(t.change_id ?? "")}><Undo2 />{tx("Undo")}</Button>}
          </div>
        </>
      )}

      {t.proposal && ["READY", "APPLIED", "UNDONE"].includes(t.status) && <Proposal p={t.proposal} model={t.model} />}
      {t.status === "READY" && t.change_id && (
        <p role="status" className="flex items-center gap-2 text-sm"><LoaderCircle className="size-4 shrink-0 animate-spin motion-reduce:animate-none" aria-hidden />{tx("The files are being written. Nothing can be done until the machine answers.")}</p>
      )}
      {t.status === "READY" && !t.change_id && (
        <>
          <LeftOut excluded={t.excluded} title={tx("Not sent")} />
          <p className="text-sm text-ink-2">{tx("Nothing changes before you press Apply. The originals are kept, and you can undo.")}</p>
          <div className="flex flex-wrap justify-end gap-2">{button("discard", tx("Discard"))}{t.digest && button("apply", tx("Apply"), true)}</div>
        </>
      )}

      {t.status === "APPLIED" && (
        <div className="flex flex-wrap items-center gap-2 rounded-md bg-ok-soft px-3 py-2 text-sm">
          <p role="status" className="min-w-0 flex-1">{tx("Applied. The originals are kept.")}</p>
          {admin && t.change_id && !undoing && <Button disabled={undo.isPending} onClick={() => undo.mutate(t.change_id ?? "")}><Undo2 />{tx("Undo")}</Button>}
        </div>
      )}
      {t.status === "UNDONE" && <p role="status" className="rounded-md bg-hover px-3 py-2 text-sm">{tx("Undone. The files are as they were.")}</p>}
      {t.status === "DISCARDED" && <p role="status" className="rounded-md bg-hover px-3 py-2 text-sm">{tx("Discarded. Nothing was changed.")}</p>}
    </div>
  );
}
