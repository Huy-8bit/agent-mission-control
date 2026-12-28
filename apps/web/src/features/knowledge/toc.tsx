import { useState } from "react";
import { useToc, type Toc } from "@/api/knowledge";
import { errorText } from "@/api/queries";
import { Gate } from "@/components/states";
import { Button } from "@/components/ui/button";
import { useFilters } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { Alert } from "./parts";
import { baseName, under } from "./paths";

type File = Toc["files"][number];
export const indexingText = (x: { done: number; total: number }) => tx("The machine is still reading the files: {0} of {1} are ready.", x.done, x.total);

/** The documents below a folder with their headings, or the headings of one document. A heading opens its line. */
export function Contents({ at, path }: { at: string; path: string }) {
  const q = useToc(at, path);
  const last = q.data?.pages.at(-1);
  // A document with many headings comes in pages too: its parts are put together.
  const files = new Map<string, File>();
  for (const f of q.data?.pages.flatMap((p) => p.files) ?? []) {
    const had = files.get(f.path);
    files.set(f.path, had ? { ...had, headings: [...had.headings, ...f.headings] } : f);
  }
  return (
    <nav aria-label={tx("Table of contents")} className="rounded-md border [overflow-wrap:anywhere]">
      <Gate q={{ data: q.data, error: q.error, isPending: q.isPending, refetch: q.refetch }}>
        {() => (
          <>
            {!files.size && last?.complete && <p className="px-2.5 py-3 text-sm text-ink-3">{tx("No document is there")}</p>}
            <ul className="divide-y">{[...files.values()].map((f) => <Entry key={f.path} at={at} root={path} file={f} />)}</ul>
            {last && !last.complete && !q.hasNextPage && (
              <div className="flex flex-wrap items-center gap-2 border-t px-2.5 py-1.5 text-sm text-ink-3">
                <p role="status">{last.indexing.done < last.indexing.total ? indexingText(last.indexing) : tx("Not everything could be listed.")}</p>
                <Button size="sm" disabled={q.isFetching} onClick={() => void q.refetch()}>{tx("Look again")}</Button>
              </div>
            )}
            {!!last?.skipped && <p className="border-t px-2.5 py-1 text-xs text-ink-3">{tx("Files left out because of secrets or links: {0}", last.skipped)}</p>}
            {q.error && <div className="p-2"><Alert>{errorText(q.error)}</Alert></div>}
            {q.hasNextPage && <div className="border-t px-2.5 py-1.5"><Button size="sm" disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>{q.isFetchingNextPage ? tx("Loading") : tx("Show more")}</Button></div>}
          </>
        )}
      </Gate>
    </nav>
  );
}

type Heading = File["headings"][number];

function Headings({ list, open }: { list: Heading[]; open: (line: number) => void }) {
  return (
    <ul>
      {list.map((h) => (
        <li key={h.line} style={{ paddingLeft: `${(h.level - 1) * 0.75}rem` }}><button type="button" className="w-full py-0.5 text-left text-ink-2 hover:underline" onClick={() => open(h.line)}>{h.text}</button></li>
      ))}
    </ul>
  );
}

/** Every heading of one document, in pages. */
function AllHeadings({ at, path, open }: { at: string; path: string; open: (line: number) => void }) {
  const q = useToc(at, path);
  return (
    <Gate q={{ data: q.data, error: q.error, isPending: q.isPending, refetch: q.refetch }}>
      {({ pages }) => (
        <>
          <Headings list={pages.flatMap((p) => p.files.flatMap((f) => f.headings))} open={open} />
          {q.hasNextPage && <Button size="sm" disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>{q.isFetchingNextPage ? tx("Loading") : tx("Show more")}</Button>}
        </>
      )}
    </Gate>
  );
}

function Entry({ at, root, file: f }: { at: string; root: string; file: File }) {
  const { set } = useFilters();
  const [all, setAll] = useState(false);
  const full = under(root, f.path);
  const open = (line: number) => set({ doc: full, line: line > 1 ? String(line) : null, offset: null }, { push: true });
  return (
    <li className="px-2.5 py-1.5 text-sm [content-visibility:auto]">
      <button type="button" className="block w-full text-left font-medium hover:underline" onClick={() => open(1)}>{f.title || baseName(f.path)}</button>
      {full !== root && <p className="mono text-xs text-ink-3">{full.startsWith(root) ? full.slice(root.length + 1) : full}</p>}
      {!f.searchable && <p className="text-xs text-ink-3">{tx("It has no text that can be searched.")}</p>}
      {all ? <AllHeadings at={at} path={full} open={open} /> : <Headings list={f.headings} open={open} />}
      {!all && full !== root && f.headings_total > f.headings.length && <Button size="sm" variant="ghost" onClick={() => setAll(true)}>{tx("All {0} headings", f.headings_total)}</Button>}
    </li>
  );
}
