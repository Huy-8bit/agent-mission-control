import { BookOpen, Download, FolderKanban, Plus, RefreshCw } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router";
import { useCheck, useKnowledge, type Entry, type Issue, type Scope, type Source } from "@/api/knowledge";
import { useIsAdmin, useMachines, useSaveProject, useSaveWorkspace } from "@/api/queries";
import type { Project, Workspace } from "@/api/types";
import { Disclosure } from "@/components/layout";
import { Empty, ErrorState, RowSkeleton } from "@/components/states";
import { Button } from "@/components/ui/button";
import { fullPath, inputOf } from "@/features/factory/sources";
import { useFilters } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { useTo, workspaceName } from "@/lib/nav";
import { AddDialog } from "./add-dialog";
import { ExportDialog } from "./export-dialog";
import { History, Proposals } from "./history";
import { Issues, type IssueAction } from "./issues";
import { ProjectSources } from "./project";
import { DocumentSearch } from "./search";
import { Common } from "./shared";
import type { RowActions } from "./source-row";
import { placesOf } from "./targets";
import { TidyStart, type TidyDraft } from "./tidy-start";

/** What the rows of one workspace share: which one is being edited, and how to read or tidy a source. */
export type RowContext = {
  editing: (scopeId: string) => string | undefined;
  edit: (scopeId: string, path: string | undefined) => void;
  add: (targetId: string) => void;
  read: (kind: "workspace" | "project", id: string, scope: Scope | undefined, k: Source, entry: Entry | undefined) => Pick<RowActions, "open" | "tidy">;
  /** Something was saved: the machines can look again. */
  saved: () => void;
};

const matches = (needle: string | undefined) => (k: Source) => !needle || `${k.title ?? ""} ${k.path} ${k.about} ${k.group ?? ""}`.toLowerCase().includes(needle);

