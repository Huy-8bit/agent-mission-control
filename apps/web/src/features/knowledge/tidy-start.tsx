import { useMutation } from "@tanstack/react-query";
import { useState } from "react";
import { prepareTidy, useStale, type Target } from "@/api/knowledge";
import { errorText } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { Field, Textarea } from "@/components/ui/input";
import { Dialog } from "@/components/ui/overlay";
import { useFilters } from "@/lib/hooks";
import { lang, tx } from "@/lib/i18n";
import { Alert } from "./parts";

export type TidyDraft = { target: Target; path: string; machine_id: string; machine_name: string };

/** Asks for the wish. The texts are only collected: nothing goes to an AI yet. */
export function TidyStart({ draft, onClose }: { draft: TidyDraft; onClose: () => void }) {
  const [note, setNote] = useState("");
  const { set } = useFilters();
  const stale = useStale();
  const prepare = useMutation({
    mutationFn: () => prepareTidy({ target: draft.target, path: draft.path, machine_id: draft.machine_id, note: note.trim() || undefined, language: lang }),
    onSuccess: (t) => { void stale(); onClose(); set({ tidy: t.id }, { push: true }); },
  });
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()} title={tx("Tidy with AI")} description={tx("The AI proposes how to merge, split, rename and describe the documents. Nothing changes before you press Apply, and the originals are kept.")}>
      <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); prepare.mutate(); }}>
        <p className="mono [overflow-wrap:anywhere]">{draft.path} <span className="text-ink-3">({draft.machine_name})</span></p>
        <Field label={tx("Your wish (optional)")}>{(p) => <Textarea {...p} placeholder={tx("For example: group by topic, keep the file names short")} value={note} onChange={(e) => setNote(e.target.value)} />}</Field>
        {prepare.error && <Alert>{errorText(prepare.error)}</Alert>}
        <div className="flex justify-end"><Button type="submit" variant="primary" disabled={prepare.isPending}>{prepare.isPending ? tx("Collecting the files…") : tx("Show what would be sent")}</Button></div>
      </form>
    </Dialog>
  );
}
