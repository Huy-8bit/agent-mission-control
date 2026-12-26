import { Bot, Copy, Download, Ellipsis, FlaskConical, FolderKanban, Lock, Pencil, Plus, Upload, Workflow as Flow } from "lucide-react";
import { useMemo, useState } from "react";
import { Link } from "react-router";
import type { AgentRole, Project, Workflow } from "@/api/types";
import { useExecutionTargets, useFactory, useIsAdmin, useProjects, useSaveRole } from "@/api/queries";
import { Body, Page, PageHeader } from "@/components/layout";
import { Empty, Gate } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Tip } from "@/components/ui/overlay";
import { UrlSearch } from "@/features/filters";
import { allModels, effortName, modelName } from "@/features/factory/models";
import { ImportDialog } from "@/features/library/import-dialog";
import { BLANK, cloneRole, inputOf, roleRows, type RoleInput } from "@/features/library/role";
import { RoleDialog } from "@/features/library/role-dialog";
import { download, fileName, fromFile, toFile } from "@/features/library/transfer";
import { TryDialog } from "@/features/library/try-dialog";
import { useFilters } from "@/lib/hooks";
import { tr, tx } from "@/lib/i18n";
import { useTo, useWorkspaceFilter } from "@/lib/nav";

type Edit = { id: string; from: RoleInput; old?: AgentRole };

export default function LibraryPage() {
  const q = useFactory();
  const admin = useIsAdmin();
  const models = allModels(useExecutionTargets(admin).data);
  const projects = useProjects().data ?? [];
  const { get, set } = useFilters();
  const [edit, setEdit] = useState<Edit | null>(null);
  const [importing, setImporting] = useState(false);
  const [test, setTest] = useState<AgentRole | null>(null);
  const save = useSaveRole();
  const needle = get("q")?.toLowerCase();
  const roles = q.data?.roles ?? [];
  // Other pages link to one agent.
  const asked = admin ? roles.find((r) => r.id === get("role")) : undefined;
  const now = edit ?? (asked ? { id: asked.id, from: inputOf(asked), old: asked } : null);
  const close = () => { setEdit(null); set({ role: undefined }); };
  const stagesOf = (key: string) => (q.data?.workflows ?? []).filter((w) => w.stages.some((s) => s.role === key));
  return (
    <Page>
      <PageHeader title={tx("Agent library")} intro={tx("Specialists: when to use one, how it works, and which model and tools it has. A run may call them as sub-agents, and every stage of a workflow is done by one.")}
        actions={<>
          <Button onClick={() => download("agents.json", toFile("roles", roles.map(inputOf)))} disabled={!roles.length}><Download />{tx("Export all")}</Button>
          {admin && <><Button onClick={() => setImporting(true)}><Upload />{tx("Import")}</Button><Button variant="primary" onClick={() => setEdit({ id: crypto.randomUUID(), from: BLANK })}><Plus />{tx("New agent")}</Button></>}
        </>}>
        <UrlSearch placeholder={tx("Find an agent")} />
      </PageHeader>
      <Body width="table">
        <Gate q={q}>
          {(f) => {
            const shown = f.roles.filter((r) => !needle || [r.name, tr(r.name), r.key, r.description, tr(r.description)].join(" ").toLowerCase().includes(needle));
            return (
              <div className="space-y-8">
                {shown.length ? (
                  <ul aria-label={tx("Agents of the library")} className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,330px),1fr))] gap-3">
                    {shown.map((r) => <RoleCard key={r.id} r={r} models={models} admin={admin} workflows={stagesOf(r.key)} projects={projects.filter((p) => p.role_agents[r.key])}
                      onEdit={() => setEdit({ id: r.id, from: inputOf(r), old: r })} onClone={() => setEdit({ id: crypto.randomUUID(), from: cloneRole(r, f.roles) })} onTry={() => setTest(r)} />)}
                  </ul>
                ) : <Empty icon={Bot} title={tx("No agent matches")} />}
                <ProjectAgents projects={projects} needle={needle} />
              </div>
            );
          }}
        </Gate>
      </Body>
      {now && q.data && <RoleDialog key={now.id} {...now} roles={roles} used={stagesOf(now.old?.key ?? "").map((w) => tr(w.name))} models={models} onClose={close} />}
      {importing && <ImportDialog title={tx("Import agents")} parse={(text) => roleRows(fromFile("roles", text), roles)} save={(id, body) => save.mutateAsync({ id, body })} onClose={() => setImporting(false)} />}
      {test && <TryDialog role={test} onClose={() => setTest(null)} />}
    </Page>
  );
}

const Chip = ({ children, title }: { children: React.ReactNode; title?: string }) => <span title={title} className="rounded-sm border bg-bg px-1.5 py-px text-xs text-ink-2">{children}</span>;

