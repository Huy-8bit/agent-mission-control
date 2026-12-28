import { BookOpen, FileText, Folder, Pencil, Share2, Sparkles, Star, Trash2 } from "lucide-react";
import { useState } from "react";
import type { Entry, Source } from "@/api/knowledge";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/controls";
import { Field, Input, Textarea } from "@/components/ui/input";
import { ConfirmButton, Tip } from "@/components/ui/overlay";
import { tx } from "@/lib/i18n";
import { StateTag, Tag } from "./parts";
import { checkNotes, documentsText } from "./words";

export type RowActions = {
  open?: () => void; share?: () => void; tidy?: () => void; save?: (next: Source) => void; remove?: () => void; busy?: boolean;
};

/** One source: what it is, the last look at it, and what a person can do with it. */
export function SourceRow({ source: k, entry, editing, setEditing, actions: a }: { source: Source; entry?: Entry; editing: boolean; setEditing: (on: boolean) => void; actions: RowActions }) {
  const check = entry?.check;
  const Icon = check?.kind === "directory" ? Folder : check?.kind === "file" ? FileText : BookOpen;
  return (
    <li className="@container px-3 py-2">
      {/* The actions stand beside the source when the row is wide, else below it. */}
      <div className="flex flex-col gap-1.5 @min-[760px]:flex-row @min-[760px]:items-start @min-[760px]:gap-3">
      <div className="flex min-w-0 flex-1 items-start gap-2">
        <Icon className="mt-0.5 size-3.5 shrink-0 text-ink-3" aria-hidden />
        <div className="min-w-0 flex-1 space-y-0.5">
          {k.title && <p className="font-medium [overflow-wrap:anywhere]">{k.title}</p>}
          <p className="mono [overflow-wrap:anywhere]">{k.path}</p>
          <p className="text-sm text-ink-2 [overflow-wrap:anywhere]">{k.about || <span className="text-ink-3">{tx("No note. A short one helps the agent to choose.")}</span>}</p>
          <div className="flex flex-wrap items-center gap-1.5">
            <StateTag check={check} />
            {k.first && <Tag><Star aria-hidden />{tx("Read first")}</Tag>}
            <Tag>{check ? documentsText(check.documents) : tx("Documents: unknown")}{check?.truncated ? "+" : ""}</Tag>
            {check?.kind === "directory" && <Tag>{check.index ? tx("Has a table of contents") : tx("No table of contents")}</Tag>}
            {check && <span className="text-2xs text-ink-3">{tx("checked")} <RelTime at={check.checked_at} className="text-ink-3" /></span>}
          </div>
          {check && checkNotes(check).map((n) => <p key={n} className="text-xs text-ink-3 [overflow-wrap:anywhere]">{n}</p>)}
        </div>
      </div>
      <div className="flex shrink-0 flex-wrap items-center justify-end gap-1 empty:hidden @min-[760px]:max-w-[50%]">
        {a.open && <Button size="sm" aria-label={tx("Look inside {0}", k.path)} onClick={a.open}><BookOpen />{tx("Look inside")}</Button>}
        {a.tidy && <Button size="sm" variant="ghost" aria-label={tx("Tidy {0} with AI", k.path)} onClick={a.tidy}><Sparkles />{tx("Tidy with AI")}</Button>}
        {a.save && <Button size="sm" variant="ghost" aria-expanded={editing} aria-label={tx("Edit {0}", k.path)} onClick={() => setEditing(!editing)}><Pencil />{tx("Edit")}</Button>}
        {a.share && <Tip content={tx("Move to the shared documents of the workspace")}><Button size="sm" variant="ghost" disabled={a.busy} aria-label={tx("Share {0} with the whole workspace", k.path)} onClick={a.share}><Share2 />{tx("Share")}</Button></Tip>}
        {a.remove && <ConfirmButton size="sm" variant="ghost" disabled={a.busy} aria-label={tx("Remove {0}", k.path)} title={tx("Remove this source?")} confirmLabel={tx("Remove")} onConfirm={a.remove}
          body={<p className="[overflow-wrap:anywhere]">{tx("{0} is no longer named to the agents. The files stay on the machine.", k.path)}</p>}><Trash2 />{tx("Remove")}</ConfirmButton>}
      </div>
      </div>
      {editing && a.save && <EntryForm source={k} busy={a.busy} onCancel={() => setEditing(false)} onSave={a.save} />}
    </li>
  );
}

function EntryForm({ source, busy, onSave, onCancel }: { source: Source; busy?: boolean; onSave: (next: Source) => void; onCancel: () => void }) {
  const [x, setX] = useState({ title: source.title ?? "", about: source.about, group: source.group ?? "", first: !!source.first });
  return (
    <form aria-label={tx("Edit {0}", source.path)} className="mt-2 space-y-2 rounded-md border bg-bg p-3" onSubmit={(e) => { e.preventDefault(); onSave({ path: source.path, about: x.about.trim(), title: x.title.trim(), group: x.group.trim(), first: x.first }); }} onKeyDown={(e) => { if (e.key === "Escape") onCancel(); }}>
      <div className="grid gap-2 sm:grid-cols-2">
        <Field label={tx("Name of the source")}>{(p) => <Input {...p} autoFocus value={x.title} onChange={(e) => setX({ ...x, title: e.target.value })} />}</Field>
        <Field label={tx("Group")} help={tx("Sources of one group stand together.")}>{(p) => <Input {...p} value={x.group} onChange={(e) => setX({ ...x, group: e.target.value })} />}</Field>
      </div>
      <Field label={tx("Note")}>{(p) => <Textarea {...p} placeholder={tx("What it holds, when to read it")} value={x.about} onChange={(e) => setX({ ...x, about: e.target.value })} />}</Field>
      <label className="flex items-center gap-2 text-sm"><Checkbox checked={x.first} onCheckedChange={(v) => setX({ ...x, first: v === true })} />{tx("Agents read this first")}</label>
      <div className="flex justify-end gap-2"><Button size="sm" variant="ghost" onClick={onCancel}>{tx("Cancel")}</Button><Button size="sm" variant="primary" type="submit" disabled={busy}>{tx("Save")}</Button></div>
    </form>
  );
}
