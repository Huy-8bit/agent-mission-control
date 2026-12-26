import { Download, Paperclip, Unlink, Upload as UploadIcon } from "lucide-react";
import { useEffect, useRef } from "react";
import { useIsAdmin, useLinkAttachment, useUnlinkAttachment } from "@/api/queries";
import type { Attachment, AttachmentDelivery, TaskDetail } from "@/api/types";
import { attachmentUrl } from "@/api/upload";
import { Section } from "@/components/layout";
import { Empty } from "@/components/states";
import { StatusIcon } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { formatBytes } from "@/lib/format";
import { tr, tx } from "@/lib/i18n";
import { statusMeta } from "@/lib/status";
import { AttachmentChip, DropZone, HOW, UploadList } from "../chat/attachments";
import { FilePicker } from "../chat/picker";
import { useUploads, type Uploads } from "../chat/uploads";

export function UploadButton({ uploads, label = tx("Upload files"), variant, size }: { uploads: Uploads; label?: string; variant?: "primary"; size?: "sm" }) {
  const input = useRef<HTMLInputElement>(null);
  return (
    <>
      <Button variant={variant} size={size} onClick={() => input.current?.click()}><UploadIcon />{label}</Button>
      <input ref={input} type="file" multiple hidden data-testid="upload-input" onChange={(e) => { uploads.add([...(e.target.files ?? [])]); e.target.value = ""; }} />
    </>
  );
}

/** What happened to a file in one run. */
export function DeliveryLine({ run, d }: { run: number; d: AttachmentDelivery }) {
  const bad = d.status === "FAILED" || d.status === "UNSUPPORTED";
  return (
    <span className={cn("flex items-center gap-1 text-xs", bad ? "text-err" : "text-ink-3")}><StatusIcon status={d.status === "PENDING" ? "QUEUED" : d.status} className="size-3" />
      {tx("Run {0}", run)}: {d.status === "DELIVERED" ? (d.mechanism ? tx("Given {0}", HOW[d.mechanism] ?? d.mechanism) : statusMeta(d.status).label) : d.status === "PENDING" ? tx("Not given yet") : statusMeta(d.status).label}{d.error && ` · ${tr(d.error)}`}</span>
  );
}

/** The files of a task, with what each run got of them. */
export function TaskFiles({ t }: { t: TaskDetail }) {
  const admin = useIsAdmin();
  const uploads = useUploads(t.workspace_id);
  const link = useLinkAttachment();
  const unlink = useUnlinkAttachment();
  // A file that is stored belongs to the task at once: this is not a message that waits to be sent.
  const { list, remove } = uploads;
  const linked = useRef(new Set<string>());
  const add = link.mutate;
  useEffect(() => {
    for (const u of list) {
      if (u.state !== "ready" || !u.attachment || linked.current.has(u.attachment.id)) continue;
      linked.current.add(u.attachment.id);
      add({ id: u.attachment.id, task_id: t.id }, { onSuccess: () => remove(u.key), onError: () => { if (u.attachment) linked.current.delete(u.attachment.id); } });
    }
  }, [list, remove, add, t.id]);
  const runs = [...t.executions].sort((a, b) => a.attempt - b.attempt);
  const toggle = (a: Attachment) => (t.attachments.some((x) => x.id === a.id) ? unlink : link).mutate({ id: a.id, task_id: t.id });
  return (
    <DropZone className="h-full overflow-y-auto px-5 py-4" disabled={!admin} onFiles={uploads.add}>
      <Section className="max-w-240" title={tx("Files of this task")} count={t.attachments.length} flush actions={admin && <><FilePicker workspaceId={t.workspace_id} chosen={t.attachments.map((a) => a.id)} onToggle={toggle} label={tx("Link a file")} /><UploadButton uploads={uploads} size="sm" /></>}>
        <UploadList uploads={uploads} className="border-b p-3" />
        {t.attachments.length ? (
          <ul className="divide-y">
            {t.attachments.map((a) => {
              const got = runs.flatMap((x) => { const d = x.deliveries.find((y) => y.attachment_id === a.id); return d ? [{ run: x.attempt, d }] : []; });
              return (
                <li key={a.id} className="flex flex-wrap items-center gap-x-3 gap-y-1.5 px-3 py-2">
                  <AttachmentChip a={a} />
                  <span className="min-w-32 flex-1 space-y-0.5">{got.length ? got.map((x) => <DeliveryLine key={x.run} {...x} />) : <span className="text-xs text-ink-3">{tx("No run was given this file yet.")}</span>}<span className="block text-xs text-ink-3">{a.created_by} · <RelTime at={a.created_at} className="tnum" /></span></span>
                  <span className="flex">
                    <Button asChild variant="ghost" size="iconSm"><a href={attachmentUrl(a.id)} download={a.name} aria-label={tx("Download {0}", a.name)}><Download /></a></Button>
                    {admin && <Button variant="ghost" size="iconSm" aria-label={tx("Take {0} out of this task", a.name)} disabled={unlink.isPending} onClick={() => unlink.mutate({ id: a.id, task_id: t.id })}><Unlink /></Button>}
                  </span>
                </li>
              );
            })}
          </ul>
        ) : !list.length && <Empty icon={Paperclip} title={tx("No files")}>{admin ? tx("Drop files here, or upload them. The next run gets them with the request.") : tx("This task has no files.")}</Empty>}
      </Section>
      <p className="mt-2 max-w-240 text-xs text-ink-3">{tx("“Given” means that the file was handed to the agent, not that the agent has read it.")} {t.attachments.length > 0 && tx("Together {0}.", formatBytes(t.attachments.reduce((n, a) => n + a.size, 0)))}</p>
    </DropZone>
  );
}
