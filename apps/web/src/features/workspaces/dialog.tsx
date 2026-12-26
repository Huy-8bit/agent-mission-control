import { useState } from "react";
import { useNavigate } from "react-router";
import type { Workspace } from "@/api/types";
import { useSaveWorkspace } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { Field, Input, Textarea } from "@/components/ui/input";
import { Dialog } from "@/components/ui/overlay";
import { tx } from "@/lib/i18n";

export function WorkspaceDialog({ w, onClose }: { w?: Workspace; onClose: () => void }) {
  const [name, setName] = useState(w?.name ?? "");
  const [description, setDescription] = useState(w?.description ?? "");
  const [tried, setTried] = useState(false);
  const save = useSaveWorkspace();
  const navigate = useNavigate();
  const submit = () => {
    setTried(true);
    if (!name.trim()) return;
    save.mutate({ id: w?.id, body: { name: name.trim(), description: description.trim() } }, { onSuccess: (r) => { onClose(); if (!w) void navigate(`/projects?workspace=${r.id}`); } });
  };
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()} title={w ? tx("Edit workspace") : tx("New workspace")} description={w ? undefined : tx("Its projects share their knowledge. Other workspaces do not see it.")} footer={<><Button onClick={onClose}>{tx("Cancel")}</Button><Button variant="primary" disabled={save.isPending} onClick={submit}>{w ? tx("Save") : tx("Create")}</Button></>}>
      <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); submit(); }}>
        <Field label={tx("Name")} required error={tried && !name.trim() ? tx("Give the workspace a name.") : undefined}>{(p) => <Input {...p} autoFocus value={name} onChange={(e) => setName(e.target.value)} />}</Field>
        <Field label={tx("Description")}>{(p) => <Textarea {...p} value={description} onChange={(e) => setDescription(e.target.value)} />}</Field>
      </form>
    </Dialog>
  );
}