function RoleCard({ r, models, admin, workflows, projects, onEdit, onClone, onTry }: { r: AgentRole; models: ReturnType<typeof allModels>; admin: boolean; workflows: Workflow[]; projects: Project[]; onEdit: () => void; onClone: () => void; onTry: () => void }) {
  const to = useTo();
  const name = tr(r.name);
  return (
    <li aria-label={name} className="flex flex-col gap-2.5 rounded-lg border bg-surface p-3">
      <div className="flex items-start gap-2">
        <Bot className="mt-0.5 size-4 shrink-0 text-ink-3" aria-hidden />
        <div className="min-w-0 flex-1">
          <h2 className="flex items-center gap-1.5 font-semibold"><span className="truncate" title={name}>{name}</span>{r.builtin && <Tip content={tx("Comes with Mission Control. You may change it, but not delete it.")}><Lock className="size-3 shrink-0 text-ink-3" aria-label={tx("Built in")} /></Tip>}</h2>
          <p className="mono truncate text-xs text-ink-3">{r.key}</p>
        </div>
        {admin && <Button size="sm" aria-label={tx("Edit {0}", name)} onClick={onEdit}><Pencil />{tx("Edit")}</Button>}
        <Menu>
          <MenuTrigger asChild><Button variant="ghost" size="iconSm" aria-label={tx("More for {0}", name)}><Ellipsis /></Button></MenuTrigger>
          <MenuContent align="end">
            {admin && <MenuItem onSelect={onClone}><Copy />{tx("Clone")}</MenuItem>}
            <MenuItem onSelect={() => download(fileName(r.key), toFile("roles", [inputOf(r)]))}><Download />{tx("Export")}</MenuItem>
            {admin && r.subagent && <MenuItem onSelect={onTry}><FlaskConical />{tx("Test with a task")}</MenuItem>}
          </MenuContent>
        </Menu>
      </div>
      <p className="line-clamp-3 text-sm text-ink-2" title={tr(r.description)}>{tr(r.description)}</p>
      <p className="flex flex-wrap gap-1.5">
        <Chip title={tx("Model")}>{r.model ? modelName(r.model, models) : tx("Model of the run")}</Chip>
        {r.effort && <Chip title={tx("Effort")}>{tx("Effort")}: {effortName(r.effort)}</Chip>}
        <Chip>{r.read_only ? tx("Does not edit files") : tx("May edit files")}</Chip>
        <Chip title={r.tools.join(", ") || undefined}>{r.tools.length ? tx("{0} tools", r.tools.length) : tx("All tools")}</Chip>
        {r.skills.length > 0 && <Chip title={r.skills.join(", ")}>{tx("{0} skills", r.skills.length)}</Chip>}
      </p>
      <ul className="mt-auto space-y-1 border-t pt-2 text-sm text-ink-3 [&_svg]:mt-0.5 [&_svg]:size-3.5 [&_svg]:shrink-0 [&>li]:flex [&>li]:gap-1.5">
        <li><Bot aria-hidden />{r.subagent ? tx("Every run may call it as a sub-agent") : tx("Not offered as a sub-agent")}</li>
        <li><Flow aria-hidden /><span className="min-w-0">{workflows.length ? workflows.map((w, i) => <span key={w.id}>{i > 0 && ", "}<Link className="text-ink-2 hover:underline" to={to("/workflows", { id: w.id })}>{tr(w.name)}</Link></span>) : tx("In no workflow")}</span></li>
        {projects.length > 0 && <li><FolderKanban aria-hidden /><span className="min-w-0">{tx("Replaced by an agent of the project in {0}", projects.map((p) => p.name).join(", "))}</span></li>}
      </ul>
    </li>
  );
}

/** Agents that the folders of the projects define themselves. The files belong to the project, so they are only shown. */
function ProjectAgents({ projects, needle }: { projects: Project[]; needle?: string }) {
  const to = useTo();
  const workspace = useWorkspaceFilter();
  const rows = useMemo(() => projects.filter((p) => !workspace || p.workspace_id === workspace).map((p) => ({ p, agents: (p.scan?.agents ?? []).filter((a) => !needle || `${a.name} ${a.description ?? ""}`.toLowerCase().includes(needle)) })).filter((x) => x.agents.length), [projects, needle, workspace]);
  return (
    <section aria-label={tx("Agents of the projects")}>
      <h2 className="font-semibold">{tx("Agents of the projects")}</h2>
      <p className="mb-3 text-sm text-ink-3">{tx("Found in the folders of the projects at the last look. They are changed there, not here. A project can let one of them take the place of an agent above.")}</p>
      {rows.length ? rows.map(({ p, agents }) => (
        <div key={p.id} className="mb-4">
          <h3 className="mb-1.5 flex items-center gap-2 text-sm font-medium"><FolderKanban className="size-3.5 text-ink-3" aria-hidden />{p.name}<Link className="text-sm font-normal text-accent hover:underline" to={to("/projects", { id: p.id })}>{tx("Open the project")}</Link></h3>
          <ul className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,330px),1fr))] gap-2">
            {agents.map((a) => (
              <li key={a.name} className="rounded-md border border-dashed px-3 py-2">
                <p className="flex items-center gap-2"><span className="mono truncate font-medium" title={a.name}>{a.name}</span>{a.model && <Chip>{a.model}</Chip>}{Object.entries(p.role_agents).filter(([, x]) => x === a.name).map(([key]) => <Chip key={key}>{tx("works as {0}", key)}</Chip>)}</p>
                {a.description && <p className="line-clamp-2 text-sm text-ink-3" title={a.description}>{a.description}</p>}
              </li>
            ))}
          </ul>
        </div>
      )) : <p className="text-sm text-ink-3">{tx("None were found. Edit a project and look for documents to search its folder again.")}</p>}
    </section>
  );
}