export function WorkspaceKnowledge({ w, titled, projects, needle }: { w: Workspace; titled: boolean; projects: Project[]; needle?: string }) {
  const admin = useIsAdmin();
  const to = useTo();
  const { set } = useFilters();
  const overview = useKnowledge(w.id);
  const check = useCheck(w.id);
  const machines = useMachines().data;
  const saveWorkspace = useSaveWorkspace(), saveProject = useSaveProject();
  const [editing, setEditing] = useState<{ scope: string; path: string }>();
  const [adding, setAdding] = useState<string>();
  const [exporting, setExporting] = useState(false);
  const [tidy, setTidy] = useState<TidyDraft>();

  const scopes = overview.data?.scopes;
  const scopeOf = (id: string) => scopes?.find((s) => s.id === id);
  const places = placesOf(w, projects);
  const offline = machines?.filter((m) => !m.connected && scopes?.some((s) => s.machine_id === m.id || s.entries.some((e) => e.check?.machine_id === m.id))) ?? [];
  const rows = projects.map((p) => ({ p, sources: p.knowledge.filter(matches(needle)) })).filter((r) => !needle || r.sources.length);

  const ctx: RowContext = {
    editing: (scope) => (editing?.scope === scope ? editing.path : undefined),
    edit: (scope, path) => setEditing(path === undefined ? undefined : { scope, path }),
    add: setAdding,
    saved: () => { if (admin) check.mutate(); },
    read: (kind, id, scope, k, entry) => {
      const c = entry?.check;
      const at = c?.machine_id ?? scope?.machine_id;
      const full = entry?.full_path ?? fullPath(scope?.root ?? null, k.path);
      if (!c || c.status !== "ok" || !at || !full) return {};
      const folder = c.kind === "directory";
      return {
        open: () => set({ read: full, at, dir: folder ? full : null, doc: folder ? null : full }, { push: true }),
        tidy: admin && folder ? () => setTidy({ target: { kind, id }, path: k.path, machine_id: at, machine_name: c.machine_name }) : undefined,
      };
    },
  };

  const nameOf = (kind: Issue["scope_kind"], id: string) => (kind === "workspace" ? tx("Shared by the whole workspace") : (projects.find((p) => p.id === id)?.name ?? scopeOf(id)?.name ?? tx("Unknown project")));
  const actionsOf = (i: Issue): IssueAction[] => {
    if (!admin) return [];
    const list = i.scope_kind === "workspace" ? w.knowledge : (projects.find((p) => p.id === i.scope_id)?.knowledge ?? []);
    const source = list.find((k) => k.path === i.path);
    if (i.kind === "unchecked") return [{ label: tx("Check again"), run: () => check.mutate() }];
    if (!source) return [];
    if (i.kind === "no_about") return [{ label: tx("Write a note"), run: () => ctx.edit(i.scope_id, i.path) }];
    if (i.kind === "no_index") {
      const open = ctx.read(i.scope_kind, i.scope_id, scopeOf(i.scope_id), source, scopeOf(i.scope_id)?.entries.find((e) => e.path === i.path)).tidy;
      return open ? [{ label: tx("Tidy with AI"), run: open }] : [];
    }
    if (i.kind === "secret") return [];
    const remove = () => {
      const knowledge = list.filter((k) => k !== source);
      const then = { onSuccess: () => ctx.saved() };
      const p = projects.find((x) => x.id === i.scope_id);
      if (i.scope_kind === "workspace") saveWorkspace.mutate({ id: w.id, body: { knowledge } }, then);
      else if (p) saveProject.mutate({ id: p.id, body: { ...inputOf(p), knowledge } }, then);
    };
    return [{ label: tx("Remove"), run: remove, confirm: tx("{0} is no longer named to the agents. The files stay on the machine.", i.path) }];
  };

  return (
    <section aria-label={workspaceName(w)} className="space-y-6">
      <div className="flex flex-wrap items-center gap-2">
        {titled && <h2 className="min-w-0 text-lg font-semibold [overflow-wrap:anywhere]">{workspaceName(w)}</h2>}
        {admin && (
          <span className="ml-auto flex flex-wrap gap-2">
            <Button size="sm" disabled={check.isPending} onClick={() => check.mutate()}><RefreshCw className={check.isPending ? "animate-spin motion-reduce:animate-none" : undefined} />{check.isPending ? tx("Checking…") : tx("Check again")}</Button>
            {places.length > 0 && <Button size="sm" onClick={() => setAdding(places[0]?.id)}><Plus />{tx("Add documents")}</Button>}
            {places.length > 0 && <Button size="sm" onClick={() => setExporting(true)}><Download />{tx("Export")}</Button>}
          </span>
        )}
      </div>
      <DocumentSearch w={w} projects={projects} />
      {/* One column on a small screen, in this order. With room, what needs a look and what happened stand beside the sources. */}
      <div className="grid grid-cols-[minmax(0,1fr)] items-start gap-6 @min-[1400px]:grid-cols-[minmax(0,1fr)_minmax(0,30rem)]">
        <div className="min-w-0 space-y-6 empty:hidden @min-[1400px]:col-start-2">
          {offline.map((m) => <p key={m.id} role="status" className="rounded-md bg-warn-soft px-3 py-2 text-sm">{tx("{0} is offline. Its sources show what was seen last.", m.display_name || m.hostname)}</p>)}
          {overview.data && <Issues issues={overview.data.issues} nameOf={nameOf} actionsOf={actionsOf} />}
          <Proposals workspaceId={w.id} />
        </div>
        <div className="min-w-0 space-y-6 @min-[1400px]:col-start-1 @min-[1400px]:row-span-2 @min-[1400px]:row-start-1">
          {overview.isPending && <RowSkeleton rows={2} />}
          {overview.error && !overview.data && <ErrorState className="rounded-lg border py-6" error={overview.error} retry={() => void overview.refetch()} />}
          {w.is_inbox ? <p className="text-sm text-ink-3">{tx("Projects here do not share: each run gets only the sources of its own project.")}</p>
            : <Common w={w} scope={scopeOf(w.id)} sources={w.knowledge.filter(matches(needle))} ctx={ctx} />}
          <div className="space-y-3">
            <header>
              <h2 className="flex items-center gap-2 font-semibold"><FolderKanban className="size-4 text-ink-3" strokeWidth={1.75} aria-hidden />{tx("Of each project")}</h2>
              {!w.is_inbox && <p className="mt-0.5 max-w-[110ch] text-sm text-ink-3">{tx("The agents of a project read these first. The other projects of the workspace are told about the documents too, but not about the rules.")}</p>}
            </header>
            {!projects.length ? <Empty icon={BookOpen} className="rounded-lg border border-dashed py-6" title={tx("No project in this workspace")} action={admin && <Button size="sm" asChild><Link to={to("/projects", { workspace: w.id, new: "1" })}>{tx("Add project")}</Link></Button>}>{tx("A project has a folder, documents and rules of its own, and uses those of the workspace.")}</Empty>
              : rows.length ? <div className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,640px),1fr))] items-start gap-3">{rows.map(({ p, sources }) => <ProjectSources key={p.id} p={p} w={w} scope={scopeOf(p.id)} sources={sources} ctx={ctx} />)}</div>
              : <p className="text-sm text-ink-3">{tx("No source matches here.")}</p>}
          </div>
        </div>
        <div className="min-w-0 space-y-6 @min-[1400px]:col-start-2">
          <History workspaceId={w.id} />
          <Disclosure summary={tx("How agents use this")} storeKey="amc.knowledge.howto">
            <ul className="list-disc space-y-1 pl-5 text-sm text-ink-2">
              <li>{tx("A run gets the list of these paths with their notes, and the rules. Not the content: the agent opens a document itself when the work needs it.")}</li>
              <li>{tx("Nothing goes to another workspace.")}</li>
              <li>{tx("When you create a task you can choose which projects give it their documents. Those of the workspace always go along.")}</li>
            </ul>
          </Disclosure>
        </div>
      </div>

      {adding && <AddDialog w={w} projects={projects} places={places} initial={adding} onSaved={ctx.saved} onClose={() => setAdding(undefined)} />}
      {exporting && <ExportDialog w={w} projects={projects} onClose={() => setExporting(false)} />}
      {tidy && <TidyStart draft={tidy} onClose={() => setTidy(undefined)} />}
    </section>
  );
}
