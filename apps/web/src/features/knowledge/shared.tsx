import { Plus, Share2 } from "lucide-react";
import { useState } from "react";
import type { Scope, Source } from "@/api/knowledge";
import { errorText, useIsAdmin, useSaveWorkspace } from "@/api/queries";
import type { Workspace } from "@/api/types";
import { Section } from "@/components/layout";
import { Button } from "@/components/ui/button";
import { Field, Textarea } from "@/components/ui/input";
import { tx } from "@/lib/i18n";
import { Alert, Tag } from "./parts";
import { SourceList } from "./source-list";
import type { RowContext } from "./workspace";

/** What every project of the workspace has in common. */
export function Common({ w, scope, sources, ctx }: { w: Workspace; scope?: Scope; sources: Source[]; ctx: RowContext }) {
  const admin = useIsAdmin();
  const save = useSaveWorkspace();
  // Only what the person typed is kept here; otherwise the rules are those of the server.
  const [draft, setDraft] = useState<string | null>(null);
  const dirty = draft !== null && draft !== w.rules;
  const keep = (knowledge: Source[]) => save.mutate({ id: w.id, body: { knowledge } }, { onSuccess: () => ctx.saved() });
  return (
    <Section flush title={<span className="flex items-center gap-2"><Share2 className="size-4 shrink-0 text-ink-3" strokeWidth={1.75} aria-hidden />{tx("Shared by the whole workspace")}</span>}
      actions={<><Tag className="hidden sm:inline-flex">{tx("Workspace")}</Tag>{admin && <Button size="sm" onClick={() => ctx.add(w.id)}><Plus />{tx("Add")}</Button>}</>}>
      {save.error && <div className="p-3"><Alert>{errorText(save.error)}</Alert></div>}
      {!w.knowledge.length && <p className="px-3 py-3 text-sm text-ink-3">{tx("No shared document yet. Add the ones that every project needs, such as the guide of the whole system.")}</p>}
      {w.knowledge.length > 0 && !sources.length && <p className="px-3 py-3 text-sm text-ink-3">{tx("No source matches here.")}</p>}
      <SourceList sources={sources} entries={scope?.entries} editing={ctx.editing(w.id)} setEditing={(path) => ctx.edit(w.id, path)}
        actions={(k, entry) => ({
          ...ctx.read("workspace", w.id, scope, k, entry),
          busy: save.isPending,
          save: admin ? (next) => save.mutate({ id: w.id, body: { knowledge: w.knowledge.map((x) => (x.path === next.path ? next : x)) } }, { onSuccess: () => { ctx.edit(w.id, undefined); ctx.saved(); } }) : undefined,
          remove: admin ? () => keep(w.knowledge.filter((x) => x.path !== k.path)) : undefined,
        })} />
      <div className="space-y-2 border-t p-3">
        <Field label={tx("Rules")} help={tx("Every agent of this workspace gets them, for example what it must never do.")}>{(p) => <Textarea {...p} disabled={!admin} className="min-h-20" value={draft ?? w.rules} onChange={(e) => setDraft(e.target.value)} />}</Field>
        {admin && dirty && <div className="flex justify-end gap-2"><Button size="sm" variant="ghost" onClick={() => setDraft(null)}>{tx("Reset")}</Button><Button size="sm" variant="primary" disabled={save.isPending} onClick={() => save.mutate({ id: w.id, body: { rules: draft ?? "" } }, { onSuccess: () => setDraft(null) })}>{tx("Save")}</Button></div>}
      </div>
    </Section>
  );
}
