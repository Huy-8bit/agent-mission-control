import { Search as SearchIcon } from "lucide-react";
import { useState } from "react";
import { useSearch, type Hit, type Question, type Search } from "@/api/knowledge";
import { errorText } from "@/api/queries";
import type { Project, Workspace } from "@/api/types";
import { CARD } from "@/components/layout";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/controls";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/cn";
import { useFilters } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { workspaceName } from "@/lib/nav";
import { Alert } from "./parts";
import { baseName } from "./paths";
import { indexingText } from "./toc";

const AWAY: Record<Search["unavailable"][number]["reason"], string> = { offline: tx("the machine is offline"), no_answer: tx("the machine did not answer"), unreadable: tx("Cannot be read") };

/** Looks for words in the documents of a workspace, or of one of its projects. */
export function DocumentSearch({ w, projects }: { w: Workspace; projects: Project[] }) {
  const [text, setText] = useState("");
  const [where, setWhere] = useState("");
  const [asked, setAsked] = useState<Question>();
  const q = useSearch(asked);
  const ask = () => {
    const words = text.trim();
    if (!words) return;
    const next: Question = where ? { q: words, project_id: where } : { q: words, workspace_id: w.id };
    if (JSON.stringify(next) === JSON.stringify(asked)) void q.refetch();
    else setAsked(next);
  };
  const label = tx("Search in the documents of {0}", workspaceName(w));
  return (
    <section aria-label={label} className={cn(CARD, "min-w-0")}>
      <form role="search" className="flex flex-wrap items-center gap-2 px-3 py-2" onSubmit={(e) => { e.preventDefault(); ask(); }}>
        <Input type="search" className="min-w-0 flex-1 basis-56" maxLength={1000} aria-label={tx("Words to look for")} placeholder={tx("Search in the documents")} value={text} onChange={(e) => setText(e.target.value)} />
        {projects.length > 0 && <Select size="sm" label={tx("Where to search")} value={where || w.id} onChange={(v) => setWhere(!v || v === w.id ? "" : v)} options={[{ value: w.id, label: tx("The whole workspace") }, ...projects.map((p) => ({ value: p.id, label: tx("Project {0}", p.name) }))]} />}
        <Button type="submit" size="sm" disabled={!text.trim() || (q.isFetching && !q.isFetchingNextPage)}><SearchIcon />{tx("Search")}</Button>
      </form>
      {asked && q.isPending && !q.error && <p role="status" className="border-t px-3 py-2 text-sm text-ink-3">{tx("Searching…")}</p>}
      {q.error && <div className="border-t p-3"><Alert>{errorText(q.error)}</Alert></div>}
      {q.data && <Results pages={q.data.pages} busy={q.isFetching} more={q.hasNextPage ? () => void q.fetchNextPage() : undefined} again={() => void q.refetch()} />}
    </section>
  );
}

function Results({ pages, busy, more, again }: { pages: Search[]; busy: boolean; more?: () => void; again: () => void }) {
  const { set } = useFilters();
  const last = pages.at(-1) as Search;
  const hits = pages.flatMap((p) => p.hits);
  // A machine counts its files again for each page, so the counts of pages are not added up.
  const skipped = Math.max(...pages.map((p) => p.skipped));
  const unsearchable = Math.max(...pages.map((p) => p.not_searchable));
  const away = [...new Map(pages.flatMap((p) => p.unavailable).map((u) => [`${u.machine_id}${u.path}`, u])).values()];
  const open = (h: Hit) => set({ read: h.path, at: h.machine_id, dir: null, doc: h.path, line: String(h.line), offset: h.offset ? String(h.offset) : null }, { push: true });
  const notes = [
    pages.some((p) => p.matched === "without_accents") && tx("The words were found only without their accents."),
    skipped > 0 && tx("Files left out because of secrets or links: {0}", skipped),
    unsearchable > 0 && tx("Files without text, such as PDF and pictures: {0}", unsearchable),
  ].filter((x): x is string => !!x);
  return (
    <div className="border-t">
      {!hits.length && <p role="status" className="px-3 py-2 text-sm text-ink-3">{last.complete ? tx("Nothing found.") : tx("Nothing found so far.")}</p>}
      <ul aria-label={tx("Results")} className="max-h-[60vh] divide-y overflow-y-auto">
        {hits.map((h, i) => (
          <li key={i} className="[content-visibility:auto] [contain-intrinsic-size:auto_80px]">
            <button type="button" className="block w-full px-3 py-2 text-left text-sm [overflow-wrap:anywhere] hover:bg-hover" onClick={() => open(h)}>
              <span className="flex flex-wrap items-baseline gap-x-2"><span className="font-medium">{baseName(h.path)}</span><span className="tnum text-xs text-ink-3">{tx("line {0}", h.line)}</span>{h.heading && <span className="text-ink-2">{h.heading}</span>}</span>
              <span className="mono block text-xs text-ink-3">{h.path}</span>
              <span className="block whitespace-pre-line text-ink-2">{h.snippet}</span>
              {!!h.more && <span className="block text-xs text-ink-3">{tx("More matching lines in this file: {0}", h.more)}</span>}
            </button>
          </li>
        ))}
      </ul>
      {(notes.length > 0 || away.length > 0) && (
        <div className="space-y-0.5 border-t px-3 py-1.5 text-xs text-ink-3">
          {notes.map((n) => <p key={n}>{n}</p>)}
          {away.length > 0 && (
            <>
              <p>{tx("Not searched:")}</p>
              <ul className="max-h-32 overflow-y-auto [overflow-wrap:anywhere]">{away.map((u) => <li key={`${u.machine_id}${u.path}`}><span className="mono">{u.path}</span> · {u.machine_name ?? tx("unknown machine")}: {AWAY[u.reason]}</li>)}</ul>
            </>
          )}
        </div>
      )}
      {(more || !last.complete) && (
        <div className="flex flex-wrap items-center gap-2 border-t px-3 py-1.5 text-sm text-ink-3">
          {last.indexing.done < last.indexing.total && <p role="status">{indexingText(last.indexing)}</p>}
          {more ? <Button size="sm" disabled={busy} onClick={more}>{busy ? tx("Searching…") : tx("Search further")}</Button>
            : <><p>{tx("Not everything was searched.")}</p><Button size="sm" disabled={busy} onClick={again}>{tx("Search again")}</Button></>}
        </div>
      )}
    </div>
  );
}
