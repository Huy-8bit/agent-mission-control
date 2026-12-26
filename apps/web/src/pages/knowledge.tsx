import { BookOpen, FileText, Folder, FolderKanban, Paperclip, Pencil, Share2 } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router";
import type { Project, Workspace } from "@/api/types";
import { errorText, useIsAdmin, useProjects, useSaveProject, useSaveWorkspace, useWorkspaces } from "@/api/queries";
import { Body, Disclosure, Page, PageHeader, Section } from "@/components/layout";
import { Empty, Gate } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Field, Textarea } from "@/components/ui/input";
import { Tip } from "@/components/ui/overlay";
import { fullPath, inputOf, SourceEditor, type Source } from "@/features/factory/sources";
import { UrlSearch } from "@/features/filters";
import { workspaceName } from "@/features/shell/place";
import { useFilters } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { useTo, useWorkspaceFilter } from "@/lib/nav";

export default function KnowledgePage() {
  const q = useProjects();
  const workspaces = useWorkspaces();
  const chosen = useWorkspaceFilter();
  const { get } = useFilters();
  const to = useTo();
  const needle = get("q")?.toLowerCase();
  return (
    <Page>
      <PageHeader title={tx("Knowledge and rules")} intro={tx("The documents that agents read before they decide something, and the rules they follow. The workspace has a common part, and each project can add its own.")}
        actions={<Button asChild><Link to={to("/files")}><Paperclip />{tx("Files you gave")}</Link></Button>}>
        <UrlSearch placeholder={tx("Find a source")} />
      </PageHeader>
      <Body width="read">
        <div className="space-y-10">
          <Gate q={workspaces}>
            {(ws) => <Gate q={q}>
              {(all) => ws.filter((w) => !chosen || w.id === chosen).map((w) => <WorkspaceKnowledge key={w.id} w={w} titled={!chosen} projects={all.filter((p) => p.workspace_id === w.id)} needle={needle} />)}
            </Gate>}
          </Gate>
        </div>
      </Body>
    </Page>
  );
}

function WorkspaceKnowledge({ w, titled, projects, needle }: { w: Workspace; titled: boolean; projects: Project[]; needle?: string }) {
  const admin = useIsAdmin();
  const to = useTo();
  const rows = useMemo(() => projects.map((p) => ({ p, sources: p.knowledge.filter((k) => !needle || `${k.path} ${k.about}`.toLowerCase().includes(needle)) })).filter((r) => !needle || r.sources.length), [projects, needle]);
  return (
    <section aria-label={workspaceName(w)} className="space-y-6">
      {titled && <h2 className="text-lg font-semibold">{workspaceName(w)}</h2>}
      {w.is_inbox ? <p className="text-sm text-ink-3">{tx("Projects here do not share: each run gets only the sources of its own project.")}</p> : <Common w={w} />}
      <div className="space-y-3">
        <header>
          <h2 className="flex items-center gap-2 font-semibold"><FolderKanban className="size-4 text-ink-3" strokeWidth={1.75} aria-hidden />{tx("Of each project")}</h2>
          {!w.is_inbox && <p className="mt-0.5 text-sm text-ink-3">{tx("The agents of a project read these first. The other projects of the workspace are told about the documents too, but not about the rules.")}</p>}
        </header>
        {!projects.length ? <Empty icon={BookOpen} className="rounded-lg border border-dashed py-6" title={tx("No project in this workspace")} action={admin && <Button size="sm" asChild><Link to={to("/projects", { workspace: w.id, new: "1" })}>{tx("Add project")}</Link></Button>}>{tx("A project has a folder, documents and rules of its own, and uses those of the workspace.")}</Empty>
          : rows.length ? rows.map(({ p, sources }) => <ProjectSources key={p.id} p={p} sources={sources} w={w} />)
          : <p className="text-sm text-ink-3">{tx("No source matches here.")}</p>}
      </div>
      <Disclosure summary={tx("How agents use this")}>
        <ul className="list-disc space-y-1 pl-5 text-sm text-ink-2">
          <li>{tx("A run gets the list of these paths with their notes, and the rules. Not the content: the agent opens a document itself when the work needs it.")}</li>
          <li>{tx("Nothing goes to another workspace.")}</li>
          <li>{tx("When you create a task you can choose which projects give it their documents. Those of the workspace always go along.")}</li>
        </ul>
      </Disclosure>
    </section>
  );
}

