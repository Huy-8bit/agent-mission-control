import { Bot, Download, FolderKanban, Plus, TriangleAlert, Upload } from "lucide-react";
import { useMemo, useState } from "react";
import { Link } from "react-router";
import type { AgentRole, Project } from "@/api/types";
import { useExecutionTargets, useFactory, useIsAdmin, useProjects, useSaveRole } from "@/api/queries";
import { Body, CARD, Clamp, Page, PageHeader } from "@/components/layout";
import { ModelBadge } from "@/components/model-badge";
import { RoleAvatar } from "@/components/role";
import { Empty, Gate } from "@/components/states";
import { Button } from "@/components/ui/button";
import { UrlSearch } from "@/features/filters";
import { allModels, modelName } from "@/features/factory/models";
import { HowItWorks } from "@/features/library/how-it-works";
import { ImportDialog } from "@/features/library/import-dialog";
import { BLANK, cloneRole, inputOf, roleRows, type RoleInput } from "@/features/library/role";
import { RoleCard } from "@/features/library/role-card";
import { RoleDialog } from "@/features/library/role-dialog";
import { download, fromFile, toFile } from "@/features/library/transfer";
import { TryDialog } from "@/features/library/try-dialog";
import { cn } from "@/lib/cn";
import { useFilters } from "@/lib/hooks";
import { tr, tx } from "@/lib/i18n";
import { useTo, useWorkspaceFilter } from "@/lib/nav";

type Edit = { id: string; from: RoleInput; old?: AgentRole };

export default function LibraryPage() {
  const q = useFactory();
  const admin = useIsAdmin();
  const to = useTo();
  const models = allModels(useExecutionTargets(admin).data);
  const projects = useProjects().data ?? [];
  const workspace = useWorkspaceFilter();
  const here = projects.filter((p) => !workspace || p.workspace_id === workspace);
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
      <PageHeader title={tx("Agents and models")} intro={tx("Who does which part of a task, and with which model. Change a model right on its card.")}
        actions={<>
          {admin && <Button variant="link" asChild><Link to={to("/transfer")}>{tx("Move the whole setup")}</Link></Button>}
          <Button onClick={() => download("agents.json", toFile("roles", roles.map(inputOf)))} disabled={!roles.length}><Download />{tx("Export all")}</Button>
          {admin && <><Button onClick={() => setImporting(true)}><Upload />{tx("Import")}</Button><Button variant="primary" onClick={() => setEdit({ id: crypto.randomUUID(), from: BLANK })}><Plus />{tx("New agent")}</Button></>}
        </>}>
        <UrlSearch placeholder={tx("Find an agent")} />
      </PageHeader>
      <Body>
        <Gate q={q}>
          {(f) => {
            const shown = f.roles.filter((r) => !needle || [r.name, tr(r.name), r.key, r.description, tr(r.description)].join(" ").toLowerCase().includes(needle));
            const card = (r: AgentRole) => <RoleCard key={r.id} r={r} models={models} admin={admin} workflows={stagesOf(r.key)} projects={projects.filter((p) => p.role_agents[r.key])}
              onEdit={() => setEdit({ id: r.id, from: inputOf(r), old: r })} onClone={() => setEdit({ id: crypto.randomUUID(), from: cloneRole(r, f.roles) })} onTry={() => setTest(r)} />;
            return (
              <div className="space-y-8">
                {!needle && <HowItWorks />}
                <Overrides projects={here} models={models} />
                {!needle && <Supervisor projects={here} models={models} />}
                {shown.length ? <ul aria-label={tx("Agents of the library")} className="space-y-6">{GROUPS.map((g) => {
                  const rows = shown.filter((r) => groupOf(r.model, models) === g.id);
                  return rows.length ? (
                    <li key={g.id}>
                      <div className="mb-2">
                        <h2 className="flex flex-wrap items-center gap-2 text-md font-semibold">{g.title}{["strong", "balanced", "fast"].includes(g.id) && <ModelBadge model={`@${g.id}`} />}</h2>
                        <p className="text-sm text-ink-3">{g.why}</p>
                      </div>
                      <ul aria-label={g.title} className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,300px),1fr))] gap-3">{rows.map(card)}</ul>
                    </li>
                  ) : null;
                })}</ul> : <Empty icon={Bot} title={tx("No agent matches")} />}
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

