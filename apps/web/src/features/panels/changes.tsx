import { FileDiff, FileMinus, FilePen, FilePlus, FileText, FileX } from "lucide-react";
import { useMemo, useState } from "react";
import { Link } from "react-router";
import type { FileChange } from "@/api/types";
import { useChanges, type ScopeIds, type Where } from "@/api/queries";
import { CopyButton } from "@/components/layout";
import { Empty, ErrorState, RowSkeleton } from "@/components/states";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/controls";
import { SearchInput } from "@/components/ui/input";
import { Panel, PanelGroup, ResizeHandle } from "@/components/ui/resizable";
import { cn } from "@/lib/cn";
import { plural } from "@/lib/format";
import { useDebounced, useListKeys } from "@/lib/hooks";
import { useTo } from "@/lib/nav";
import { Counts, DiffView } from "./diff-view";
import { tx } from "@/lib/i18n";

const CHANGE = {
  created: { label: tx("Created"), icon: FilePlus, cls: "text-ok" },
  modified: { label: tx("Modified"), icon: FilePen, cls: "text-ink-2" },
  deleted: { label: tx("Deleted"), icon: FileX, cls: "text-err" },
  read: { label: tx("Read"), icon: FileText, cls: "text-ink-3" },
} as const;

type FileGroup = { path: string; relative: string; changes: FileChange[]; added: number | null; removed: number | null; kind: FileChange["change"]; last: string };

/** One row per path. A sum is only shown if at least one change reports line counts. */
export function groupByPath(rows: readonly FileChange[]): FileGroup[] {
  const by = new Map<string, FileGroup>();
  for (const c of rows) {
    const g = by.get(c.path) ?? { path: c.path, relative: c.relative_path || c.path, changes: [], added: null, removed: null, kind: c.change, last: c.at };
    g.changes.push(c);
    if (c.added !== null) g.added = (g.added ?? 0) + c.added;
    if (c.removed !== null) g.removed = (g.removed ?? 0) + c.removed;
    if (c.at >= g.last) g.last = c.at;
    by.set(c.path, g);
  }
  for (const g of by.values()) {
    g.changes.sort((a, b) => b.at.localeCompare(a.at));
    const writes = g.changes.filter((c) => c.change !== "read");
    const newest = writes[0];
    const created = writes.some((c) => c.change === "created");
    g.kind = !newest ? "read" : newest.change === "deleted" ? "deleted" : created ? "created" : "modified";
  }
  return [...by.values()].sort((a, b) => a.relative.localeCompare(b.relative));
}

