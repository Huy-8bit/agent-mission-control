import { Download, EllipsisVertical, Link2, Paperclip, Trash2, X } from "lucide-react";
import { useEffect, useState } from "react";
import { Link } from "react-router";
import { useAttachments, useDeleteAttachment, useIsAdmin, useLinkAttachment, useProjects, useSettings, useUnlinkAttachment } from "@/api/queries";
import type { Attachment, AttachmentKind } from "@/api/types";
import { attachmentUrl } from "@/api/upload";
import { Page, PageHeader } from "@/components/layout";
import { Empty, ErrorState, RowSkeleton } from "@/components/states";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Segmented } from "@/components/ui/controls";
import { SearchInput } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { ConfirmDialog, Tip } from "@/components/ui/overlay";
import { AttachmentChip, DropZone, UploadList } from "@/features/chat/attachments";
import { useUploads } from "@/features/chat/uploads";
import { TaskName, TaskPicker } from "@/features/tasks/pickers";
import { UploadButton } from "@/features/tasks/task-files";
import { formatBytes } from "@/lib/format";
import { useDebounced, useFilters } from "@/lib/hooks";
import { tr, tx } from "@/lib/i18n";
import { useNames, useTo, useWorkspaceFilter } from "@/lib/nav";

const KINDS: Record<AttachmentKind, string> = { image: tx("Picture"), pdf: "PDF", text: tx("Text"), office: tx("Office document") };
const unused = (a: Attachment) => !a.task_ids.length && !a.project_ids.length && !a.message_count;

/** Every file that was given to Mission Control, and what it is used for. */
export default function FilesPage() {
  const { get, set } = useFilters();
  const admin = useIsAdmin();
  const workspace = useWorkspaceFilter(), only = get("use") === "unused";
  const [text, setText] = useState(get("q") ?? "");
  const q = useAttachments({ workspace_id: workspace, q: useDebounced(text.trim(), 200) || undefined });
  const days = useSettings().data?.attachment_days;
  const uploads = useUploads(workspace);
  // A stored file moves from the list of uploads to the list below it.
  const { list, remove } = uploads;
  const { refetch } = q;
  useEffect(() => {
    const stored = list.filter((u) => u.state === "ready");
    if (stored.length) void refetch().then(() => stored.forEach((u) => remove(u.key)));
  }, [list, remove, refetch]);
  const rows = only ? q.rows.filter(unused) : q.rows;
  const filtered = !!text.trim() || only;
  return (
    <Page>
      <PageHeader title={tx("Files")} intro={tx("Files that people attached to tasks and messages. A run gets a copy of what its task has.")} actions={admin && <UploadButton uploads={uploads} variant="primary" />}>
        <SearchInput value={text} onChange={(v) => { setText(v); set({ q: v.trim() || undefined }); }} placeholder={tx("Find a file")} className="w-60" />
        <Segmented label={tx("Show")} value={only ? "unused" : "all"} onChange={(v) => set({ use: v === "unused" ? "unused" : undefined })} options={[{ value: "all", label: tx("All files") }, { value: "unused", label: tx("Not used") }]} />
        {days !== undefined && <span className="ml-auto text-sm text-ink-3">{days ? tx("Files that nothing uses are deleted after {0} days.", days) : tx("Files are kept until you delete them.")}</span>}
      </PageHeader>
      <DropZone className="min-h-0 flex-1 overflow-y-auto" disabled={!admin} onFiles={uploads.add}>
        <UploadList uploads={uploads} className="border-b bg-surface px-4 py-3" />
        {!q.data ? (q.error ? <ErrorState error={q.error} retry={() => void q.refetch()} /> : <RowSkeleton rows={10} />)
          : rows.length ? (
            <ul aria-label={tx("Files")} className="divide-y">{rows.map((a) => <Row key={a.id} a={a} admin={admin} days={days} />)}</ul>
          ) : <Empty icon={Paperclip} title={filtered ? tx("No file fits") : tx("No files yet")}>{filtered ? tx("Change the search or the filter.") : admin ? tx("Drop files here, or attach them while you write a message or a task.") : tx("Nobody has attached a file so far.")}</Empty>}
        {q.hasNextPage && <p className="p-3 text-center"><Button size="sm" disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>{tx("Load more")}</Button></p>}
      </DropZone>
    </Page>
  );
}

