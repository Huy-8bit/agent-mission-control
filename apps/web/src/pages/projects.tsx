import { Bot, BookOpen, Folder, FolderKanban, Inbox, Layers, Pencil, Plus, ScrollText, Share2, Workflow } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router";
import type { Factory, Project, Workspace } from "@/api/types";
import { useExecutionTargets, useFactory, useIsAdmin, useProjects, useWorkspaces } from "@/api/queries";
import { PathText } from "@/components/path";
import { Body, Page, PageHeader } from "@/components/layout";
import { Empty, Gate } from "@/components/states";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { modelName } from "@/features/factory/models";
import { newProject, ProjectDialog, type ProjectEdit } from "@/features/factory/project-dialog";
import { workspaceName } from "@/features/shell/place";
import { useFilters } from "@/lib/hooks";
import { useMachineWords } from "@/features/shell/machines";
import { tr, tx } from "@/lib/i18n";
import { useTo, useWorkspaceFilter } from "@/lib/nav";

export default function ProjectsPage() {
  const q = useProjects();
  const factory = useFactory().data;
  const workspaces = useWorkspaces().data;
  const chosen = useWorkspaceFilter();
  const admin = useIsAdmin();
  const targets = (useExecutionTargets(admin).data ?? []).filter((t, i, l) => !t.simulated && l.findIndex((x) => x.machine_id === t.machine_id) === i);
  const { get, set } = useFilters();
  const [edit, setEdit] = useState<ProjectEdit | null>(null);
  // Other pages link here: with the project to change, or with a folder that has none yet.
  const wanted = !!(get("add") || get("new"));
  const [asked] = useState(() => newProject(chosen ?? "", get("machine"), get("add")));
  const close = () => { setEdit(null); set({ add: undefined, machine: undefined, id: undefined, new: undefined }); };
  return (
    <Page>
      <PageHeader title={tx("Projects")} intro={tx("A project is one piece of work inside the workspace: its folder, its own documents and rules, and its way of working.")}
        actions={admin && <Button variant="primary" onClick={() => setEdit(newProject(chosen ?? ""))}><Plus />{tx("New project")}</Button>} />
      <Body width="table">
        <Gate q={q}>
          {(all) => {
            const old = all.find((x) => x.id === get("id"));
            const now = edit ?? (old && admin ? { id: old.id, from: old, old } : wanted && admin ? asked : null);
            const shown = (workspaces ?? []).filter((w) => !chosen || w.id === chosen);
            return (
              <div className="space-y-8">
                {shown.map((w) => (
                  <WorkspaceProjects key={w.id} w={w} titled={!chosen} projects={all.filter((p) => p.workspace_id === w.id)} factory={factory} admin={admin} onNew={() => setEdit(newProject(w.id))} onEdit={(p) => setEdit({ id: p.id, from: p, old: p })} />
                ))}
                {now && factory && workspaces && <ProjectDialog key={now.id} {...now} id={now.id} factory={factory} workspaces={workspaces} targets={targets} all={all} onClose={close} />}
              </div>
            );
          }}
        </Gate>
      </Body>
    </Page>
  );
}

function WorkspaceProjects({ w, titled, projects, factory, admin, onNew, onEdit }: { w: Workspace; titled: boolean; projects: Project[]; factory?: Factory; admin: boolean; onNew: () => void; onEdit: (p: Project) => void }) {
  const Icon = w.is_inbox ? Inbox : Layers;
  const name = workspaceName(w);
  return (
    <section aria-label={name}>
      {titled && <header className="mb-3 flex items-start gap-2">
        <Icon className="mt-1 size-4 text-ink-3" aria-hidden />
        <div className="min-w-0 flex-1">
          <h2 className="text-lg font-semibold">{name}</h2>
          <p className="text-sm text-ink-3">{w.is_inbox ? tx("Work that belongs to no workspace yet. Projects here do not share their knowledge.") : w.description || tx("{0} projects", projects.length)}</p>
        </div>
        {admin && <Button size="sm" aria-label={tx("Add a project to {0}", name)} onClick={onNew}><Plus />{tx("Add project")}</Button>}
      </header>}
      {projects.length ? (
        <ul className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,340px),1fr))] gap-3">
          {projects.map((x) => <Card key={x.id} x={x} shared={w.is_inbox ? [] : projects.filter((y) => y.id !== x.id && y.knowledge.length > 0)} factory={factory} onEdit={admin ? () => onEdit(x) : undefined} />)}
        </ul>
      ) : <Empty icon={FolderKanban} className="rounded-lg border border-dashed py-6" title={tx("No project in this workspace")}>{admin && tx("Add one, choose its folder, and tick the documents that hold its knowledge.")}</Empty>}
    </section>
  );
}

function Card({ x, shared, factory, onEdit }: { x: Project; shared: Project[]; factory?: Factory; onEdit?: () => void }) {
  const to = useTo();
  const flow = factory?.workflows.find((f) => f.id === x.workflow_id);
  const { many } = useMachineWords();
  const replaced = Object.keys(x.role_agents).length;
  return (
    <li aria-label={x.name} className="flex flex-col gap-2.5 rounded-lg border bg-surface p-3">
      <div className="flex items-start gap-2">
        <FolderKanban className="mt-0.5 size-4 shrink-0 text-ink-3" aria-hidden />
        <div className="min-w-0 flex-1">
          <h3 className="truncate font-semibold" title={x.name}><Link to={`/overview?workspace=${x.workspace_id}&project=${x.id}`} className="hover:underline">{x.name}</Link></h3>
          {x.description && <p className="line-clamp-2 text-sm text-ink-2" title={x.description}>{x.description}</p>}
        </div>
        {onEdit && <Button size="sm" aria-label={tx("Edit {0}", x.name)} onClick={onEdit}><Pencil />{tx("Edit")}</Button>}
      </div>
      <ul className="space-y-1 text-sm text-ink-2 [&_svg]:mt-0.5 [&_svg]:size-3.5 [&_svg]:shrink-0 [&_svg]:text-ink-3 [&>li]:flex [&>li]:gap-2">
        <li><Folder aria-hidden /><span className="min-w-0">{x.root ? <><PathText path={x.root} />{many && x.machine_name && <span className="text-xs text-ink-3"> · {x.machine_name}</span>}</> : <span className="text-ink-3">{tx("No folder yet")}</span>}</span></li>
        <li><BookOpen aria-hidden /><span className="min-w-0"><Link className="hover:underline" to={to("/knowledge", { workspace: x.workspace_id })}>{x.knowledge.length ? tx("{0} knowledge sources", x.knowledge.length) : tx("No knowledge source yet")}</Link></span></li>
        {shared.length > 0 && <li><Share2 aria-hidden /><span className="min-w-0">{tx("Also uses the knowledge of {0}", shared.map((y) => y.name).join(", "))}</span></li>}
        <li><Workflow aria-hidden /><span className="min-w-0">{flow ? <Link className="hover:underline" to={to("/workflows", { id: flow.id })}>{tr(flow.name)}</Link> : tx("One agent")}{x.model && <span className="text-ink-3"> · {modelName(x.model)}</span>}</span></li>
        {x.rules && <li><ScrollText aria-hidden /><span className="line-clamp-1" title={x.rules}>{x.rules}</span></li>}
        {replaced > 0 && <li><Bot aria-hidden /><span>{tx("Uses {0} agents of the project", replaced)}</span></li>}
      </ul>
      {x.scanned_at && <p className="mt-auto text-xs text-ink-3">{tx("Looked through")} <RelTime at={x.scanned_at} /></p>}
    </li>
  );
}