export function ChangesPanel({ scope, where, q: outerQ, stacked, showOrigin }: { scope: ScopeIds; where?: Where; q?: string; stacked?: boolean; showOrigin?: boolean }) {
  const [reads, setReads] = useState(false);
  const [text, setText] = useState("");
  const q = useDebounced(text);
  const paged = useChanges({ ...scope, ...where, include_reads: reads || undefined, q: outerQ ?? (q || undefined) });
  const groups = useMemo(() => groupByPath(paged.rows), [paged.rows]);
  const [path, setPath] = useState<string>();
  const current = groups.find((g) => g.path === path) ?? groups[0];
  const [active, setActive] = useListKeys(groups.length, (i) => setPath(groups[i]?.path), (i) => setPath(groups[i]?.path));

  const list = (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex shrink-0 items-center gap-2 border-b px-3 py-1.5">
        {outerQ === undefined && <SearchInput value={text} onChange={setText} placeholder={tx("Filter by path")} className="min-w-0 flex-1" />}
        <label className="flex shrink-0 cursor-pointer items-center gap-1.5 text-sm text-ink-2"><Checkbox checked={reads} onCheckedChange={(v) => setReads(v === true)} />{tx("Include reads")}</label>
      </div>
      {!paged.data ? (paged.error ? <ErrorState error={paged.error} retry={() => void paged.refetch()} /> : <RowSkeleton />) : !groups.length ? (
        <Empty icon={FileDiff} title={tx("No file changes")}>{tx("Edits made with the provider's file tools appear here. Files changed by shell commands are only seen in the Git diff of a managed run.")}</Empty>
      ) : (
        <ul className="min-h-0 flex-1 overflow-y-auto" aria-label={tx("Changed files")}>
          {groups.map((g, i) => {
            const c = CHANGE[g.kind];
            const slash = g.relative.lastIndexOf("/");
            return (
              <li key={g.path}>
                <button type="button" aria-current={g.path === current?.path} onClick={() => { setPath(g.path); setActive(i); }} title={g.path}
                  className={cn("flex h-7.5 w-full items-center gap-2 border-b px-3 text-left hover:bg-hover", g.path === current?.path && !stacked && "bg-selected", i === active && "shadow-[inset_2px_0_0_var(--accent)]")}>
                  <c.icon className={cn("size-3.5 shrink-0", c.cls)} aria-label={c.label} />
                  <span className="mono flex min-w-0 flex-1"><span className="min-w-0 truncate text-ink-3">{g.relative.slice(0, slash + 1)}</span><span className="shrink-0">{g.relative.slice(slash + 1)}</span></span>
                  {g.changes.length > 1 && <span className="tnum text-xs text-ink-3">×{g.changes.length}</span>}
                  <Counts added={g.added} removed={g.removed} />
                </button>
              </li>
            );
          })}
          {paged.hasNextPage && <li className="p-2 text-center"><Button size="sm" disabled={paged.isFetchingNextPage} onClick={() => void paged.fetchNextPage()}>{tx("Load more")}</Button></li>}
        </ul>
      )}
    </div>
  );
  const detail = current ? <FileDetail key={current.path} g={current} showOrigin={showOrigin} /> : null;
  if (stacked) return <div className="flex h-full flex-col"><div className="max-h-1/2 min-h-0 shrink-0 overflow-hidden border-b">{list}</div><div className="min-h-0 flex-1 overflow-y-auto">{detail}</div></div>;
  return (
    <PanelGroup direction="horizontal" autoSaveId="amc.changes" className="h-full">
      <Panel defaultSize={36} minSize={22}>{list}</Panel>
      <ResizeHandle />
      <Panel minSize={35}><div className="h-full overflow-y-auto">{detail}</div></Panel>
    </PanelGroup>
  );
}

function FileDetail({ g, showOrigin }: { g: FileGroup; showOrigin?: boolean }) {
  const to = useTo();
  return (
    <div className="p-3">
      <div className="mb-3 flex flex-wrap items-center gap-x-3 gap-y-1"><span className="mono min-w-0 break-all text-ink">{g.path}</span><CopyButton text={g.path} /><span className="text-sm text-ink-3">{plural(g.changes.length, "change")}{tx(", last")} <RelTime at={g.last} className="tnum" /></span></div>
      <div className="space-y-4">
        {g.changes.map((c) => {
          const k = CHANGE[c.change];
          return (
            <div key={c.id}>
              <div className="mb-1 flex items-center gap-2 text-sm">
                <k.icon className={cn("size-3.5", k.cls)} aria-hidden />{k.label}<RelTime at={c.at} /><Counts added={c.added} removed={c.removed} />
                {showOrigin && <span className="ml-auto flex gap-3">{c.task_id && <Link className="text-accent hover:underline" to={to(`/tasks/${c.task_id}`)}>{tx("Task")}</Link>}<Link className="text-accent hover:underline" to={to(`/sessions/${c.session_id}`)}>{tx("Session")}</Link></span>}
              </div>
              {c.patch ? <DiffView patch={c.patch} hideFileNames /> : c.change !== "read" && <p className="flex items-center gap-1.5 text-sm text-ink-3"><FileMinus className="size-3.5" aria-hidden />{tx("No patch was captured for this change.")}</p>}
            </div>
          );
        })}
      </div>
    </div>
  );
}
