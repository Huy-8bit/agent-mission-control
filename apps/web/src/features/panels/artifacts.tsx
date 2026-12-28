import { ClipboardCheck, ExternalLink, FileDiff, FileText, Hammer, Link2, type LucideIcon, Package, ScrollText } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router";
import type { Artifact } from "@/api/types";
import { useArtifact, useArtifacts } from "@/api/queries";
import { CopyButton, KV, TextBlock } from "@/components/layout";
import { RichText, safeHref } from "@/components/markdown";
import { Empty, ErrorState, Gate, RowSkeleton } from "@/components/states";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/controls";
import { Panel, PanelGroup, ResizeHandle } from "@/components/ui/resizable";
import { cn } from "@/lib/cn";
import { formatBytes } from "@/lib/format";
import { useListKeys } from "@/lib/hooks";
import { useTo } from "@/lib/nav";
import { useWide } from "../tasks/use-wide";
import { DiffView } from "./diff-view";
import { tr, tx } from "@/lib/i18n";

const KIND: Record<string, { label: string; icon: LucideIcon }> = {
  diff: { label: tx("Diff"), icon: FileDiff }, summary: { label: tx("Summary"), icon: ScrollText }, report: { label: tx("Report"), icon: FileText },
  test_result: { label: tx("Test result"), icon: ClipboardCheck }, build_result: { label: tx("Build result"), icon: Hammer }, document: { label: tx("Document"), icon: FileText },
  link: { label: tx("Link"), icon: Link2 }, other: { label: tx("Other"), icon: Package },
};
const kindOf = (k: string) => KIND[k] ?? { label: k, icon: Package };

export function ArtifactsPanel({ scope }: { scope: { session_id?: string; task_id?: string; workspace_id?: string } }) {
  const [kind, setKind] = useState<string>();
  const [id, setId] = useState<string>();
  const paged = useArtifacts({ ...scope, kind });
  const current = paged.rows.find((a) => a.id === id) ?? paged.rows[0];
  const [active, setActive] = useListKeys(paged.rows.length, (i) => setId(paged.rows[i]?.id), (i) => setId(paged.rows[i]?.id));
  // The list above the artifact where there is no room for both side by side.
  const [box, wide] = useWide<HTMLDivElement>(640);
  return (
    <div ref={box} className="h-full min-h-0">
    <PanelGroup key={wide ? "wide" : "narrow"} direction={wide ? "horizontal" : "vertical"} autoSaveId={wide ? "amc.artifacts" : "amc.artifacts.narrow"} className="h-full">
      <Panel defaultSize={34} minSize={22} className="flex min-h-0 flex-col">
        <div className="flex shrink-0 items-center border-b px-3 py-1.5"><Select size="sm" clearable label={tx("Kind")} placeholder={tx("All kinds")} value={kind} onChange={setKind} options={Object.entries(KIND).map(([value, k]) => ({ value, label: k.label }))} /></div>
        {!paged.data ? (paged.error ? <ErrorState error={paged.error} retry={() => void paged.refetch()} /> : <RowSkeleton />) : !paged.rows.length ? (
          <Empty icon={Package} title={tx("No artifacts")}>{tx("Diffs and summaries of managed runs, and anything attached through MCP, appear here.")}</Empty>
        ) : (
          <ul className="min-h-0 flex-1 overflow-y-auto" aria-label={tx("Artifacts")}>
            {paged.rows.map((a, i) => {
              const k = kindOf(a.kind);
              return (
                <li key={a.id}>
                  <button type="button" aria-current={a.id === current?.id} onClick={() => { setId(a.id); setActive(i); }} className={cn("flex w-full items-center gap-2 border-b px-3 py-1.5 text-left hover:bg-hover", a.id === current?.id && "bg-selected", i === active && "shadow-[inset_2px_0_0_var(--accent)]")}>
                    <k.icon className="size-3.5 shrink-0 text-ink-3" aria-hidden />
                    <span className="min-w-0 flex-1"><span className="block [overflow-wrap:anywhere]">{tr(a.title)}</span><span className="block text-xs text-ink-3">{k.label} · {formatBytes(a.size)}</span></span>
                    <RelTime at={a.created_at} />
                  </button>
                </li>
              );
            })}
            {paged.hasNextPage && <li className="p-2 text-center"><Button size="sm" onClick={() => void paged.fetchNextPage()}>{tx("Load more")}</Button></li>}
          </ul>
        )}
      </Panel>
      <ResizeHandle />
      <Panel minSize={35}><div className="h-full overflow-y-auto">{current && <ArtifactView key={current.id} meta={current} />}</div></Panel>
    </PanelGroup>
    </div>
  );
}

/** Written for a person: shown formatted. */
const isProse = (a: Pick<Artifact, "kind" | "mime">) => a.mime === "text/markdown" || (a.mime === "text/plain" && ["summary", "report", "document"].includes(a.kind));

function ArtifactView({ meta }: { meta: Artifact }) {
  const q = useArtifact(meta.id);
  const to = useTo();
  const href = safeHref(meta.uri);
  return (
    <div className="space-y-3 p-3">
      <h3 className="text-md font-semibold [overflow-wrap:anywhere]">{tr(meta.title)}</h3>
      <KV items={[
        [tx("Kind"), kindOf(meta.kind).label], [tx("Type"), <span key="m" className="mono">{meta.mime}</span>], [tx("Size"), formatBytes(meta.size)], [tx("Created"), <RelTime key="c" at={meta.created_at} />],
        [tx("From"), <span key="f" className="flex gap-3">{meta.task_id && <Link className="text-accent hover:underline" to={to(`/tasks/${meta.task_id}`)}>{tx("Task")}</Link>}{meta.session_id && <Link className="text-accent hover:underline" to={to(`/sessions/${meta.session_id}`)}>{tx("Session")}</Link>}{!meta.task_id && !meta.session_id && <span className="text-ink-3">{tx("Not linked to a task or session")}</span>}</span>],
        ...(meta.uri ? [[tx("Location"), href ? <a key="u" className="inline-flex min-w-0 items-center gap-1 break-all text-accent hover:underline" href={href} target="_blank" rel="noreferrer noopener">{meta.uri}<ExternalLink className="size-3 shrink-0" /></a> : <span key="u" className="flex min-w-0 items-start gap-2"><span className="mono min-w-0 break-all">{meta.uri}</span><CopyButton text={meta.uri} className="shrink-0" /></span>] as [string, React.ReactNode]] : []),
      ]} />
      <Gate q={q}>
        {(a) => !a.content ? <p className="text-sm text-ink-3">{a.uri ? tx("Only the location is stored, not the content.") : tx("This artifact has no content.")}</p>
          : a.kind === "diff" || a.mime === "text/x-diff" || a.mime === "text/x-patch" ? <><DiffView patch={a.content} />{a.truncated && <p className="text-xs text-ink-3">{tx("Shortened by the collector.")}</p>}</>
          : isProse(a) ? <RichText text={a.content} truncated={a.truncated} />
          : <TextBlock text={a.content} mono={!/^text\/(plain|markdown)/.test(a.mime)} max={8000} truncated={a.truncated} />}
      </Gate>
    </div>
  );
}
