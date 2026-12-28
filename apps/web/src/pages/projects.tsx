import { Bot, BookOpen, Cpu, Folder, FolderKanban, Inbox, Layers, ListChecks, Pencil, Plus, ScrollText, Share2, Workflow } from "lucide-react";
import { useState, type ReactNode } from "react";
import { Link } from "react-router";
import type { Factory, Project, Workspace } from "@/api/types";
import { useExecutionTargets, useFactory, useIsAdmin, useProjects, useTasks, useWorkspaces } from "@/api/queries";
import { PathText } from "@/components/path";
import { Body, CARD, Clamp, Page, PageHeader } from "@/components/layout";
import { Empty, Gate } from "@/components/states";
import { StatusPill } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { modelName } from "@/features/factory/models";
import { newProject, ProjectDialog, type ProjectEdit } from "@/features/factory/project-dialog";
import { workspaceName } from "@/features/shell/place";
import { cn } from "@/lib/cn";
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
  const running = usePerProject("running", chosen), waiting = usePerProject("attention", chosen);
  const targets = (useExecutionTargets(admin).data ?? []).filter((t, i, l) => !t.simulated && l.findIndex((x) => x.machine_id === t.machine_id) === i);
  const { get, set } = useFilters();
  const [edit, setEdit] = useState<ProjectEdit | null>(null);
  // Other pages link here: with the project to change, or with a folder that has none yet.
  const wanted = !!(get("add") || get("new"));
  const [asked] = useState(() => newProject(chosen ?? "", get("machine"), get("add")));
  const close = () => { setEdit(null); set({ add: undefined, machine: undefined, id: undefined, new: undefined }); };
  return (
    <Page>
      <PageHeader title={tx("Projects")} intro={tx("A project tells the agents where to work, what to read and which rules to follow.")}
        actions={admin && !!q.data?.length && <Button variant="primary" onClick={() => setEdit(newProject(chosen ?? ""))}><Plus />{tx("New project")}</Button>} />
      <Body>
        <Gate q={q}>
          {(all) => {
            const old = all.find((x) => x.id === get("id"));
            const now = edit ?? (old && admin ? { id: old.id, from: old, old } : wanted && admin ? asked : null);
            const shown = (workspaces ?? []).filter((w) => !chosen || w.id === chosen);
            return (
              <div className="space-y-8">
                {!all.length && <FirstProject onNew={admin ? () => setEdit(newProject(chosen ?? "")) : undefined} />}
                {all.length > 0 && shown.map((w) => (
                  <WorkspaceProjects key={w.id} w={w} titled={!chosen} projects={all.filter((p) => p.workspace_id === w.id)} factory={factory} running={running} waiting={waiting} admin={admin} onNew={() => setEdit(newProject(w.id))} onEdit={(p) => setEdit({ id: p.id, from: p, old: p })} />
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

/** Undefined: not known, because the list is still loading or was cut off. */
type Counts = ((project: string) => number) | undefined;
function usePerProject(view: "running" | "attention", workspace_id: string | undefined): Counts {
  const q = useTasks({ view, workspace_id }, 200);
  if (!q.data || q.hasNextPage) return undefined;
  const n = new Map<string, number>();
  for (const t of q.rows) if (t.project_id) n.set(t.project_id, (n.get(t.project_id) ?? 0) + 1);
  return (id) => n.get(id) ?? 0;
}

function FirstProject({ onNew }: { onNew?: () => void }) {
  const steps = [
    { icon: Folder, title: tx("Choose its folder"), text: tx("Where the agents work.") },
    { icon: BookOpen, title: tx("Tick its documents"), text: tx("What agents read before they decide something.") },
    { icon: ListChecks, title: tx("Give it a task"), text: tx("A supervisor splits it and workers carry it out.") },
  ];
  return (
    <Empty icon={FolderKanban} className="rounded-lg border border-dashed bg-surface" title={tx("Start with your first project")}
      action={onNew && <Button variant="primary" onClick={onNew}><Plus />{tx("New project")}</Button>}>
      <ol className="mt-3 space-y-2 text-left">
        {steps.map((s, i) => <li key={s.title} className="flex gap-2.5"><s.icon className="mt-0.5 size-4 shrink-0 text-ink-2" aria-hidden /><span><span className="font-medium text-ink">{i + 1}. {s.title}</span> · {s.text}</span></li>)}
      </ol>
    </Empty>
  );
}

function WorkspaceProjects({ w, titled, projects, factory, running, waiting, admin, onNew, onEdit }: { w: Workspace; titled: boolean; projects: Project[]; factory?: Factory; running: Counts; waiting: Counts; admin: boolean; onNew: () => void; onEdit: (p: Project) => void }) {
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
        <ul className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,400px),1fr))] gap-3">
          {projects.map((x) => <Card key={x.id} x={x} shared={w.is_inbox ? [] : projects.filter((y) => y.id !== x.id && y.knowledge.length > 0)} factory={factory} running={running?.(x.id)} waiting={waiting?.(x.id)} onEdit={admin ? () => onEdit(x) : undefined} />)}
        </ul>
      ) : <Empty icon={FolderKanban} className="rounded-lg border border-dashed py-6" title={tx("No project in this workspace")}>{admin && tx("Add one, choose its folder, and tick the documents that hold its knowledge.")}</Empty>}
    </section>
  );
}

