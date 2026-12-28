import { Pencil, Plus, Share2 } from "lucide-react";
import { Link } from "react-router";
import type { Scope, Source } from "@/api/knowledge";
import { useIsAdmin, useSaveProject, useSaveWorkspace } from "@/api/queries";
import type { Project, Workspace } from "@/api/types";
import { CARD, Clamp } from "@/components/layout";
import { Button } from "@/components/ui/button";
import { fullPath, inputOf } from "@/features/factory/sources";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { Tag } from "./parts";
import { SourceList } from "./source-list";
import type { RowContext } from "./workspace";

export function ProjectSources({ p, w, scope, sources, ctx }: { p: Project; w: Workspace; scope?: Scope; sources: Source[]; ctx: RowContext }) {
  const admin = useIsAdmin();
  const to = useTo();
  const saveWorkspace = useSaveWorkspace(), saveProject = useSaveProject();
  const busy = saveWorkspace.isPending || saveProject.isPending;
  const keep = (knowledge: Source[], then?: () => void) => saveProject.mutate({ id: p.id, body: { ...inputOf(p), knowledge } }, { onSuccess: () => { then?.(); ctx.saved(); } });
  /** The workspace gets them first: if the second step fails, a document is named twice and not lost. */
  const share = (list: Source[]) => {
    const moved = list.flatMap((k) => { const path = fullPath(p.root, k.path); return path ? [{ ...k, path }] : []; });
    const more = moved.filter((k) => !w.knowledge.some((x) => x.path === k.path));
    saveWorkspace.mutate({ id: w.id, body: { knowledge: [...w.knowledge, ...more] } }, { onSuccess: () => keep(p.knowledge.filter((k) => !list.includes(k))) });
  };
  const canShare = admin && !w.is_inbox;
  return (
    <article aria-label={p.name} className={cn(CARD, "min-w-0")}>
      <header className="flex flex-wrap items-center gap-2 border-b px-3 py-2">
        <h3 className="min-w-0 font-semibold [overflow-wrap:anywhere]">{p.name}</h3>
        <Tag>{tx("Project")}</Tag>
        {p.root && <span className="mono min-w-0 basis-full text-xs text-ink-3 [overflow-wrap:anywhere] sm:basis-auto">{p.root}</span>}
        <span className="ml-auto flex shrink-0 flex-wrap gap-1.5">
          {canShare && sources.length > 1 && <Button size="sm" variant="ghost" disabled={busy} onClick={() => share(sources)}><Share2 />{tx("Share all")}</Button>}
          {admin && <Button size="sm" aria-label={tx("Add documents to {0}", p.name)} onClick={() => ctx.add(p.id)}><Plus />{tx("Add")}</Button>}
          {admin && <Button size="sm" variant="ghost" asChild><Link to={to("/projects", { id: p.id })} aria-label={tx("Change the sources of {0}", p.name)}><Pencil />{tx("Change")}</Link></Button>}
        </span>
      </header>
      {sources.length ? (
        <SourceList sources={sources} entries={scope?.entries} editing={ctx.editing(p.id)} setEditing={(path) => ctx.edit(p.id, path)}
          actions={(k, entry) => ({
            ...ctx.read("project", p.id, scope, k, entry),
            busy,
            share: canShare ? () => share([k]) : undefined,
            save: admin ? (next) => keep(p.knowledge.map((x) => (x.path === next.path ? next : x)), () => ctx.edit(p.id, undefined)) : undefined,
          })} />
      ) : <p className="px-3 py-2 text-sm text-ink-3">{tx("No source yet.")}</p>}
      {p.rules && <div className="border-t px-3 py-1.5 text-sm text-ink-2"><Clamp className="max-w-[110ch] whitespace-pre-line"><span className="text-ink-3">{tx("Rules")}: </span>{p.rules}</Clamp></div>}
    </article>
  );
}
