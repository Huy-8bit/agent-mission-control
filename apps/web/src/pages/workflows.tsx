import { ArrowRight, Copy, Download, Hand, Lock, Pencil, Plus, Scale, Upload, Workflow as Icon } from "lucide-react";
import { Fragment, useMemo, useState } from "react";
import { Link } from "react-router";
import type { AgentRole, Workflow, WorkflowInput } from "@/api/types";
import { useFactory, useIsAdmin, useProjects, useSaveWorkflow } from "@/api/queries";
import { Body, CARD, Page, PageHeader } from "@/components/layout";
import { ModelBadge } from "@/components/model-badge";
import { RoleAvatar } from "@/components/role";
import { Empty, Gate } from "@/components/states";
import { Button } from "@/components/ui/button";
import { ImportDialog } from "@/features/library/import-dialog";
import { download, fileName, freeName, fromFile, toFile } from "@/features/library/transfer";
import { WorkflowBuilder } from "@/features/workflow/builder";
import { ordered, toDrafts, workflowRows } from "@/features/workflow/model";
import { cn } from "@/lib/cn";
import { useFilters } from "@/lib/hooks";
import { useTo } from "@/lib/nav";
import { tr, tx } from "@/lib/i18n";

const inputOf = (w: WorkflowInput): WorkflowInput => ({ name: w.name, description: w.description, stages: w.stages });

export default function WorkflowsPage() {
  const q = useFactory();
  const admin = useIsAdmin();
  const to = useTo();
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
      <PageHeader title={tx("Workflows")} intro={tx("Fixed steps for a task, done one after the other or side by side. Each step gets the results of the steps before it. Choose one when you create a task.")}
        actions={<>
          {admin && <Button variant="link" asChild><Link to={to("/transfer")}>{tx("Move the whole setup")}</Link></Button>}
          <Button disabled={!all.length} onClick={() => download("workflows.json", toFile("workflows", all.map(inputOf)))}><Download />{tx("Export all")}</Button>
          {admin && <><Button onClick={() => setImporting(true)}><Upload />{tx("Import")}</Button><Button variant="primary" onClick={fresh}><Plus />{tx("New workflow")}</Button></>}
        </>} />
      <Body>
        <Gate q={q}>
          {(f) => f.workflows.length ? (
            <ul aria-label={tx("Workflows")} className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,720px),1fr))] gap-3">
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
    <li aria-label={name} className={cn(CARD, "flex min-w-0 flex-col gap-3 p-3")}>
      <div className="flex flex-wrap items-start gap-2">
        <Icon className="mt-0.5 size-4 shrink-0 text-ink-3" aria-hidden />
        <div className="min-w-0 flex-1 basis-60">
          <h2 className="flex flex-wrap items-center gap-2 font-semibold"><span className="min-w-0 [overflow-wrap:anywhere]">{name}</span>{w.builtin && <span className="flex shrink-0 items-center gap-1 text-xs font-normal text-ink-3"><Lock className="size-3" />{tx("Built in")}</span>}</h2>
          {w.description && <p className="text-sm text-ink-2">{tr(w.description)}</p>}
        </div>
        <Button size="sm" aria-label={edit ? tx("Edit {0}", name) : tx("Open {0}", name)} onClick={onOpen}>{edit ? <Pencil /> : null}{edit ? tx("Edit") : tx("Open")}</Button>
        {admin && <Button size="sm" variant="ghost" aria-label={tx("Clone {0}", name)} onClick={onClone}><Copy />{w.builtin ? tx("Clone to change") : tx("Clone")}</Button>}
        <Button size="sm" variant="ghost" aria-label={tx("Export {0}", name)} onClick={() => download(fileName(w.name), toFile("workflows", [inputOf(w)]))}><Download />{tx("Export")}</Button>
      </div>
      <Steps w={w} roles={roles} />
      <p className="mt-auto border-t pt-2 text-sm text-ink-3">{projects.length ? tx("The usual way in {0}", projects.join(", ")) : tx("No project uses it by default")}</p>
    </li>
  );
}

/** Stages in the order of the work, from left to right (from top to bottom on a phone): those of one column can work at the same time. */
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
    <ol aria-label={tx("Stages")} className="flex flex-wrap items-stretch gap-x-1.5 gap-y-2 max-md:flex-col">
      {columns.map((c, i) => (
        <Fragment key={i}>
          {i > 0 && <li aria-hidden className="flex items-center justify-center text-ink-3"><ArrowRight className="size-4 max-md:rotate-90" /></li>}
          <li className="flex min-w-0 flex-col md:w-52">
            <ul className="flex flex-1 flex-col gap-1.5">
              {c.map((s) => {
                const role = roles.find((r) => r.key === s.role);
                const model = s.model || role?.model;
                return (
                  <li key={s.uid} className="flex flex-1 flex-col gap-2 rounded-lg border bg-bg p-2.5">
                    <div className="flex items-start gap-2">
                      <RoleAvatar role={s.role} size="sm" />
                      <div className="min-w-0 flex-1">
                        <p className="font-medium [overflow-wrap:anywhere]">{tr(s.name)}</p>
                        <p className="text-xs text-ink-3 [overflow-wrap:anywhere]">{tr(role?.name) ?? s.role}</p>
                      </div>
                    </div>
                    <p>{model ? <ModelBadge model={model} /> : <span className="text-xs text-ink-3">{tx("Model of the run")}</span>}</p>
                    {(s.gate || s.verdict) && (
                      <p className="mt-auto space-y-1 border-t pt-1.5 text-xs font-medium text-ink-2 [&>span]:flex [&>span]:items-center [&>span]:gap-1.5 [&_svg]:size-3.5 [&_svg]:shrink-0">
                        {s.verdict && <span><Scale aria-hidden />{tx("Needs a PASS")}</span>}
                        {s.gate && <span><Hand aria-hidden />{tx("You approve")}</span>}
                      </p>
                    )}
                  </li>
                );
              })}
            </ul>
          </li>
        </Fragment>
      ))}
    </ol>
  );
}