function Fact({ icon: Icon, label, children }: { icon: typeof Folder; label: string; children: ReactNode }) {
  return (
    <div className="flex gap-2">
      <Icon className="mt-0.5 size-3.5 shrink-0 text-ink-3" aria-hidden />
      <dt className="w-24 shrink-0 text-ink-3">{label}</dt>
      <dd className="min-w-0 flex-1 [overflow-wrap:anywhere]">{children}</dd>
    </div>
  );
}

function Card({ x, shared, factory, running, waiting, onEdit }: { x: Project; shared: Project[]; factory?: Factory; running?: number; waiting?: number; onEdit?: () => void }) {
  const to = useTo();
  const flow = factory?.workflows.find((f) => f.id === x.workflow_id);
  const { many } = useMachineWords();
  const replaced = Object.keys(x.role_agents).length;
  const tasks = `/tasks?workspace=${x.workspace_id}&project=${x.id}`;
  return (
    <li aria-label={x.name} className={cn(CARD, "flex min-w-0 flex-col gap-3 p-3.5")}>
      <div className="flex items-start gap-2.5">
        <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-hover text-ink-2"><FolderKanban className="size-4" aria-hidden /></span>
        <div className="min-w-0 flex-1">
          <h3 className="text-md font-semibold [overflow-wrap:anywhere]"><Link to={`/overview?workspace=${x.workspace_id}&project=${x.id}`} className="hover:underline">{x.name}</Link></h3>
          {x.description && <Clamp lines={3} className="text-sm text-ink-2">{x.description}</Clamp>}
        </div>
        {onEdit && <Button size="sm" variant="ghost" aria-label={tx("Edit {0}", x.name)} onClick={onEdit}><Pencil />{tx("Edit")}</Button>}
      </div>
      {running === undefined || waiting === undefined ? null : (
        <p className="flex flex-wrap items-center gap-2">
          {waiting > 0 && <Link to={tasks}><StatusPill status="WAITING_FOR_USER" label={tx("{0} waiting for you", waiting)} /></Link>}
          {running > 0 && <Link to={tasks}><StatusPill status="RUNNING" label={tx("{0} running", running)} /></Link>}
          {!waiting && !running && <span className="text-sm text-ink-3">{tx("Nothing is running")}</span>}
          <Link to={tasks} className="ml-auto text-sm text-accent hover:underline">{tx("Open its tasks")}</Link>
        </p>
      )}
      <dl className="space-y-1.5 border-t pt-2.5 text-sm">
        <Fact icon={Folder} label={tx("Folder")}>{x.root ? <><PathText path={x.root} />{many && x.machine_name && <span className="text-xs text-ink-3"> · {x.machine_name}</span>}</> : <span className="text-ink-3">{tx("No folder yet")}</span>}</Fact>
        <Fact icon={BookOpen} label={tx("Knowledge")}>
          <Link className="hover:underline" to={to("/knowledge", { workspace: x.workspace_id })}>{x.knowledge.length ? tx("{0} knowledge sources", x.knowledge.length) : tx("No knowledge source yet")}</Link>
          {shared.length > 0 && <span className="flex items-start gap-1 text-xs text-ink-3"><Share2 className="mt-0.5 size-3 shrink-0" aria-hidden />{tx("Also uses the knowledge of {0}", shared.map((y) => y.name).join(", "))}</span>}
        </Fact>
        <Fact icon={Cpu} label={tx("Model")}>
          {x.model || x.subagent_model
            ? [x.model && tx("Supervisor: {0}", modelName(x.model)), x.subagent_model && tx("All workers: {0}", modelName(x.subagent_model))].filter(Boolean).join(" · ")
            : tx("Each role uses its own")}
        </Fact>
        <Fact icon={Workflow} label={tx("Way of work")}>{flow ? <Link className="hover:underline" to={to("/workflows", { id: flow.id })}>{tr(flow.name)}</Link> : tx("Automatic")}</Fact>
        {x.rules && <Fact icon={ScrollText} label={tx("Rules")}><Clamp className="whitespace-pre-line">{x.rules}</Clamp></Fact>}
        {replaced > 0 && <Fact icon={Bot} label={tx("Agents")}>{tx("Uses {0} agents of the project", replaced)}
          <ul className="text-xs text-ink-3">{Object.entries(x.role_agents).map(([key, name]) => <li key={key}>{tr(factory?.roles.find((r) => r.key === key)?.name) ?? key} → <span className="mono">{name}</span></li>)}</ul>
        </Fact>}
      </dl>
      {x.scanned_at && <p className="mt-auto text-xs text-ink-3">{tx("Looked through")} <RelTime at={x.scanned_at} /></p>}
    </li>
  );
}
