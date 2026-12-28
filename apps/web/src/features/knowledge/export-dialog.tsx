import { Download, LoaderCircle } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { exportRows, exportUrl, forgetExport, makeExport, useExportJob, useMore, type Export } from "@/api/knowledge";
import { errorText } from "@/api/queries";
import type { Project, Workspace } from "@/api/types";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/controls";
import { Dialog } from "@/components/ui/overlay";
import { formatBytes } from "@/lib/format";
import { tr, tx } from "@/lib/i18n";
import { useMutation } from "@tanstack/react-query";
import { Alert, LeftOutList, More, type Paged } from "./parts";
import { doneText, Failure, Working } from "./progress";
import { documentsText, filesText } from "./words";

export function ExportDialog({ w, projects, onClose }: { w: Workspace; projects: Project[]; onClose: () => void }) {
  const [common, setCommon] = useState(!w.is_inbox);
  const [chosen, setChosen] = useState(() => new Set(projects.map((p) => p.id)));
  // The work on an export that nobody can reach any more is stopped.
  const running = useRef<string | undefined>(undefined);
  const gone = useRef(false);
  useEffect(() => {
    gone.current = false;
    return () => { gone.current = true; if (running.current) forgetExport(running.current); };
  }, []);
  const make = useMutation({
    mutationFn: async () => {
      const x = await makeExport({ workspace_id: w.id, include_workspace: common, project_ids: chosen.size === projects.length ? null : [...chosen] });
      if (x.state === "WORKING") { if (gone.current) forgetExport(x.id); else running.current = x.id; }
      return x;
    },
  });
  const stop = () => { if (make.data) forgetExport(make.data.id); running.current = undefined; make.reset(); };
  const choose = (id: string, on: boolean) => { make.reset(); const next = new Set(chosen); if (on) next.add(id); else next.delete(id); setChosen(next); };
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()} title={tx("Export documents")} description={tx("A zip that another machine can import. Secrets are left out.")} className="w-[min(96vw,800px)]">
      <div className="space-y-4">
        <fieldset className="space-y-1.5">
          <legend className="mb-1 text-sm font-medium text-ink-2">{tx("What goes into the zip")}</legend>
          {!w.is_inbox && <label className="flex items-center gap-2"><Checkbox checked={common} onCheckedChange={(v) => { make.reset(); setCommon(v === true); }} />{tx("Shared by the whole workspace")}</label>}
          {projects.map((p) => <label key={p.id} className="flex items-center gap-2"><Checkbox checked={chosen.has(p.id)} onCheckedChange={(v) => choose(p.id, v === true)} /><span className="min-w-0 [overflow-wrap:anywhere]">{tx("Project {0}", p.name)}</span></label>)}
        </fieldset>
        {make.error && <Failure error={make.error} />}
        {make.data ? <Job key={make.data.id} first={make.data} onStop={stop} onEnd={() => { running.current = undefined; }} /> : (
          <div className="flex justify-end">
            <Button variant="primary" disabled={make.isPending || (!common && !chosen.size)} onClick={() => make.mutate()}>
              {make.isPending && <LoaderCircle className="animate-spin motion-reduce:animate-none" />}{make.isPending ? tx("Collecting the files…") : tx("Collect the files")}
            </Button>
          </div>
        )}
      </div>
    </Dialog>
  );
}

function Job({ first, onStop, onEnd }: { first: Export; onStop: () => void; onEnd: () => void }) {
  const q = useExportJob(first);
  const x = q.data;
  const state = x.state;
  useEffect(() => { if (state === "READY") onEnd(); }, [state, onEnd]);
  if (state === "WORKING") {
    return (
      <div className="space-y-2">
        {q.error && <Alert>{errorText(q.error)}</Alert>}
        <Working label={tx("Collecting the files…")} detail={doneText(x)} done={x.done_bytes} total={x.total_bytes} onCancel={onStop} />
      </div>
    );
  }
  if (state === "FAILED") {
    return (
      <div className="space-y-2">
        <Alert>{tr(x.error) ?? tx("The export failed.")}</Alert>
        <div className="flex justify-end"><Button onClick={onStop}>{tx("Try again")}</Button></div>
      </div>
    );
  }
  return <Result x={x} />;
}

function Result({ x }: { x: Export }) {
  const excluded = useMore<{ path: string; reason: string | null; detail?: string | null }>(["export", x.id, "excluded"], x.excluded, x.excluded_total ?? x.excluded.length,
    (after, signal) => exportRows(x.id, { part: "excluded", after }, signal));
  const unscanned = useMore(["export", x.id, "unscanned"], x.unscanned, x.unscanned_total ?? x.unscanned.length,
    async (after, signal) => { const r = await exportRows(x.id, { part: "files", unscanned: true, after }, signal); return { items: r.items.map((f) => f.path), next: r.next }; });
  return (
    <div className="space-y-3">
      <p role="status" className="text-sm [overflow-wrap:anywhere]"><span className="mono">{x.name}</span>: {filesText(x.files)}, {formatBytes(x.bytes)}</p>
      <section aria-label={tx("In the zip")} className="rounded-md border">
        <h3 className="border-b bg-bg px-3 py-1.5 text-sm font-semibold">{tx("In the zip")}</h3>
        {!x.sources.length && <p className="px-3 py-2 text-sm text-ink-3">{tx("No source.")}</p>}
        <ul className="max-h-[40vh] divide-y overflow-y-auto">
          {x.sources.map((s) => (
            <li key={s.key} className="px-3 py-1.5 text-sm [overflow-wrap:anywhere]"><p className="font-medium">{s.title || s.about || s.key}</p><p className="text-ink-3">{s.scope === "workspace" ? tx("Workspace") : tx("Project {0}", s.project)} · {documentsText(s.files)}</p></li>
          ))}
        </ul>
      </section>
      <LeftOutList list={excluded} title={tx("Left out")} />
      <Unscanned list={unscanned} />
      <div className="flex justify-end">{x.files > 0 ? <Button variant="primary" asChild><a href={exportUrl(x.id)} download={x.name}><Download />{tx("Download the zip")}</a></Button> : <p className="text-sm text-ink-3">{tx("There is no file to download.")}</p>}</div>
    </div>
  );
}

export function Unscanned({ list }: { list: Paged<string> }) {
  if (!list.total) return null;
  return (
    <section aria-label={tx("Not searched for secrets")} className="rounded-md border">
      <h3 className="border-b bg-warn-soft px-3 py-1.5 text-sm font-semibold">{tx("Not searched for secrets")} ({list.total})</h3>
      <p className="px-3 py-1.5 text-sm text-ink-2">{tx("The content of these files could not be searched. Look at them yourself before you pass them on.")}</p>
      <ul className="mono max-h-[40vh] overflow-y-auto px-3 pb-2 [overflow-wrap:anywhere]">{list.rows.map((p, i) => <li key={i}>{p}</li>)}</ul>
      <More list={list} />
    </section>
  );
}