const GROUPS: { id: string; title: string; why: string }[] = [
  { id: "strong", title: tx("Strongest models"), why: tx("For planning, difficult changes and checking, where a mistake costs the most.") },
  { id: "balanced", title: tx("Balanced models"), why: tx("For the everyday building and writing: good results at a moderate cost.") },
  { id: "fast", title: tx("Fast models"), why: tx("For searching, reading and small clear edits: quick and cheap.") },
  { id: "run", title: tx("Same model as the run"), why: tx("These use whatever model the task was started with.") },
  { id: "other", title: tx("A model chosen by name"), why: tx("These always use one named model.") },
];
/** The strength is what the role or the provider says. It is not guessed from the name of a model. */
function groupOf(model: string, models: ReturnType<typeof allModels>): string {
  if (!model) return "run";
  const tier = model.startsWith("@") ? model.slice(1) : models.find((m) => m.id === model)?.tier;
  return tier === "strong" || tier === "balanced" || tier === "fast" ? tier : "other";
}

/** A project that names one model for all workers wins over every card below. */
function Overrides({ projects, models }: { projects: Project[]; models: ReturnType<typeof allModels> }) {
  const to = useTo();
  const rows = projects.filter((p) => p.subagent_model);
  if (!rows.length) return null;
  return (
    <div role="note" className="flex items-start gap-2.5 rounded-lg border border-warn/40 bg-warn-soft px-3 py-2.5 text-sm">
      <TriangleAlert className="mt-0.5 size-4 shrink-0 text-warn" aria-hidden />
      <ul className="min-w-0 space-y-1">{rows.map((p) => (
        <li key={p.id}>{tx("In project {0}, all workers use {1}. This overrides the models chosen here.", p.name, modelName(p.subagent_model, models))} <Link className="text-accent underline" to={to("/projects", { id: p.id })}>{tx("Change it in the project")}</Link></li>
      ))}</ul>
    </div>
  );
}

/** The supervisor is not a role of the library. It is shown so that the picture is complete. */
function Supervisor({ projects, models }: { projects: Project[]; models: ReturnType<typeof allModels> }) {
  const own = projects.filter((p) => p.model);
  return (
    <section aria-label={tx("Supervisor")} className={cn(CARD, "flex flex-wrap items-start gap-3 p-3")}>
      <RoleAvatar main size="lg" />
      <div className="min-w-0 flex-1 basis-56">
        <h2 className="flex flex-wrap items-center gap-2 text-md font-semibold">{tx("Supervisor")}<ModelBadge model="@strong" /></h2>
        <p className="text-sm text-ink-2">{tx("Reads the task, splits it, gives each part to a worker and brings the results together. It uses the strongest model, unless a task or a project chooses another.")}</p>
        {own.length > 0 && <p className="mt-1 text-xs text-ink-3">{own.map((p) => tx("Project {0} chooses {1}.", p.name, modelName(p.model, models))).join(" ")}</p>}
      </div>
    </section>
  );
}

const Chip = ({ children }: { children: React.ReactNode }) => <span className="rounded-sm border bg-bg px-1.5 py-px text-xs text-ink-2">{children}</span>;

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
                <p className="flex flex-wrap items-center gap-2"><span className="mono min-w-0 font-medium [overflow-wrap:anywhere]">{a.name}</span>{a.model && <Chip>{a.model}</Chip>}{Object.entries(p.role_agents).filter(([, x]) => x === a.name).map(([key]) => <Chip key={key}>{tx("works as {0}", key)}</Chip>)}</p>
                {a.description && <Clamp className="text-sm text-ink-3">{a.description}</Clamp>}
              </li>
            ))}
          </ul>
        </div>
      )) : <p className="text-sm text-ink-3">{tx("None were found. Edit a project and look for documents to search its folder again.")}</p>}
    </section>
  );
}