function Row({ a, admin, days }: { a: Attachment; admin: boolean; days: number | undefined }) {
  const to = useTo();
  const names = useNames();
  const link = useLinkAttachment();
  const unlink = useUnlinkAttachment();
  const drop = useDeleteAttachment();
  const projects = useProjects().data;
  const [ask, setAsk] = useState(false);
  const free = unused(a);
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-2 hover:bg-hover/50">
      <div className="w-56 max-w-full"><AttachmentChip a={a} /></div>
      <p className="w-40 text-sm text-ink-3">{KINDS[a.kind]} · {names.workspace(a.workspace_id)}<br />{a.created_by} · <RelTime at={a.created_at} className="tnum" /></p>
      <div className="flex min-w-36 flex-1 flex-wrap items-center gap-1.5 text-sm">
        {free && <Tip content={days ? tx("Nothing uses this file. It is deleted {0} days after the upload.", days) : undefined}><span className="rounded-sm border border-dashed border-line-strong px-1.5 text-xs text-ink-2">{tx("Not used")}</span></Tip>}
        {a.task_ids.map((id) => (
          <span key={id} className="inline-flex h-6 max-w-60 min-w-0 items-center gap-1 rounded-md border bg-surface pl-2 text-xs last:pr-0"><Link to={to(`/tasks/${id}`, { tab: "files" })} className="flex min-w-0 truncate hover:underline"><TaskName id={id} /></Link>
            {admin ? <button type="button" aria-label={tx("Take {0} out of this task", a.name)} disabled={unlink.isPending} onClick={() => unlink.mutate({ id: a.id, task_id: id })} className="rounded p-1 text-ink-3 hover:text-ink"><X className="size-3" /></button> : <span className="w-1" />}</span>
        ))}
        {a.project_ids.map((id) => <Link key={id} to={to("/projects", { id })} className="inline-flex h-6 items-center rounded-md border bg-surface px-2 text-xs hover:underline">{projects?.find((p) => p.id === id)?.name ?? tx("Project")}</Link>)}
      </div>
      <span className="flex items-center">
        {admin && <TaskPicker workspace={a.workspace_id} exclude={a.task_ids} onPick={(id) => link.mutate({ id: a.id, task_id: id })} trigger={<Button variant="ghost" size="sm"><Link2 />{tx("Link to a task")}</Button>} />}
        <Button asChild variant="ghost" size="icon"><a href={attachmentUrl(a.id)} download={a.name} aria-label={tx("Download {0}", a.name)}><Download /></a></Button>
        {admin && <Menu><MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={tx("More for {0}", a.name)}><EllipsisVertical /></Button></MenuTrigger><MenuContent align="end"><MenuItem danger onSelect={() => setAsk(true)}><Trash2 />{tx("Delete the file")}</MenuItem></MenuContent></Menu>}
      </span>
      {a.error && <p className="w-full text-sm text-err">{tr(a.error)}</p>}
      <ConfirmDialog open={ask} onOpenChange={setAsk} title={tx("Delete this file?")} danger confirmLabel={tx("Delete the file")} busy={drop.isPending} onConfirm={() => drop.mutate(a.id, { onSuccess: () => setAsk(false) })}>
        {tx("“{0}” ({1}) is removed for good.", a.name, formatBytes(a.size))} {free ? tx("Nothing uses it.") : tx("It also disappears from {0} tasks. Runs that got it keep their copy; later runs do not get it.", a.task_ids.length)}
      </ConfirmDialog>
    </li>
  );
}
