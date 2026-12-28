import { useMutation } from "@tanstack/react-query";
import { Download, ShieldCheck } from "lucide-react";
import { useState } from "react";
import { exportProfile, type ExportInclude } from "@/api/transfer";
import { errorText, useWorkspaces } from "@/api/queries";
import { Section } from "@/components/layout";
import { ErrorState, RowSkeleton } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Checkbox, Segmented } from "@/components/ui/controls";
import { download } from "@/features/library/transfer";
import { tx } from "@/lib/i18n";
import { workspaceName } from "@/lib/nav";
import { setupName } from "./file";
import { KnowledgeNote } from "./knowledge-note";

const KINDS: { id: keyof ExportInclude; label: string; hint: string }[] = [
  { id: "roles", label: tx("Agents"), hint: tx("Instructions, tools and models") },
  { id: "workflows", label: tx("Workflows"), hint: tx("Their steps") },
  { id: "workspaces", label: tx("Workspaces"), hint: tx("Rules, lists of documents and settings") },
  { id: "projects", label: tx("Projects"), hint: tx("Folders, rules, models and the usual workflow") },
  { id: "settings", label: tx("Settings"), hint: tx("How many tasks run, how long they wait and what you are told about") },
];

export function Row({ checked, onChange, label, hint }: { checked: boolean; onChange: (v: boolean) => void; label: string; hint?: string }) {
  return (
    <label className="flex cursor-pointer items-start gap-2.5 px-3 py-2 hover:bg-hover">
      <Checkbox className="mt-0.5" checked={checked} onCheckedChange={(v) => onChange(v === true)} />
      <span className="min-w-0 [overflow-wrap:anywhere]"><span className="block font-medium">{label}</span>{hint && <span className="block text-sm text-ink-3">{hint}</span>}</span>
    </label>
  );
}

export function ExportPanel() {
  const workspaces = useWorkspaces();
  const [include, setInclude] = useState<ExportInclude>({ roles: true, workflows: true, workspaces: true, projects: true, settings: true });
  const [only, setOnly] = useState(false);
  const [chosen, setChosen] = useState<string[]>([]);
  const scoped = include.workspaces || include.projects;
  const narrowed = scoped && only;
  const save = useMutation({
    mutationFn: async () => {
      const r = await exportProfile({ workspace_ids: narrowed ? chosen : null, include });
      const one = narrowed && chosen.length === 1 ? workspaces.data?.find((w) => w.id === chosen[0]) : undefined;
      const name = setupName(new Date(), one && workspaceName(one));
      download(name, JSON.stringify(r.file, null, 2) + "\n");
      return { name, redacted: r.redacted };
    },
  });
  const nothing = !Object.values(include).some(Boolean) || (narrowed && !chosen.length);
  // A changed choice makes the old message about another file.
  const change = (f: () => void) => { f(); save.reset(); };
  return (
    <div className="space-y-4">
      <div className="grid items-start gap-4 @min-[1000px]:grid-cols-2">
      <Section title={tx("What goes into the file")} flush>
        <fieldset className="divide-y">
          <legend className="sr-only">{tx("What goes into the file")}</legend>
          {KINDS.map((k) => <Row key={k.id} label={k.label} hint={k.hint} checked={include[k.id]} onChange={(v) => change(() => setInclude({ ...include, [k.id]: v }))} />)}
        </fieldset>
      </Section>
      {scoped && (
        <Section title={tx("Which workspaces")}>
          <Segmented label={tx("Which workspaces")} value={only ? "some" : "all"} onChange={(v) => change(() => setOnly(v === "some"))} options={[{ value: "all", label: tx("All") }, { value: "some", label: tx("Chosen ones") }]} />
          {only && (workspaces.data ? (
            <ul aria-label={tx("Workspaces to include")} className="mt-3 max-h-[50vh] divide-y overflow-y-auto rounded-md border">
              {workspaces.data.map((w) => <li key={w.id}><Row label={workspaceName(w)} checked={chosen.includes(w.id)} onChange={(v) => change(() => setChosen(v ? [...chosen, w.id] : chosen.filter((x) => x !== w.id)))} /></li>)}
            </ul>
          ) : workspaces.error ? <ErrorState error={workspaces.error} retry={() => void workspaces.refetch()} /> : <RowSkeleton rows={3} className="mt-3" />)}
        </Section>
      )}
      </div>
      <p className="flex items-start gap-2 text-sm text-ink-2"><ShieldCheck className="mt-0.5 size-4 shrink-0 text-ink-3" aria-hidden />{tx("Never in the file: tokens, the Telegram setup, sign-in data and documents. Text that looks like a secret is hidden.")}</p>
      <KnowledgeNote />
      <div className="flex flex-wrap items-center gap-3">
        <Button variant="primary" disabled={nothing || save.isPending} onClick={() => save.mutate()}><Download />{save.isPending ? tx("Preparing the file…") : tx("Download the file")}</Button>
        {nothing && <span className="text-sm text-ink-3">{tx("Choose at least one thing.")}</span>}
      </div>
      {save.error && <p role="alert" className="text-sm text-err [overflow-wrap:anywhere]">{errorText(save.error)}</p>}
      {save.data && (
        <div role="status" className="space-y-2 rounded-lg border bg-surface p-3 text-sm">
          <p className="font-medium [overflow-wrap:anywhere]">{tx("Saved as {0}", save.data.name)}</p>
          {save.data.redacted.length ? (
            <>
              <p className="text-warn">{tx("These texts looked like secrets and were hidden in the file:")}</p>
              <ul aria-label={tx("Hidden texts")} className="max-h-60 space-y-1 overflow-y-auto">
                {save.data.redacted.map((r, i) => <li key={i} className="[overflow-wrap:anywhere]"><span className="font-medium">{r.where}</span> <span className="text-ink-3">{r.detail}</span></li>)}
              </ul>
            </>
          ) : <p className="text-ink-2">{tx("Nothing had to be hidden.")}</p>}
        </div>
      )}
    </div>
  );
}
