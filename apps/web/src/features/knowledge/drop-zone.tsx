import { FolderOpen, Upload } from "lucide-react";
import { useRef, useState } from "react";
import type { Picked } from "@/api/knowledge";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";

const picked = (files: Iterable<File>): Picked[] => [...files].map((file) => ({ file, path: file.webkitRelativePath || file.name }));

/** A dropped folder is walked, so that its files keep their places. */
async function walk(entry: FileSystemEntry, out: Picked[]): Promise<void> {
  const path = entry.fullPath.replace(/^\//, "");
  if (entry.isFile) {
    const file = await new Promise<File>((ok, fail) => (entry as FileSystemFileEntry).file(ok, fail));
    out.push({ file, path });
    return;
  }
  const reader = (entry as FileSystemDirectoryEntry).createReader();
  // A folder is answered in parts; an empty part is the end.
  for (;;) {
    const part = await new Promise<FileSystemEntry[]>((ok, fail) => reader.readEntries(ok, fail));
    if (!part.length) return;
    for (const e of part) await walk(e, out);
  }
}

export async function dropped(data: DataTransfer): Promise<Picked[]> {
  const entries = [...(data.items ?? [])].flatMap((i) => { const e = i.webkitGetAsEntry?.(); return e ? [e] : []; });
  if (!entries.length) return picked(data.files);
  const out: Picked[] = [];
  for (const e of entries) await walk(e, out);
  return out;
}

export function DropZone({ onFiles, onFail }: { onFiles: (files: Picked[]) => void; onFail: () => void }) {
  const [over, setOver] = useState(false);
  const [reading, setReading] = useState(false);
  const files = useRef<HTMLInputElement>(null), folder = useRef<HTMLInputElement>(null);
  const take = (list: FileList | null) => { if (list?.length) onFiles(picked(list)); };
  return (
    <div onDragOver={(e) => { e.preventDefault(); setOver(true); }} onDragLeave={() => setOver(false)}
      onDrop={(e) => { e.preventDefault(); setOver(false); setReading(true); dropped(e.dataTransfer).then((x) => { if (x.length) onFiles(x); }, onFail).finally(() => setReading(false)); }}
      className={cn("flex flex-col items-center gap-2 rounded-lg border border-dashed border-line-strong px-4 py-6 text-center", over && "bg-selected")}>
      <Upload className="size-5 text-ink-3" aria-hidden />
      <p className="text-sm text-ink-2">{tx("Drop files, a folder or a zip here")}</p>
      {reading && <p role="status" className="text-sm text-ink-3">{tx("Reading the dropped files…")}</p>}
      <div className="flex flex-wrap justify-center gap-2">
        <Button size="sm" onClick={() => files.current?.click()}><Upload />{tx("Choose files")}</Button>
        <Button size="sm" onClick={() => folder.current?.click()}><FolderOpen />{tx("Choose a folder of this browser")}</Button>
      </div>
      <input ref={files} type="file" multiple className="sr-only" tabIndex={-1} aria-label={tx("Files to upload")} onChange={(e) => { take(e.target.files); e.target.value = ""; }} />
      <input ref={(el) => { folder.current = el; el?.setAttribute("webkitdirectory", ""); }} type="file" multiple className="sr-only" tabIndex={-1} aria-label={tx("Folder to upload")} onChange={(e) => { take(e.target.files); e.target.value = ""; }} />
    </div>
  );
}
