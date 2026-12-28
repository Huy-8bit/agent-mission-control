import { useMutation } from "@tanstack/react-query";
import { LoaderCircle } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { applyImport, forgetImport, importRows, previewImport, sendImport, useImportJob, useMore, useStale, type Import, type ImportInput, type OnConflict, type Picked } from "@/api/knowledge";
import { ApiError } from "@/api/client";
import { errorText, useMachines } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/controls";
import { Field, Input } from "@/components/ui/input";
import { ChooseFolder } from "@/features/tasks/exec-fields";
import { formatBytes } from "@/lib/format";
import { tr, tx } from "@/lib/i18n";
import { DropZone } from "./drop-zone";
import { Unscanned } from "./export-dialog";
import { ImportPreview, ImportResult } from "./import-preview";
import { Alert, LeftOutList, More, usePage } from "./parts";
import { doneText, Failure, Working } from "./progress";
import { suggestFolder } from "./paths";
import type { Place } from "./targets";
import { filesText } from "./words";

const spin = <LoaderCircle className="animate-spin motion-reduce:animate-none" />;

/** Upload, look, preview, and only then import. */
export function UploadSteps({ place, onDone }: { place: Place; onDone: () => void }) {
  const [files, setFiles] = useState<Picked[]>([]);
  const [dropFailed, setDropFailed] = useState(false);
  const [sent, setSent] = useState<{ sent: number; total: number }>();
  const stopping = useRef<AbortController | undefined>(undefined);
  const send = useMutation({ mutationFn: () => sendImport(files, { onProgress: (s, total) => setSent({ sent: s, total }), signal: (stopping.current = new AbortController()).signal }) });
  // An upload that was not imported is forgotten when the dialog goes.
  const open = useRef<string | undefined>(undefined);
  useEffect(() => { open.current = send.data?.id; }, [send.data]);
  useEffect(() => () => { stopping.current?.abort(); if (open.current) forgetImport(open.current); }, []);
  const again = () => { stopping.current?.abort(); if (send.data) forgetImport(send.data.id); open.current = undefined; send.reset(); setSent(undefined); setFiles([]); };
  const list = usePage(files);
  const size = useMemo(() => files.reduce((n, f) => n + f.file.size, 0), [files]);

  if (send.data) return <Job key={send.data.id} first={send.data} place={place} onImported={() => { open.current = undefined; }} onAgain={again} onDone={onDone} />;
  return (
    <div className="space-y-3">
      {!send.isPending && <DropZone onFiles={(x) => { setDropFailed(false); send.reset(); setSent(undefined); setFiles(x); }} onFail={() => setDropFailed(true)} />}
      {dropFailed && <Alert>{tx("These files could not be read. Choose them with the button.")}</Alert>}
      {send.error && !(send.error instanceof DOMException) && <Failure error={send.error} />}
      {files.length > 0 && (
        <>
          <p role="status" className="text-sm">{filesText(files.length)}, {formatBytes(size)}</p>
          <div className="rounded-md border">
            <ul aria-label={tx("Chosen files")} className="mono max-h-[40vh] overflow-y-auto px-2.5 py-1 [overflow-wrap:anywhere]">{list.rows.map((f, i) => <li key={i}>{f.path}</li>)}</ul>
            <More list={list} />
          </div>
          {send.isPending
            ? <Working label={tx("Uploading…")} detail={sent && tx("{0} of {1}", formatBytes(sent.sent), formatBytes(sent.total))} done={sent?.sent} total={sent?.total} onCancel={() => { stopping.current?.abort(); send.reset(); setSent(undefined); }} />
            : <div className="flex justify-end"><Button variant="primary" onClick={() => send.mutate()}>{tx("Look at the files")}</Button></div>}
        </>
      )}
    </div>
  );
}

/** The server may still look at the files. */
function Job({ first, place, onImported, onAgain, onDone }: { first: Import; place: Place; onImported: () => void; onAgain: () => void; onDone: () => void }) {
  const q = useImportJob(first);
  const x = q.data;
  if (x.state === "WORKING") {
    return (
      <div className="space-y-2">
        {q.error && <Alert>{errorText(q.error)}</Alert>}
        <Working label={tx("Looking at the files…")} detail={doneText(x)} done={x.done_bytes} total={x.total_bytes} onCancel={onAgain} />
      </div>
    );
  }
  if (x.state === "FAILED") {
    return (
      <div className="space-y-2">
        <Alert>{tr(x.error) ?? tx("The files could not be looked at.")}</Alert>
        <div className="flex justify-end"><Button onClick={onAgain}>{tx("Choose other files")}</Button></div>
      </div>
    );
  }
  return <Review x={x} place={place} onImported={onImported} onAgain={onAgain} onDone={onDone} />;
}

