import { useState } from "react";
import { useNavigate } from "react-router";
import type { AgentRole } from "@/api/types";
import { errorText, useCreateTask, useWorkspaces } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/controls";
import { Field, Textarea } from "@/components/ui/input";
import { Dialog } from "@/components/ui/overlay";
import { workspaceName } from "@/features/shell/place";
import { tr, tx } from "@/lib/i18n";
import { useTo, useWorkspaceFilter } from "@/lib/nav";

/** A draft that asks the main agent to call this one. There is no way to start a sub-agent directly. */
export function TryDialog({ role, onClose }: { role: AgentRole; onClose: () => void }) {
  const here = useWorkspaceFilter();
  const workspaces = useWorkspaces().data ?? [];
  const [chosen, setChosen] = useState(here);
  const [work, setWork] = useState("");
  const create = useCreateTask();
  const navigate = useNavigate();
  const to = useTo();
  const workspace_id = chosen ?? workspaces.find((w) => w.is_inbox)?.id;
  const name = tr(role.name);
  const submit = () => create.mutate({ title: tx("Test of {0}", name), description: `${tx("Give this work to the sub-agent \"{0}\" and tell me what it reported back:", role.key)}\n\n${work.trim()}`, draft: true, workspace_id }, { onSuccess: (t) => void navigate(to(`/tasks/${t.id}`)) });
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()} title={tx("Test {0} with a task", name)} description={tx("This makes a draft. You choose the folder and start it on the task's page. The main agent makes the call, so the draft asks it to.")}
      footer={<><Button onClick={onClose}>{tx("Cancel")}</Button><Button variant="primary" disabled={!work.trim() || create.isPending} onClick={submit}>{tx("Create draft")}</Button></>}>
      <div className="space-y-3">
        {create.error && <p role="alert" className="text-sm text-err">{errorText(create.error)}</p>}
        <Field label={tx("Workspace")}>{(p) => <Select {...p} value={workspace_id} onChange={setChosen} options={workspaces.map((w) => ({ value: w.id, label: workspaceName(w) }))} />}</Field>
        <Field label={tx("What it shall do")} required>{(p) => <Textarea {...p} autoFocus className="min-h-28" value={work} onChange={(e) => setWork(e.target.value)} />}</Field>
      </div>
    </Dialog>
  );
}
