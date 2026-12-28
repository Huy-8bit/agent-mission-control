import { TriangleAlert } from "lucide-react";
import { useId } from "react";
import type { PathMap, PreviewPath } from "@/api/transfer";
import { useMachines } from "@/api/queries";
import type { Machine } from "@/api/types";
import { Empty } from "@/components/states";
import { Checkbox, Select } from "@/components/ui/controls";
import { Input } from "@/components/ui/input";
import { ChooseFolder } from "@/features/tasks/exec-fields";
import { tx } from "@/lib/i18n";

/** What the person said about one old folder. Absent: what the server proposes. */
export type Folder = { machine_id: string | null; to: string; out: boolean };

export const machineName = (m: Machine) => m.display_name || m.hostname;

export function folderOf(p: PreviewPath, own: Folder | undefined, machines: readonly Machine[]): Folder {
  if (own) return own;
  const only = machines.filter((m) => m.connected);
  return { machine_id: p.machine_id ?? (only.length === 1 ? (only[0]?.id ?? null) : null), to: p.to ?? "", out: false };
}

/** The server refuses a path that is not a full one. */
export const isFull = (p: string) => p.startsWith("/") || p.startsWith("\\\\") || /^[A-Za-z]:[\\/]/.test(p);
const trimmed = (p: string) => p.trim().replace(/(?<=.)[\\/]+$/, "");

/** A folder left out is sent as null; one with nothing typed is not sent, so the server may propose it. */
export const toPathMaps = (folders: Record<string, Folder>): PathMap[] =>
  Object.entries(folders).flatMap(([from, f]): PathMap[] => (f.out ? [{ from, to: null, machine_id: null }] : isFull(f.to.trim()) ? [{ from, to: f.to.trim(), machine_id: f.machine_id }] : []));
/** Some path is still being typed. Nothing is asked until it is a full one. */
export const halfTyped = (folders: Record<string, Folder>) => Object.values(folders).some((f) => !f.out && !!f.to.trim() && !isFull(f.to.trim()));

export function FoldersStep({ paths, folders, onChange }: { paths: PreviewPath[]; folders: Record<string, Folder>; onChange: (from: string, f: Folder) => void }) {
  const machines = useMachines();
  const list = machines.data ?? [];
  if (!paths.length) return <Empty title={tx("The file names no folder")}>{tx("Nothing to set here. Go on.")}</Empty>;
  return (
    <div className="space-y-3">
      <p className="text-sm text-ink-2">{tx("Folders differ from machine to machine. Say where each one is here, or leave it out.")}</p>
      {machines.data && !list.some((m) => m.connected) && (
        <p role="status" className="flex items-start gap-2 rounded-md bg-warn-soft px-3 py-2 text-sm"><TriangleAlert className="mt-0.5 size-3.5 shrink-0 text-warn" aria-hidden />{tx("No machine is connected, so folders cannot be checked or chosen. You can type a path, or leave the folders out.")}</p>
      )}
      {machines.error && !machines.data && <p role="alert" className="text-sm text-err">{tx("The list of machines could not be loaded.")}</p>}
      <ul aria-label={tx("Folders of the file")} className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,640px),1fr))] items-start gap-3">
        {paths.map((p, i) => <FolderRow key={`${i}:${p.from}`} p={p} machines={list} value={folderOf(p, folders[p.from], list)} onChange={(f) => onChange(p.from, f)} />)}
      </ul>
    </div>
  );
}

function FolderRow({ p, machines, value, onChange }: { p: PreviewPath; machines: Machine[]; value: Folder; onChange: (f: Folder) => void }) {
  const id = useId();
  const machine = machines.find((m) => m.id === value.machine_id);
  // The answer is about what was sent; for text still being typed it says nothing.
  const typed = value.to.trim();
  const answered = !value.out && !!typed && !!p.to && trimmed(p.to) === trimmed(typed);
  const kept = !value.out && !typed ? p.to : null;
  return (
    <li aria-label={p.from} className="space-y-2 rounded-lg border bg-surface p-3">
      <div>
        <p className="mono font-medium [overflow-wrap:anywhere]">{p.from}</p>
        <p className="text-sm text-ink-3 [overflow-wrap:anywhere]">
          {p.kind === "root" ? tx("Project folder") : tx("Document source")}
          {p.machine_name && ` · ${tx("on {0}", p.machine_name)}`}
          {p.used_by.length > 0 && ` · ${tx("used by {0}", p.used_by.join(", "))}`}
        </p>
      </div>
      <label className="flex w-fit cursor-pointer items-center gap-2 text-sm"><Checkbox checked={value.out} onCheckedChange={(v) => onChange({ ...value, out: v === true })} />{tx("Leave this folder out")}</label>
      {!value.out && (
        <div className="flex flex-wrap items-end gap-2">
          <div className="min-w-0 basis-48 max-sm:basis-full">
            <p className="mb-1 text-sm font-medium text-ink-2" aria-hidden>{tx("Machine")}</p>
            <Select label={tx("Machine for {0}", p.from)} value={value.machine_id ?? undefined} placeholder={tx("Choose a machine")} onChange={(v) => onChange({ ...value, machine_id: v ?? null })}
              options={machines.map((m) => ({ value: m.id, label: m.connected ? machineName(m) : tx("{0} (offline)", machineName(m)) }))} />
          </div>
          <div className="min-w-0 flex-1 basis-64">
            <label htmlFor={id} className="mb-1 block text-sm font-medium text-ink-2">{tx("New folder")}</label>
            <Input id={id} className="mono" aria-label={tx("New folder for {0}", p.from)} value={value.to} placeholder={tx("/path/to/project")} spellCheck={false} autoCapitalize="off" autoComplete="off" onChange={(e) => onChange({ ...value, to: e.target.value })} />
          </div>
          {machine?.connected && <ChooseFolder machineId={machine.id} onChosen={(dir) => onChange({ ...value, to: dir })} />}
        </div>
      )}
      {answered && p.allowed === false && <p role="status" className="flex items-start gap-1.5 text-sm text-warn"><TriangleAlert className="mt-0.5 size-3.5 shrink-0" aria-hidden />{tx("This is outside the folders that the collector of that machine may work in. Allow it there before agents can use it.")}</p>}
      {answered && p.allowed === null && <p role="status" className="text-sm text-ink-3">{tx("Unknown whether agents may work in this folder.")}</p>}
      {answered && p.allowed === true && <p role="status" className="text-sm text-ok">{tx("Inside the allowed folders.")}</p>}
      {kept && <p role="status" className="text-sm text-ink-2 [overflow-wrap:anywhere]">{tx("Nothing is typed, so {0}, known from before, is used. To leave the folder out, tick the box.", kept)}</p>}
      {!value.out && !typed && !kept && <p className="text-sm text-ink-3">{tx("No folder yet. It is left out.")}</p>}
      {!value.out && !!typed && !isFull(typed) && <p role="status" className="text-sm text-warn">{tx("Type the full path, from the top of the disk.")}</p>}
      {!value.out && p.kind === "root" && isFull(typed) && !value.machine_id && <p role="status" className="text-sm text-warn">{tx("Choose the machine that has this folder.")}</p>}
    </li>
  );
}
