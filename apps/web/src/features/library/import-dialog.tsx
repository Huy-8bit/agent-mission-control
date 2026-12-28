import { CircleAlert, FileUp } from "lucide-react";
import { useRef, useState } from "react";
import { errorText } from "@/api/queries";
import { StatusIcon } from "@/components/status";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/controls";
import { Dialog } from "@/components/ui/overlay";
import { tx } from "@/lib/i18n";
import { readFile } from "./transfer";

export type ImportRow<T> = {
  name: string;
  detail?: string;
  input: T;
  /** Why it cannot be saved. */
  problems: string[];
  /** The same input under a name that is free. */
  copy: T;
  /** What has this name here already, and the parts that would change. */
  existing?: { id: string; name: string; changes: string[]; locked?: boolean };
};
type Choice = "add" | "replace" | "copy" | "skip";
type Row<T> = ImportRow<T> & { choice: Choice; state?: "done" | string };

const usual = <T,>(r: ImportRow<T>): Choice => (r.problems.length || r.existing ? "skip" : "add");

/** Reads a file, says what each entry would do, and saves only what the person chose. */
export function ImportDialog<T>({ title, parse, save, onClose }: { title: string; parse: (text: string) => ImportRow<T>[]; save: (id: string, input: T) => Promise<unknown>; onClose: () => void }) {
  const [rows, setRows] = useState<Row<T>[]>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const file = useRef<HTMLInputElement>(null);
  const read = (f: File | undefined) => {
    if (!f) return;
    setError("");
    readFile(f).then((text) => setRows(parse(text).map((r) => ({ ...r, choice: usual(r) })))).catch((e: unknown) => { setRows(undefined); setError(e instanceof Error ? e.message : String(e)); });
  };
  const patch = (i: number, p: Partial<Row<T>>) => setRows((l) => l?.map((r, j) => (j === i ? { ...r, ...p } : r)));
  const chosen = rows?.filter((r) => r.choice !== "skip" && r.state !== "done").length ?? 0;
  const run = async () => {
    setBusy(true);
    let failed = false;
    for (const [i, r] of (rows ?? []).entries()) {
      if (r.choice === "skip" || r.state === "done") continue;
      try {
        await save(r.choice === "replace" && r.existing ? r.existing.id : crypto.randomUUID(), r.choice === "copy" ? r.copy : r.input);
        patch(i, { state: "done" });
      } catch (e) {
        failed = true;
        patch(i, { state: errorText(e) });
      }
    }
    setBusy(false);
    if (!failed) onClose();
  };
  return (
    <Dialog open onOpenChange={(v) => !v && !busy && onClose()} title={title} description={tx("Nothing is saved until you have seen what each entry does.")} className="w-[min(94vw,960px)]"
      footer={<><Button disabled={busy} onClick={onClose}>{tx("Cancel")}</Button><Button variant="primary" disabled={!chosen || busy} onClick={() => void run()}>{tx("Import {0}", chosen)}</Button></>}>
      <div className="space-y-3">
        <input ref={file} type="file" accept="application/json,.json" aria-label={tx("File to import")} className="sr-only" tabIndex={-1} onChange={(e) => { read(e.target.files?.[0]); e.target.value = ""; }} />
        <Button onClick={() => file.current?.click()}><FileUp />{rows ? tx("Choose another file") : tx("Choose a file")}</Button>
        {error && <p role="alert" className="text-sm text-err">{error}</p>}
        {rows?.length === 0 && <p className="text-sm text-ink-3">{tx("The file is empty.")}</p>}
        {!!rows?.length && (
          <ul aria-label={tx("Entries of the file")} className="divide-y rounded-md border">
            {rows.map((r, i) => (
              <li key={i} className="flex flex-wrap items-start gap-3 px-3 py-2">
                <div className="min-w-0 flex-1 basis-60">
                  <p className="font-medium">{r.name} {r.detail && <span className="mono text-xs font-normal text-ink-3">{r.detail}</span>}</p>
                  {r.problems.length ? <ul className="text-sm text-err">{r.problems.map((p) => <li key={p}>{p}</li>)}</ul>
                    : !r.existing ? <p className="text-sm text-ink-2">{tx("New")}</p>
                    : !r.existing.changes.length ? <p className="text-sm text-ink-3">{tx("The same as what you have")}</p>
                    : <p className="text-sm text-warn">{r.existing.locked ? tx("Has the name of a built-in one, which stays as it is. Differs in: {0}", r.existing.changes.join(", ")) : tx("Exists already. Replacing it changes: {0}", r.existing.changes.join(", "))}</p>}
                  {r.state && r.state !== "done" && <p role="alert" className="text-sm text-err">{r.state}</p>}
                </div>
                {r.state === "done" ? <span className="flex items-center gap-1.5 text-sm text-ok"><StatusIcon status="COMPLETED" />{tx("Saved")}</span>
                  : r.problems.length ? <span className="flex items-center gap-1.5 text-sm text-err"><CircleAlert className="size-3.5" />{tx("Cannot be imported")}</span>
                  : <Select size="sm" className="w-44" label={tx("What to do with {0}", r.name)} value={r.choice} onChange={(c) => c && patch(i, { choice: c as Choice })}
                      options={[
                        ...(r.existing ? [] : [{ value: "add", label: tx("Add") }]),
                        ...(r.existing && !r.existing.locked && r.existing.changes.length ? [{ value: "replace", label: tx("Replace mine") }] : []),
                        ...(r.existing ? [{ value: "copy", label: tx("Add as a copy") }] : []),
                        { value: "skip", label: tx("Leave out") },
                      ]} />}
              </li>
            ))}
          </ul>
        )}
      </div>
    </Dialog>
  );
}
