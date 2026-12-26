import { useState } from "react";
import type { TaskDetail } from "@/api/types";
import { useChannel, usePatchTask, useProjects, useRepositories } from "@/api/queries";
import { Disclosure } from "@/components/layout";
import { Button } from "@/components/ui/button";
import { Select, SwitchRow } from "@/components/ui/controls";
import { Field, Input, Textarea } from "@/components/ui/input";
import { Dialog } from "@/components/ui/overlay";
import { PRIORITIES } from "@/lib/format";
import { parseTags } from "./form";
import { TaskField } from "./pickers";
import { Revisions } from "./revisions";
import { tx } from "@/lib/i18n";

export function EditTaskDialog({ task, onClose }: { task: TaskDetail; onClose: () => void }) {
  const [f, setF] = useState({ title: task.title, description: task.description, plan: task.plan ?? "", priority: String(task.priority), tags: task.tags.join(", "), repository_id: task.repository_id ?? "", project_id: task.project_id ?? "", parent: task.parent_task_id ?? "" });
  const set = (p: Partial<typeof f>) => setF((x) => ({ ...x, ...p }));
  const patch = usePatchTask();
  const [tell, setTell] = useState(false);
  const channel = useChannel({ task_id: task.id }, !!task.active_execution_id);
  const direct = !!task.active_execution_id && channel.data?.mechanism === "direct";
  const changed = f.title.trim() !== task.title || f.description !== task.description;
  const repos = useRepositories(task.workspace_id).data ?? [];
  const projects = useProjects(task.workspace_id).data ?? [];
  const bad = !f.title.trim();
  const save = () => {
    if (bad) return;
    // Only what changed is sent, so an edit does not overwrite what an agent reported meanwhile.
    const body: Parameters<typeof patch.mutate>[0]["body"] = {};
    if (f.title.trim() !== task.title) body.title = f.title.trim();
    if (f.description !== task.description) body.description = f.description;
    if (f.plan !== (task.plan ?? "")) body.plan = f.plan;
    if (Number(f.priority) !== task.priority) body.priority = Number(f.priority);
    if (parseTags(f.tags).join() !== task.tags.join()) body.tags = parseTags(f.tags);
    if (f.repository_id !== (task.repository_id ?? "")) body.repository_id = f.repository_id || null;
    if (f.project_id !== (task.project_id ?? "")) body.project_id = f.project_id || null;
    if (f.parent !== (task.parent_task_id ?? "")) body.parent_task_id = f.parent || null;
    if (!Object.keys(body).length) return onClose();
    if (tell && direct && changed) body.tell_agent = true;
    patch.mutate({ id: task.id, body }, { onSuccess: onClose, onError: () => void channel.refetch() });
  };
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()} title={tx("Edit task")} className="w-[min(96vw,620px)]" footer={<><Button onClick={onClose}>{tx("Cancel")}</Button><Button variant="primary" disabled={bad || patch.isPending} onClick={save}>{tx("Save")}</Button></>}>
      <div className="space-y-3">
        <Field label={tx("Title")} required error={bad ? tx("Give the task a title.") : undefined}>{(p) => <Input {...p} autoFocus value={f.title} onChange={(e) => set({ title: e.target.value })} />}</Field>
        <Field label={tx("Description")}>{(p) => <Textarea {...p} className="min-h-28" value={f.description} onChange={(e) => set({ description: e.target.value })} />}</Field>
        {task.active_execution_id && (direct
          ? <div className="rounded-lg border px-3 py-1"><SwitchRow label={tx("Tell the running agent")} help={!changed ? tx("Change the title or the description first. There is nothing new to tell yet.") : tell ? tx("It gets the new request at its next step. The run goes on.") : tx("Off: this run goes on with the old request. The next run gets the new one.")} checked={tell && changed} disabled={!changed} onCheckedChange={setTell} /></div>
          : channel.data && <p role="note" className="text-sm text-ink-2">{tx("The running agent cannot be told. It goes on with the old request; the next run gets the new one.")}</p>)}
        {task.revision_count > 0 && <Disclosure summary={tx("Earlier versions of the request ({0})", task.revision_count)}><Revisions id={task.id} /></Disclosure>}
        <Field label={tx("Plan")}>{(p) => <Textarea {...p} value={f.plan} onChange={(e) => set({ plan: e.target.value })} />}</Field>
        <div className="grid grid-cols-2 gap-3">
          <Field label={tx("Priority")}>{(p) => <Select {...p} value={f.priority} onChange={(v) => set({ priority: v ?? "1" })} options={PRIORITIES.map((label, i) => ({ value: String(i), label }))} />}</Field>
          <Field label={tx("Tags")} help={tx("Separate with commas")}>{(p) => <Input {...p} value={f.tags} onChange={(e) => set({ tags: e.target.value })} />}</Field>
          <Field label={tx("Repository")}>{(p) => <Select {...p} clearable placeholder={tx("None")} value={f.repository_id || undefined} onChange={(v) => set({ repository_id: v ?? "" })} options={repos.map((r) => ({ value: r.id, label: r.name }))} />}</Field>
          <Field label={tx("Project")}>{(p) => <Select {...p} clearable placeholder={tx("None")} value={f.project_id || undefined} onChange={(v) => set({ project_id: v ?? "" })} options={projects.map((r) => ({ value: r.id, label: r.name }))} />}</Field>
        </div>
        <Field label={tx("Parent task")}>{(p) => <TaskField {...p} placeholder={tx("None")} workspace={task.workspace_id} exclude={[task.id]} value={f.parent} onChange={(parent) => set({ parent })} />}</Field>
      </div>
    </Dialog>
  );
}
