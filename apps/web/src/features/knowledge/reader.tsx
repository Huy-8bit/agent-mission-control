import { ArrowLeft, ChevronRight, EyeOff, FileText, Folder } from "lucide-react";
import { useState } from "react";
import { useDocument, useFolder, type At } from "@/api/knowledge";
import { ApiError } from "@/api/client";
import { errorText, useMachines } from "@/api/queries";
import { Disclosure } from "@/components/layout";
import { Segmented } from "@/components/ui/controls";
import { Md } from "@/components/markdown";
import { Empty, Gate } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Dialog } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { formatBytes } from "@/lib/format";
import { useFilters } from "@/lib/hooks";
import { tr, tx } from "@/lib/i18n";
import { Alert } from "./parts";
import { baseName, under } from "./paths";
import { reasonText } from "./words";
import { Contents } from "./toc";

/**
 * The open source (`read`), folder (`dir`) and document (`doc`) on a machine (`at`) are in the address.
 * A source that is one file has no `dir`. `line` and `offset` say where the document is opened.
 */
export function Reader() {
  const { get, set } = useFilters();
  const source = get("read"), at = get("at"), dir = get("dir"), doc = get("doc");
  const line = Number(get("line")) || 1, offset = Number(get("offset")) || 0;
  const [pane, setPane] = useState<"folder" | "contents">("folder");
  const machine = useMachines().data?.find((m) => m.id === at);
  if (!source || !at) return null;
  const close = () => set({ read: null, at: null, dir: null, doc: null, line: null, offset: null });
  return (
    <Dialog open onOpenChange={(v) => !v && close()} title={<span className="block [overflow-wrap:anywhere]">{baseName(source)}</span>}
      description={<span className="mono block [overflow-wrap:anywhere]">{source}</span>} className="h-[90vh] w-[min(96vw,1600px)]">
      {machine && !machine.connected && <p role="status" className="mb-3 rounded-md bg-warn-soft px-3 py-2 text-sm">{tx("{0} is offline, so its files cannot be read now.", machine.display_name || machine.hostname)}</p>}
      <div className={cn("grid gap-3", dir && "md:grid-cols-[minmax(0,17rem)_minmax(0,1fr)] xl:grid-cols-[minmax(0,26rem)_minmax(0,1fr)]")}>
        {dir && (
          <div className={cn("min-w-0 space-y-2", doc && "hidden md:block")}>
            <Segmented<"folder" | "contents"> label={tx("Show")} value={pane} onChange={setPane} options={[{ value: "folder", label: tx("Folder") }, { value: "contents", label: tx("Table of contents") }]} />
            {pane === "folder" ? <Listing key={dir} at={at} source={source} dir={dir} doc={doc} /> : <Contents at={at} path={dir} />}
          </div>
        )}
        <div className={cn("min-w-0", !doc && "hidden md:block")}>
          {doc ? (
            <>
              {dir && <Button size="sm" variant="ghost" className="mb-2 md:hidden" onClick={() => set({ doc: null, line: null, offset: null })}><ArrowLeft />{tx("Back to the folder")}</Button>}
              {!dir && <div className="mb-2"><Disclosure summary={tx("Table of contents")}><Contents at={at} path={doc} /></Disclosure></div>}
              {line > 1 || offset > 0 ? <Button size="sm" variant="ghost" className="mb-2" onClick={() => set({ line: null, offset: null })}>{tx("Show from the beginning")}</Button> : null}
              <Document key={`${doc}:${line}:${offset}`} at={at} path={doc} start={{ from_line: line, from_offset: offset || undefined }} />
            </>
          ) : <Empty icon={FileText} title={tx("Choose a document")}>{tx("Its text shows here.")}</Empty>}
        </div>
      </div>
    </Dialog>
  );
}