function Review({ x, place, onImported, onAgain, onDone }: { x: Import; place: Place; onImported: () => void; onAgain: () => void; onDone: () => void }) {
  const machines = useMachines().data ?? [];
  const stale = useStale();
  const [machine, setMachine] = useState<string>();
  const [folder, setFolder] = useState<string | null>(null);
  const [onConflict, setOnConflict] = useState<OnConflict>("skip");
  const at = machine ?? place.machine_id ?? machines.find((m) => m.connected)?.id;
  const chosen = machines.find((m) => m.id === at);
  const where = folder ?? suggestFolder(place, chosen?.health.allowed_roots?.[0]);
  const input: ImportInput | null = at && where.trim() ? { target: { kind: place.kind, id: place.id }, machine_id: at, folder: where.trim(), on_conflict: onConflict } : null;

  const preview = useMutation({ mutationFn: (body: ImportInput) => previewImport(x.id, body) });
  const apply = useMutation({
    mutationFn: (body: ImportInput & { digest: string }) => applyImport(x.id, body),
    onSuccess: () => { onImported(); void stale(); },
    // Something changed since the preview: it is made anew and the person looks again.
    onError: (e, { digest: _old, ...body }) => { if (e instanceof ApiError && e.code === "changed") preview.mutate(body); },
  });
  const changed = apply.error instanceof ApiError && apply.error.code === "changed";
  const reset = () => { preview.reset(); apply.reset(); };
  const total = x.files_total ?? x.files.length;
  const excluded = useMore<{ path: string; reason: string | null; detail?: string | null }>(["import", x.id, "excluded"], x.excluded, x.excluded_total ?? x.excluded.length,
    (after, signal) => importRows(x.id, { part: "excluded", after }, signal));
  const firstUnscanned = x.files.filter((f) => f.unscanned).map((f) => f.path);
  const unscanned = useMore(["import", x.id, "unscanned"], firstUnscanned, x.unscanned_total ?? firstUnscanned.length,
    async (after, signal) => { const r = await importRows(x.id, { part: "files", unscanned: true, after }, signal); return { items: r.items.map((f) => f.path), next: r.next }; });
  // The preview belongs to what it was asked with, also when the target above is changed.
  const shown = preview.data && input && JSON.stringify(preview.variables) === JSON.stringify(input) ? preview.data : undefined;

  if (apply.data) return <ImportResult change={apply.data.change} onDone={onDone} />;
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <p className="min-w-0 flex-1 [overflow-wrap:anywhere]"><span className="mono">{x.name}</span>: {filesText(total)}{x.from && <> · {tx("Exported from the workspace {0}", x.from.workspace)}</>}</p>
        <Button size="sm" variant="ghost" onClick={onAgain}>{tx("Choose other files")}</Button>
      </div>
      <LeftOutList list={excluded} title={tx("Left out")} />
      <Unscanned list={unscanned} />
      {!total ? <p className="text-sm text-ink-3">{tx("Nothing is left to import.")}</p> : (
        <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); apply.reset(); if (input) preview.mutate(input); }}>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tx("Machine")}>{(p) => <Select {...p} value={at} onChange={(v) => { if (v) { setMachine(v); reset(); } }} options={machines.map((m) => ({ value: m.id, label: m.display_name || m.hostname, hint: m.connected ? undefined : tx("offline"), disabled: !m.connected }))} />}</Field>
            <Field label={tx("Files with the same name")}>{(p) => <Select {...p} value={onConflict} onChange={(v) => { if (v) { setOnConflict(v as OnConflict); reset(); } }} options={[{ value: "skip", label: tx("Leave what is there") }, { value: "replace", label: tx("Replace") }, { value: "copy", label: tx("Add as a copy") }]} />}</Field>
          </div>
          <Field label={tx("Folder on the machine")} required help={tx("It must be inside a folder that the collector allows.")}>{(p) => <Input {...p} className="mono" spellCheck={false} value={where} onChange={(e) => { setFolder(e.target.value); reset(); }} />}</Field>
          {at && chosen?.connected && <ChooseFolder machineId={at} onChosen={(dir) => { setFolder(dir); reset(); }} />}
          {chosen && !chosen.connected && <p className="text-sm text-ink-3">{tx("{0} is offline, so it cannot take files now.", chosen.display_name || chosen.hostname)}</p>}
          <div className="flex justify-end"><Button type="submit" variant={shown ? "default" : "primary"} disabled={!input || !chosen?.connected || preview.isPending}>{preview.isPending && spin}{preview.isPending ? tx("Comparing…") : tx("Preview")}</Button></div>
        </form>
      )}
      {preview.error && <Alert>{errorText(preview.error)}</Alert>}
      {changed && <Alert>{tx("Something changed since the preview. This is the new one. Look at it again.")}</Alert>}
      {apply.error && !changed && <Alert>{errorText(apply.error)}</Alert>}
      {shown && input && <ImportPreview id={x.id} name={x.name} workspaceId={place.workspace_id} preview={shown} busy={apply.isPending} onImport={() => apply.mutate({ ...input, digest: shown.digest })} />}
    </div>
  );
}