/** What every project of the workspace has in common. */
function Common({ w }: { w: Workspace }) {
  const admin = useIsAdmin();
  const save = useSaveWorkspace();
  const [knowledge, setKnowledge] = useState<Source[]>(w.knowledge);
  const [rules, setRules] = useState(w.rules);
  // Somebody else, or a button below, can change the list. That shows unless the person is editing.
  const saved = JSON.stringify([w.knowledge, w.rules]);
  const [base, setBase] = useState(saved);
  const dirty = JSON.stringify([knowledge, rules]) !== base;
  const reset = () => { setKnowledge(w.knowledge); setRules(w.rules); setBase(saved); };
  useEffect(() => { if (saved !== base && !dirty) reset(); });
  return (
    <Section title={<span className="flex items-center gap-2"><Share2 className="size-4 text-ink-3" strokeWidth={1.75} aria-hidden />{tx("Shared by the whole workspace")}</span>}
      actions={admin && dirty && <><Button size="sm" variant="ghost" onClick={reset}>{tx("Reset")}</Button><Button size="sm" variant="primary" disabled={save.isPending} onClick={() => save.mutate({ id: w.id, body: { knowledge, rules } }, { onSuccess: (r) => { setKnowledge(r.knowledge); setRules(r.rules); setBase(JSON.stringify([r.knowledge, r.rules])); } })}>{tx("Save")}</Button></>}>
      <div className="space-y-4">
        {save.error && <p role="alert" className="text-sm text-err">{errorText(save.error)}</p>}
        <div>
          <p className="mb-1 text-sm font-medium text-ink-2">{tx("Documents")}</p>
          {!knowledge.length && <p className="mb-2 text-sm text-ink-3">{tx("No shared document yet. Add the ones that every project needs, such as the guide of the whole system.")}</p>}
          <SourceEditor full disabled={!admin} value={knowledge} onChange={setKnowledge} placeholder={tx("Full path of a folder or file")} />
        </div>
        <Field label={tx("Rules")} help={tx("Every agent of this workspace gets them, for example what it must never do.")}>{(p) => <Textarea {...p} disabled={!admin} className="min-h-20" value={rules} onChange={(e) => setRules(e.target.value)} />}</Field>
      </div>
    </Section>
  );
}

function ProjectSources({ p, sources, w }: { p: Project; sources: Source[]; w: Workspace }) {
  const admin = useIsAdmin();
  const to = useTo();
  const saveWorkspace = useSaveWorkspace(), saveProject = useSaveProject();
  const found = new Map(p.scan?.sources.map((s) => [s.path, s]));
  const busy = saveWorkspace.isPending || saveProject.isPending;
  /** The workspace gets them first: if the second step fails, a document is named twice and not lost. */
  const share = (list: Source[]) => {
    const moved = list.flatMap((k) => { const path = fullPath(p.root, k.path); return path ? [{ path, about: k.about }] : []; });
    const more = moved.filter((k) => !w.knowledge.some((x) => x.path === k.path));
    saveWorkspace.mutate({ id: w.id, body: { knowledge: [...w.knowledge, ...more] } }, { onSuccess: () => saveProject.mutate({ id: p.id, body: { ...inputOf(p), knowledge: p.knowledge.filter((k) => !list.includes(k)) } }) });
  };
  const canShare = admin && !w.is_inbox;
  return (
    <article aria-label={p.name} className="rounded-lg border bg-surface">
      <header className="flex items-center gap-2 border-b px-3 py-2">
        <h3 className="min-w-0 truncate font-semibold" title={p.name}>{p.name}</h3>
        {p.root && <span className="mono min-w-0 truncate text-xs text-ink-3" title={p.root}>{p.root}</span>}
        <span className="ml-auto flex shrink-0 gap-1.5">
          {canShare && sources.length > 1 && <Button size="sm" variant="ghost" disabled={busy} onClick={() => share(sources)}><Share2 />{tx("Share all")}</Button>}
          {admin && <Button size="sm" asChild><Link to={to("/projects", { id: p.id })} aria-label={tx("Change the sources of {0}", p.name)}><Pencil />{tx("Change")}</Link></Button>}
        </span>
      </header>
      {sources.length ? (
        <ul className="divide-y">
          {sources.map((k) => {
            const s = found.get(k.path);
            const Icon = s?.kind === "directory" ? Folder : s ? FileText : BookOpen;
            return (
              <li key={k.path} className="flex items-start gap-2 px-3 py-2">
                <Icon className="mt-0.5 size-3.5 shrink-0 text-ink-3" aria-hidden />
                <div className="min-w-0 flex-1"><p className="mono [overflow-wrap:anywhere]">{k.path}</p><p className="text-sm text-ink-2 [overflow-wrap:anywhere]">{k.about || <span className="text-ink-3">{tx("No note. A short one helps the agent to choose.")}</span>}</p></div>
                {canShare && <Tip content={tx("Move to the shared documents of the workspace")}><Button size="iconSm" variant="ghost" disabled={busy} aria-label={tx("Share {0} with the whole workspace", k.path)} onClick={() => share([k])}><Share2 /></Button></Tip>}
              </li>
            );
          })}
        </ul>
      ) : <p className="px-3 py-2 text-sm text-ink-3">{tx("No source yet.")}</p>}
      {p.rules && <p className="line-clamp-2 border-t px-3 py-1.5 text-sm text-ink-2" title={p.rules}><span className="text-ink-3">{tx("Rules")}: </span>{p.rules}</p>}
    </article>
  );
}