function Listing({ at, source, dir, doc }: { at: string; source: string; dir: string; doc?: string }) {
  const { set } = useFilters();
  const q = useFolder(at, dir);
  const up = dir !== source && dir.startsWith(source) ? dir.replace(/[\\/][^\\/]+[\\/]?$/, "") : undefined;
  const last = q.data?.pages.at(-1);
  const entries = q.data?.pages.flatMap((p) => p.entries);
  const nowhere = { line: null, offset: null };
  return (
    <nav aria-label={tx("Folder")} className="rounded-md border [overflow-wrap:anywhere]">
      <p className="mono border-b bg-bg px-2.5 py-1 text-xs text-ink-3 [overflow-wrap:anywhere]">{dir === source ? "." : dir.slice(source.length + 1)}</p>
      {up && <button type="button" onClick={() => set({ dir: up, doc: null, ...nowhere })} className="flex w-full items-center gap-2 px-2.5 py-1.5 text-left text-sm hover:bg-hover"><ArrowLeft className="size-3.5 text-ink-3" aria-hidden />{tx("Up one folder")}</button>}
      <Gate q={{ data: entries, error: q.error, isPending: q.isPending, refetch: q.refetch }}>
        {(list) => (
          <>
            {!list.length && <p className="px-2.5 py-3 text-sm text-ink-3">{tx("This folder is empty.")}</p>}
            <ul>
              {list.map((e) => {
                const path = under(dir, e.path || e.name);
                if (e.excluded) {
                  return <li key={e.name} className="flex items-start gap-2 px-2.5 py-1.5 text-sm [content-visibility:auto]"><EyeOff className="mt-0.5 size-3.5 shrink-0 text-ink-3" aria-hidden /><span className="min-w-0 [overflow-wrap:anywhere]"><span className="text-ink-3">{e.name}</span><span className="block text-xs text-ink-2">{reasonText(e.excluded)}</span></span></li>;
                }
                const folder = e.kind === "directory";
                return (
                  <li key={e.name} className="[contain-intrinsic-size:auto_34px] [content-visibility:auto]">
                    <button type="button" aria-current={path === doc || undefined} onClick={() => set(folder ? { dir: path, doc: null, ...nowhere } : { doc: path, ...nowhere }, { push: true })} className="flex w-full items-start gap-2 px-2.5 py-1.5 text-left text-sm hover:bg-hover aria-[current]:bg-selected">
                      {folder ? <Folder className="mt-0.5 size-3.5 shrink-0 text-ink-3" aria-hidden /> : <FileText className="mt-0.5 size-3.5 shrink-0 text-ink-3" aria-hidden />}
                      <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">{e.name}{!folder && e.title && <span className="block text-xs text-ink-3">{e.title}</span>}
                        {(e.searching || e.unsearched) && <span className="block text-xs text-ink-2">{e.searching ? tx("Waits to be searched for secrets") : tx("Not searched for secrets to its end")}</span>}</span>
                      {folder && <ChevronRight className="mt-0.5 size-3.5 shrink-0 text-ink-3" aria-hidden />}
                    </button>
                  </li>
                );
              })}
            </ul>
            {q.error && <div className="p-2"><Alert>{errorText(q.error)}</Alert></div>}
            {q.hasNextPage ? <div className="border-t px-2.5 py-1.5"><Button size="sm" disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>{q.isFetchingNextPage ? tx("Loading") : tx("Show more")}</Button></div>
              : last?.truncated && <p className="border-t px-2.5 py-1 text-xs text-ink-3">{tx("The folder is large. Not every entry is shown.")}</p>}
          </>
        )}
      </Gate>
    </nav>
  );
}

const indexingNow = (e: unknown) => e instanceof ApiError && e.code === "indexing";

function Document({ at, path, start }: { at: string; path: string; start: At }) {
  const q = useDocument(at, path, start);
  if (!q.data && indexingNow(q.failureReason)) {
    return (
      <div className="space-y-2">
        <p role="status" className="rounded-md bg-hover px-3 py-2 text-sm">{tx("The machine is still looking at this document. It is asked again.")}</p>
        {q.error && <Button size="sm" onClick={() => void q.refetch()}>{tx("Try again")}</Button>}
      </div>
    );
  }
  return (
    <Gate q={{ data: q.data, error: q.error, isPending: q.isPending, refetch: q.refetch }}>
      {({ pages }) => {
        const d = pages[0] as (typeof pages)[number];
        const last = pages.at(-1) as (typeof pages)[number];
        // Parts end at the end of a line, except inside a very long one.
        const text = d.text === null ? null : pages.reduce((all, p, i) => all + (i && !p.from_offset ? "\n" : "") + (p.text ?? ""), "");
        const excluded = d.excluded ?? last.excluded;
        return (
          <article aria-label={d.name} className="rounded-md border bg-surface">
            <header className="flex flex-wrap items-center gap-2 border-b px-3 py-1.5">
              <h3 className="min-w-0 font-semibold [overflow-wrap:anywhere]">{d.name}</h3>
              {!excluded && (d.from_line ?? 1) > 1 && <span className="tnum text-xs text-ink-3">{tx("From line {0} of {1}", d.from_line, d.total_lines ?? tx("unknown"))}</span>}
              {!excluded && <span className="tnum ml-auto text-xs text-ink-3">{formatBytes(d.bytes)}</span>}
            </header>
            {excluded ? <p className="flex items-start gap-2 px-3 py-3 text-sm"><EyeOff className="mt-0.5 size-3.5 shrink-0 text-ink-3" aria-hidden />{tx("Not shown: {0}", reasonText(excluded.reason))}{excluded.detail && <span className="text-ink-3">({tr(excluded.detail)})</span>}</p>
              : text === null ? <p className="px-3 py-3 text-sm text-ink-3">{tx("This file has no text that can be shown.")}</p>
              : text === "" ? <p className="px-3 py-3 text-sm text-ink-3">{tx("This file is empty.")}</p>
              : /\.(md|markdown|mdx)$/i.test(d.name) || d.mime === "text/markdown" ? <Md text={text} className="overflow-x-auto px-4 py-3 [overflow-wrap:anywhere] [--md-width:110ch]" />
              : <pre className="mono px-4 py-3 whitespace-pre-wrap [overflow-wrap:anywhere]">{text}</pre>}
            {q.error && <div className="p-2"><Alert>{errorText(q.error)}</Alert></div>}
            {!excluded && (q.hasNextPage ? <div className="border-t px-3 py-1.5"><Button size="sm" disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>{q.isFetchingNextPage ? tx("Loading") : tx("Load the next part")}</Button></div>
              : last.truncated && <p className="border-t px-3 py-1.5 text-xs text-ink-3">{tx("The document is long. Only its beginning is shown.")}</p>)}
          </article>
        );
      }}
    </Gate>
  );
}
