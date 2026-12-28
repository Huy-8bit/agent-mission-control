import { FolderGit2 } from "lucide-react";
import { useMemo } from "react";
import { Link } from "react-router";
import type { Repository } from "@/api/types";
import { useRepositories, useWorkspaces } from "@/api/queries";
import { Body, Page, PageHeader } from "@/components/layout";
import { Empty, Gate, RowSkeleton } from "@/components/states";
import { Button } from "@/components/ui/button";
import { UrlSearch } from "@/features/filters";
import { usePlaces } from "@/features/shell/place";
import { RepositoryRow } from "@/features/workspaces/repository-row";
import { useFilters } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { useWorkspaceFilter } from "@/lib/nav";

const fits = (r: Repository, q: string) => [r.name, r.remote, ...r.locations.flatMap((l) => [l.root, l.branch])].some((x) => x?.toLowerCase().includes(q));

/** Folders that programs make for a moment. Nothing about them is deleted; they are only not listed at first. */
const TEMPORARY = /^(\/private)?\/(tmp|var\/folders)(\/|$)/;
export const inUse = (r: Repository) => (r.sessions_total > 0 || !!r.project_id) && !(r.locations.length > 0 && r.locations.every((l) => TEMPORARY.test(l.root)));

export default function RepositoriesPage() {
  const chosen = useWorkspaceFilter();
  const q = useRepositories(chosen);
  const workspaces = useWorkspaces().data;
  const places = usePlaces();
  const { get, set } = useFilters();
  const text = (get("q") ?? "").trim().toLowerCase();
  const all = get("all") === "1";
  const hidden = (q.data ?? []).filter((r) => !inUse(r)).length;
  // Inside a workspace its projects divide them. Together, the workspaces do.
  const groups = useMemo(() => {
    const m = new Map<string, Repository[]>();
    for (const r of q.data ?? []) if (text ? fits(r, text) : all || inUse(r)) { const id = chosen ? (r.project_id ?? "") : r.workspace_id; m.set(id, [...(m.get(id) ?? []), r]); }
    const inbox = (id: string) => !chosen && !!workspaces?.find((w) => w.id === id)?.is_inbox;
    // What nobody has sorted yet is first: it is the only group with something to do.
    return [...m].map(([id, rows]) => ({ id, inbox: inbox(id), label: (chosen ? places.project(id) : places.workspace(id)) ?? tx("No project"), rows: rows.sort((a, b) => (b.last_activity_at ?? "").localeCompare(a.last_activity_at ?? "")) }))
      .sort((a, b) => Number(b.inbox) - Number(a.inbox) || Number(!a.id) - Number(!b.id) || a.label.localeCompare(b.label));
  }, [q.data, text, all, workspaces, chosen, places]);
  return (
    <Page>
      <PageHeader title={tx("Repositories")} intro={tx("The folders in which agents work. Give each one a workspace, and its sessions go with it.")}><UrlSearch placeholder={tx("Find a repository, folder or branch")} className="w-80 max-w-full" />
        {!text && hidden > 0 && <Button variant="ghost" aria-pressed={all} onClick={() => set({ all: all ? undefined : "1" })}>{all ? tx("Hide {0} temporary and unused ones", hidden) : tx("Show all {0}", (q.data ?? []).length)}</Button>}
      </PageHeader>
      <Body>
        <Gate q={q} skeleton={<RowSkeleton rows={8} />}>
          {(rows) => groups.length ? (
            <div className="space-y-6">
              {groups.map((g) => (
                <section key={g.id} aria-label={g.label}>
                  <h2 className="mb-2 flex items-baseline gap-2 font-semibold">{chosen ? g.label : <Link to={`/repositories?workspace=${g.id}`} className="hover:underline">{g.label}</Link>}<span className="tnum text-sm font-normal text-ink-3">{g.rows.length}</span></h2>
                  {g.inbox && <p className="-mt-1 mb-2 text-sm text-ink-3">{tx("These belong to no workspace yet. Choose one on the right.")}</p>}
                  <ul className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,640px),1fr))] gap-3">{g.rows.map((r) => <RepositoryRow key={r.id} r={r} />)}</ul>
                </section>
              ))}
            </div>
          ) : <Empty icon={FolderGit2} title={rows.length ? tx("No repository matches") : tx("No repositories")} className="h-full">{rows.length ? undefined : tx("New repositories appear here when a session starts in one.")}</Empty>}
        </Gate>
      </Body>
    </Page>
  );
}
