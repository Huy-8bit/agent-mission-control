import { importRows, useMore, useWriting, type Change, type Preview } from "@/api/knowledge";
import { Button } from "@/components/ui/button";
import { tr, tx } from "@/lib/i18n";
import { Alert, More, Tag } from "./parts";
import { lookedText, reasonText } from "./words";

const FILE: Record<Preview["files"][number]["action"], string> = { create: tx("New"), same: tx("Same already"), skip: tx("Stays as it is"), replace: tx("Will be replaced"), copy: tx("Added as a copy"), refused: tx("Refused") };
const SOURCE: Record<Preview["sources"][number]["action"], string> = { add: tx("New source"), same: tx("Listed already"), update: tx("Note and title updated") };
type Action = Preview["files"][number]["action"];
const WRITES = ["create", "replace", "copy"] as const;
const writes = (p: Preview) => WRITES.some((a) => (p.counts[a] ?? 0) > 0) || p.sources.some((s) => s.action !== "same");

/** Only while the import is under way, so that nobody asks before. */
function Writing({ workspaceId, name, p }: { workspaceId: string; name: string; p: Preview }) {
  const c = useWriting(workspaceId, name, p.folder, true);
  const planned = WRITES.reduce((n, a) => n + (p.counts[a] ?? 0), 0);
  return <p role="status" className="tnum text-sm text-ink-2">{(c && lookedText(c)) ?? tx("Files to write: {0}", planned)}</p>;
}

export function ImportPreview({ id, name, workspaceId, preview: p, busy, onImport }: { id: string; name: string; workspaceId: string; preview: Preview; busy: boolean; onImport: () => void }) {
  const files = useMore<{ path: string; to: string | null; action: Action | null; reason: string | null }>(["import", id, "plan", p.digest], p.files, p.files_total ?? p.files.length,
    (after, signal) => importRows(id, { part: "plan", digest: p.digest, after }, signal));
  return (
    <section aria-label={tx("Preview of the import")} className="space-y-3 border-t pt-3">
      {p.problems.map((x) => <Alert key={x}>{tr(x)}</Alert>)}
      <div className="rounded-md border">
        <h3 className="border-b bg-bg px-3 py-1.5 text-sm font-semibold [overflow-wrap:anywhere]">{tx("Files in {0}", p.folder)}</h3>
        <p className="tnum border-b px-3 py-1.5 text-sm text-ink-2">{(Object.keys(FILE) as Action[]).filter((a) => p.counts[a]).map((a) => `${FILE[a]}: ${p.counts[a]}`).join(" · ")}</p>
        <ul aria-label={tx("Files of the import")} className="max-h-[40vh] divide-y overflow-y-auto">
          {files.rows.map((f, i) => (
            <li key={i} className="flex flex-wrap items-center gap-2 px-3 py-1.5 text-sm">
              <span className="mono min-w-0 flex-1 basis-40 [overflow-wrap:anywhere]">{f.path}{f.to && f.to !== f.path && <span className="text-ink-3"> → {f.to}</span>}</span>
              {f.action && <Tag className={f.action === "replace" ? "bg-warn-soft text-ink" : f.action === "refused" ? "bg-err-soft text-err" : undefined}>{FILE[f.action]}</Tag>}
              {f.reason && <span className="basis-full text-xs text-ink-3">{reasonText(f.reason)}</span>}
            </li>
          ))}
        </ul>
        <More list={files} />
      </div>
      <div className="rounded-md border">
        <h3 className="border-b bg-bg px-3 py-1.5 text-sm font-semibold">{tx("Sources")}</h3>
        <ul className="max-h-[40vh] divide-y overflow-y-auto">
          {p.sources.map((s) => (
            <li key={s.path} className="space-y-0.5 px-3 py-1.5 text-sm [overflow-wrap:anywhere]">
              <p className="flex flex-wrap items-center gap-2"><span className="mono min-w-0">{s.path}</span><Tag>{SOURCE[s.action]}</Tag>{s.first && <Tag>{tx("Read first")}</Tag>}</p>
              {(s.title || s.about || s.group) && <p className="text-ink-2">{[s.title, s.about, s.group].filter(Boolean).join(" · ")}</p>}
            </li>
          ))}
        </ul>
      </div>
      <div className="flex flex-wrap items-center justify-end gap-2">
        {writes(p) ? <>{busy ? <Writing workspaceId={workspaceId} name={name} p={p} /> : <p className="text-sm text-ink-3">{tx("Nothing is written before you press Import.")}</p>}<Button variant="primary" disabled={busy} onClick={onImport}>{busy ? tx("Importing…") : tx("Import now")}</Button></>
          : <p className="text-sm text-ink-2">{tx("Nothing would change.")}</p>}
      </div>
    </section>
  );
}

export function ImportResult({ change: c, onDone }: { change: Change; onDone: () => void }) {
  return (
    <div className="space-y-3">
      {c.status === "FAILED" ? <Alert>{tr(c.error) ?? tx("The import failed.")}</Alert>
        : <p role="status" className="rounded-md bg-ok-soft px-3 py-2 text-sm">{c.status === "APPLIED" ? tx("Imported: {0} new, {1} replaced. You can undo it in the history.", c.created, c.replaced) : tx("The files are being written. The history shows when it is done.")}</p>}
      <div className="flex justify-end"><Button onClick={onDone}>{tx("Done")}</Button></div>
    </div>
  );
}
