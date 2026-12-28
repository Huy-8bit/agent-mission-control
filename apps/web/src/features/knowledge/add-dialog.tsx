import { useState } from "react";
import { errorText, useMachines, useSaveProject, useSaveWorkspace } from "@/api/queries";
import type { Project, Workspace } from "@/api/types";
import { Button } from "@/components/ui/button";
import { Checkbox, Segmented, Select } from "@/components/ui/controls";
import { Field, Input, Textarea } from "@/components/ui/input";
import { Dialog } from "@/components/ui/overlay";
import { inputOf, isFullPath } from "@/features/factory/sources";
import { ChooseFolder } from "@/features/tasks/exec-fields";
import { tx } from "@/lib/i18n";
import { Alert } from "./parts";
import type { Place } from "./targets";
import { UploadSteps } from "./upload-steps";

type Mode = "path" | "upload";

export function AddDialog({ w, projects, places, initial, onSaved, onClose }: { w: Workspace; projects: Project[]; places: Place[]; initial: string; onSaved: () => void; onClose: () => void }) {
  const [mode, setMode] = useState<Mode>("path");
  const [id, setId] = useState(initial);
  const place = places.find((p) => p.id === id) ?? places[0];
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()} title={tx("Add documents")} className="w-[min(96vw,960px)]">
      {place && (
        <div className="space-y-4">
          <Segmented<Mode> label={tx("How to add")} value={mode} onChange={setMode} options={[{ value: "path", label: tx("A path on a machine") }, { value: "upload", label: tx("Upload files") }]} />
          <Field label={tx("For")}>{(p) => <Select {...p} value={place.id} onChange={(v) => v && setId(v)} options={places.map((x) => ({ value: x.id, label: x.label }))} />}</Field>
          {mode === "path" ? <ByPath key={place.id} w={w} projects={projects} place={place} onDone={() => { onSaved(); onClose(); }} />
            : <UploadSteps place={place} onDone={onClose} />}
        </div>
      )}
    </Dialog>
  );
}

function ByPath({ w, projects, place, onDone }: { w: Workspace; projects: Project[]; place: Place; onDone: () => void }) {
  const machines = useMachines().data ?? [];
  const saveWorkspace = useSaveWorkspace(), saveProject = useSaveProject();
  const [x, setX] = useState({ path: "", title: "", about: "", group: "", first: false });
  const [machine, setMachine] = useState<string>();
  const at = place.machine_id ?? machine ?? machines.find((m) => m.connected)?.id;
  const chosen = machines.find((m) => m.id === at);
  const project = projects.find((p) => p.id === place.id);
  const list = (place.kind === "workspace" ? w.knowledge : project?.knowledge) ?? [];
  const path = x.path.trim();
  const needsFull = place.kind === "workspace" || !place.root;
  const error = !path ? undefined : needsFull && !isFullPath(path) ? tx("Give the full path, for example /Users/me/work/docs.") : list.some((k) => k.path === path) ? tx("This path is listed already.") : undefined;
  const save = () => {
    const knowledge = [...list, { path, about: x.about.trim(), ...(x.title.trim() ? { title: x.title.trim() } : {}), ...(x.group.trim() ? { group: x.group.trim() } : {}), ...(x.first ? { first: true } : {}) }];
    if (place.kind === "workspace") saveWorkspace.mutate({ id: w.id, body: { knowledge } }, { onSuccess: onDone });
    else if (project) saveProject.mutate({ id: project.id, body: { ...inputOf(project), knowledge } }, { onSuccess: onDone });
  };
  const failed = saveWorkspace.error ?? saveProject.error;
  return (
    <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); if (path && !error) save(); }}>
      {failed && <Alert>{errorText(failed)}</Alert>}
      <Field label={tx("Path of a folder or file")} required error={error} help={needsFull ? tx("The full path on the machine.") : tx("Below {0}, or a full path.", place.root)}>
        {(p) => <Input {...p} className="mono" spellCheck={false} value={x.path} onChange={(e) => setX({ ...x, path: e.target.value })} />}
      </Field>
      {at && (
        <div className="flex flex-wrap items-center gap-2">
          {!place.machine_id && machines.length > 1 && <Select size="sm" label={tx("Machine")} value={at} onChange={(v) => v && setMachine(v)} options={machines.map((m) => ({ value: m.id, label: m.display_name || m.hostname }))} />}
          {chosen?.connected ? <ChooseFolder machineId={at} onChosen={(dir) => setX((old) => ({ ...old, path: dir }))} /> : <p className="text-sm text-ink-3">{tx("{0} is offline. You can still type the path.", chosen?.display_name || chosen?.hostname)}</p>}
        </div>
      )}
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tx("Name of the source")}>{(p) => <Input {...p} value={x.title} onChange={(e) => setX({ ...x, title: e.target.value })} />}</Field>
        <Field label={tx("Group")}>{(p) => <Input {...p} value={x.group} onChange={(e) => setX({ ...x, group: e.target.value })} />}</Field>
      </div>
      <Field label={tx("Note")}>{(p) => <Textarea {...p} placeholder={tx("What it holds, when to read it")} value={x.about} onChange={(e) => setX({ ...x, about: e.target.value })} />}</Field>
      <label className="flex items-center gap-2 text-sm"><Checkbox checked={x.first} onCheckedChange={(v) => setX({ ...x, first: v === true })} />{tx("Agents read this first")}</label>
      <div className="flex justify-end"><Button type="submit" variant="primary" disabled={!path || !!error || saveWorkspace.isPending || saveProject.isPending}>{tx("Add the source")}</Button></div>
    </form>
  );
}
