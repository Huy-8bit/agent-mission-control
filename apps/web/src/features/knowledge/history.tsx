import { History as HistoryIcon, LoaderCircle, Sparkles, Undo2 } from "lucide-react";
import { useChanges, useTidies, useUndo, type Change, type Tidy } from "@/api/knowledge";
import { errorText, useIsAdmin } from "@/api/queries";
import { Gate } from "@/components/states";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { ConfirmButton } from "@/components/ui/overlay";
import { useFilters } from "@/lib/hooks";
import { tr, tx } from "@/lib/i18n";
import { Alert, Tag } from "./parts";
import { baseName } from "./paths";
import { CHANGE_STATUS, lookedText, TIDY_STATUS, underWay } from "./words";

const OPEN: Tidy["status"][] = ["PREPARED", "RUNNING", "READY", "FAILED"];

/** Proposals of an AI that still wait for the person. */
export function Proposals({ workspaceId }: { workspaceId: string }) {
  const { set } = useFilters();
  const q = useTidies(workspaceId);
  const open = q.data?.filter((t) => OPEN.includes(t.status)) ?? [];
  if (!open.length) return null;
  return (
    <section aria-label={tx("AI tidy proposals")} className="rounded-xl border bg-surface shadow-card">
      <h3 className="flex items-center gap-2 border-b px-4 py-2 font-semibold"><Sparkles className="size-4 text-ink-3" strokeWidth={1.75} aria-hidden />{tx("AI tidy proposals")}</h3>
      <ul className="divide-y">
        {open.map((t) => (
          <li key={t.id} className="flex flex-wrap items-center gap-2 px-4 py-2 text-sm">
            <span className="mono min-w-0 flex-1 basis-40 [overflow-wrap:anywhere]">{t.path}</span>
            <Tag>{TIDY_STATUS[t.status]}</Tag>
            <Button size="sm" aria-label={tx("Open the proposal for {0}", t.path)} onClick={() => set({ tidy: t.id }, { push: true })}>{tx("Open")}</Button>
          </li>
        ))}
      </ul>
    </section>
  );
}

export function History({ workspaceId }: { workspaceId: string }) {
  const q = useChanges(workspaceId);
  return (
    <section aria-label={tx("History of changes")} className="rounded-xl border bg-surface shadow-card">
      <h3 className="flex items-center gap-2 border-b px-4 py-2 font-semibold"><HistoryIcon className="size-4 text-ink-3" strokeWidth={1.75} aria-hidden />{tx("History of changes")}</h3>
      <Gate q={q} skeleton={<p role="status" className="px-4 py-3 text-sm text-ink-3">{tx("Loading")}</p>}>
        {(list) => (list.length ? <ul className="max-h-[70vh] divide-y overflow-y-auto">{list.map((c) => <Row key={c.id} c={c} />)}</ul>
          : <p className="px-4 py-3 text-sm text-ink-3">{tx("Nothing was imported or tidied yet. Changes that Mission Control makes to your files show here, and can be undone.")}</p>)}
      </Gate>
    </section>
  );
}

function Row({ c }: { c: Change }) {
  const admin = useIsAdmin();
  const undo = useUndo();
  return (
    <li className="space-y-1 px-4 py-2 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <Tag>{c.kind === "import" ? tx("Import") : tx("AI tidy")}</Tag>
        <span className="min-w-0 font-medium [overflow-wrap:anywhere]">{c.name || baseName(c.folder)}</span>
        <Tag className={c.undoing ? undefined : c.status === "FAILED" ? "bg-err-soft text-err" : c.status === "APPLIED" ? "bg-ok-soft text-ok" : undefined}>{c.undoing ? tx("Being undone") : CHANGE_STATUS[c.status]}</Tag>
        <RelTime at={c.created_at} />
        {underWay(c) && <LoaderCircle className="size-3.5 animate-spin text-ink-3 motion-reduce:animate-none" aria-hidden />}
        {admin && !c.undoing && (c.status === "APPLIED" || (c.status === "FAILED" && c.unsure)) && (
          <ConfirmButton size="sm" className="ml-auto" disabled={undo.isPending} title={tx("Undo this change?")} confirmLabel={tx("Undo")} onConfirm={() => undo.mutate(c.id)}
            body={<p className="[overflow-wrap:anywhere]">{tx("The files in {0} and the list of sources go back to how they were. It is refused if a file was changed since.", c.folder)}</p>}><Undo2 />{tx("Undo")}</ConfirmButton>
        )}
      </div>
      <p className="text-ink-3 [overflow-wrap:anywhere]"><span className="mono">{c.folder}</span> · {tx("{0} new, {1} replaced, {2} removed", c.created, c.replaced, c.deleted)}</p>
      {c.status === "APPLYING" && lookedText(c) && <p className="tnum text-ink-2">{lookedText(c)}</p>}
      {c.status === "FAILED" && c.unsure && <p className="text-ink-2">{tx("The machine did not say whether it finished.")}</p>}
      {c.error && <Alert>{tr(c.error)}</Alert>}
      {undo.error && <Alert>{errorText(undo.error)}</Alert>}
    </li>
  );
}
