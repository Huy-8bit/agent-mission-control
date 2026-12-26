import { Copy, Download, Ellipsis, Hand, Lock, Pencil, Plus, Scale, Upload, Workflow as Icon } from "lucide-react";
import { useMemo, useState } from "react";
import type { AgentRole, Workflow, WorkflowInput } from "@/api/types";
import { useFactory, useIsAdmin, useProjects, useSaveWorkflow } from "@/api/queries";
import { Body, Page, PageHeader } from "@/components/layout";
import { Empty, Gate } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { ImportDialog } from "@/features/library/import-dialog";
import { download, fileName, freeName, fromFile, toFile } from "@/features/library/transfer";
import { WorkflowBuilder } from "@/features/workflow/builder";
import { ordered, toDrafts, workflowRows } from "@/features/workflow/model";
import { useFilters } from "@/lib/hooks";
import { tr, tx } from "@/lib/i18n";

const inputOf = (w: WorkflowInput): WorkflowInput => ({ name: w.name, description: w.description, stages: w.stages });

export default function WorkflowsPage() {
  const q = useFactory();
  const admin = useIsAdmin();
  const { get, set } = useFilters();
  const [draft, setDraft] = useState<{ id: string; from: WorkflowInput } | null>(null);
  const [importing, setImporting] = useState(false);
  const save = useSaveWorkflow();
  const projects = useProjects().data ?? [];
  const all = q.data?.workflows ?? [];
  const roles = q.data?.roles ?? [];
  const old = all.find((w) => w.id === get("id"));
  const now = draft ?? (old ? { id: old.id, from: old, old } : null);
  const clone = (w: Workflow) => setDraft({ id: crypto.randomUUID(), from: { ...inputOf(w), name: freeName(w.name, all.map((x) => x.name)) } });
  const fresh = () => setDraft({ id: crypto.randomUUID(), from: { name: "", description: "", stages: [{ key: "stage-1", name: "", role: roles.find((r) => r.key === "implementer")?.key ?? roles[0]?.key ?? "", instructions: "", gate: true }] } });
  const close = () => { setDraft(null); set({ id: undefined, as: undefined }); };
  if (now && q.data) return <WorkflowBuilder key={now.id} {...now} roles={roles} workflows={all} admin={admin} onClone={() => old && clone(old)} onClose={close} />;
  return (
    <Page>
      <PageHeader title={tx("Workflows")} intro={tx("A workflow splits a task into stages. Each stage has its own agent and conversation, and gets the results of the stages before it. Choose one when you create a task.")}
        actions={<>
          <Button disabled={!all.length} onClick={() => download("workflows.json", toFile("workflows", all.map(inputOf)))}><Download />{tx("Export all")}</Button>
          {admin && <><Button onClick={() => setImporting(true)}><Upload />{tx("Import")}</Button><Button variant="primary" onClick={fresh}><Plus />{tx("New workflow")}</Button></>}
        </>} />
      <Body width="table">
        <Gate q={q}>
          {(f) => f.workflows.length ? (
            <ul aria-label={tx("Workflows")} className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,460px),1fr))] gap-3">
              {f.workflows.map((w) => <Card key={w.id} w={w} roles={f.roles} admin={admin} projects={projects.filter((p) => p.workflow_id === w.id).map((p) => p.name)} onOpen={() => set({ id: w.id }, { push: true })} onClone={() => clone(w)} />)}
            </ul>
          ) : <Empty icon={Icon} title={tx("No workflow yet")} />}
        </Gate>
      </Body>
      {importing && <ImportDialog title={tx("Import workflows")} parse={(text) => workflowRows(fromFile("workflows", text), all, roles)} save={(id, body) => save.mutateAsync({ id, body })} onClose={() => setImporting(false)} />}
    </Page>
  );
}

function Card({ w, roles, admin, projects, onOpen, onClone }: { w: Workflow; roles: AgentRole[]; admin: boolean; projects: string[]; onOpen: () => void; onClone: () => void }) {
  const name = tr(w.name);
  const edit = admin && !w.builtin;
  return (
    <li aria-label={name} className="flex flex-col gap-3 rounded-lg border bg-surface p-3">
      <div className="flex items-start gap-2">
        <Icon className="mt-0.5 size-4 shrink-0 text-ink-3" aria-hidden />
        <div className="min-w-0 flex-1">
          <h2 className="flex items-center gap-2 font-semibold"><span className="truncate" title={name}>{name}</span>{w.builtin && <span className="flex shrink-0 items-center gap-1 text-xs font-normal text-ink-3"><Lock className="size-3" />{tx("Built in")}</span>}</h2>
          {w.description && <p className="line-clamp-2 text-sm text-ink-2" title={tr(w.description)}>{tr(w.description)}</p>}
        </div>
        <Button size="sm" aria-label={edit ? tx("Edit {0}", name) : tx("Open {0}", name)} onClick={onOpen}>{edit ? <Pencil /> : null}{edit ? tx("Edit") : tx("Open")}</Button>
        <Menu>
          <MenuTrigger asChild><Button variant="ghost" size="iconSm" aria-label={tx("More for {0}", name)}><Ellipsis /></Button></MenuTrigger>
          <MenuContent align="end">
            {admin && <MenuItem onSelect={onClone}><Copy />{w.builtin ? tx("Clone to change") : tx("Clone")}</MenuItem>}
            <MenuItem onSelect={() => download(fileName(w.name), toFile("workflows", [inputOf(w)]))}><Download />{tx("Export")}</MenuItem>
          </MenuContent>
        </Menu>
      </div>
      <Steps w={w} roles={roles} />
      <p className="mt-auto border-t pt-2 text-sm text-ink-3">{projects.length ? tx("The usual way in {0}", projects.join(", ")) : tx("No project uses it by default")}</p>
    </li>
  );
}

/** Stages in columns: those of one column can work at the same time. */
function Steps({ w, roles }: { w: Workflow; roles: AgentRole[] }) {
  const columns = useMemo(() => {
    const l = toDrafts(w.stages);
    const depth = new Map<string, number>();
    for (const s of ordered(l) ?? l) depth.set(s.uid, 1 + Math.max(-1, ...s.after.map((k) => depth.get(k) ?? -1)));
    const out: (typeof l)[] = [];
    for (const s of l) (out[depth.get(s.uid) ?? 0] ??= []).push(s);
    return out.filter((x) => x.length > 0);
  }, [w.stages]);
  return (
    <ol aria-label={tx("Stages")} className="flex items-stretch gap-1.5 overflow-x-auto pb-1">
      {columns.map((c, i) => (
        <li key={i} className="flex items-center gap-1.5">
          {i > 0 && <span aria-hidden className="w-3 shrink-0 border-t border-line-strong" />}
          <ul className="space-y-1.5">
            {c.map((s) => (
              <li key={s.uid} className="w-34 rounded-md border bg-bg px-2 py-1">
                <span className="flex items-center gap-1 [&_svg]:size-3 [&_svg]:shrink-0 [&_svg]:text-ink-3"><span className="min-w-0 flex-1 truncate font-medium" title={tr(s.name)}>{tr(s.name)}</span>{s.gate && <Hand aria-label={tx("You approve")} />}{s.verdict && <Scale aria-label={tx("Needs a PASS")} />}</span>
                <span className="block truncate text-xs text-ink-3">{tr(roles.find((r) => r.key === s.role)?.name) ?? s.role}</span>
              </li>
            ))}
          </ul>
        </li>
      ))}
    </ol>
  );
}
