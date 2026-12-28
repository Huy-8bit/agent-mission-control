import { CircleX, Download, ExternalLink, File as FileIcon, FileImage, FileText, FileType2, RotateCw, X } from "lucide-react";
import { useState, type DragEvent, type ReactNode } from "react";
import { useAttachmentText } from "@/api/queries";
import type { Attachment, AttachmentDelivery, AttachmentKind, Channel } from "@/api/types";
import { attachmentUrl } from "@/api/upload";
import { TextBlock } from "@/components/layout";
import { Gate } from "@/components/states";
import { StatusIcon } from "@/components/status";
import { Button } from "@/components/ui/button";
import { Dialog, Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { formatBytes } from "@/lib/format";
import { tr, tx } from "@/lib/i18n";
import { statusMeta } from "@/lib/status";
import type { Upload, Uploads } from "./uploads";

const ICON = { image: FileImage, pdf: FileType2, text: FileText, office: FileText } as const;
export const kindIcon = (k: AttachmentKind | undefined) => (k ? ICON[k] : FileIcon);

/** How a provider takes a file. "Given" never means that the agent has read it. */
export const HOW: Record<string, string> = {
  native_image: tx("as a picture"), native_document: tx("as a document"), extracted_text: tx("as extracted text"), file_reference: tx("as a file that the agent can open"), unsupported: tx("not possible with this provider"),
};

const Frame = ({ children, className }: { children: ReactNode; className?: string }) => (
  <span className={cn("group/f relative flex min-h-11 max-w-64 min-w-0 items-center gap-2 rounded-lg border border-line-strong bg-surface pr-1.5 pl-1.5 text-left text-sm", className)}>{children}</span>
);
const Thumb = ({ src, kind }: { src?: string; kind?: AttachmentKind }) => {
  const Icon = kindIcon(kind);
  return src
    ? <img src={src} alt="" className="size-8 shrink-0 rounded-md border bg-bg object-cover" />
    : <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-hover text-ink-2"><Icon className="size-4" strokeWidth={1.75} aria-hidden /></span>;
};

/** One file of a message that is being written. */
function UploadChip({ u, uploads, how }: { u: Upload; uploads: Uploads; how?: Channel["attachments"] }) {
  const [open, setOpen] = useState(false);
  const going = u.state === "waiting" || u.state === "uploading";
  const means = u.attachment && how?.[u.attachment.kind];
  const note = u.state === "waiting" ? tx("Waiting") : u.state === "uploading" ? tx("Uploading {0}%", Math.round(u.progress * 100)) : u.state === "processing" ? tx("Processing") : u.state === "cancelled" ? tx("Upload stopped")
    : u.state === "failed" ? (tr(u.error) ?? tx("Upload failed")) : [formatBytes(u.size), means === "unsupported" ? HOW.unsupported : null].filter(Boolean).join(" · ");
  const bad = u.state === "failed" || means === "unsupported";
  return (
    <li>
      <Frame className={cn(bad && "border-err/60")}>
        <button type="button" disabled={!u.attachment} onClick={() => setOpen(true)} aria-label={u.attachment ? tx("Preview {0}", u.name) : u.name} className="flex min-w-0 items-center gap-2 text-left">
          <Thumb src={u.preview} kind={u.attachment?.kind} />
          <Tip content={`${u.name}\n${note}${means && means !== "unsupported" ? `\n${tx("The agent gets it {0}", HOW[means] ?? means)}` : ""}`}>
            <span className="min-w-0"><span className="block truncate font-medium">{u.name}</span><span role="status" className={cn("block text-xs", bad ? "[overflow-wrap:anywhere] text-err" : "truncate text-ink-3")}>{note}</span></span>
          </Tip>
        </button>
        {(u.state === "failed" || u.state === "cancelled") && u.file && <Button variant="ghost" size="iconSm" aria-label={tx("Upload {0} again", u.name)} onClick={() => uploads.retry(u.key)}><RotateCw /></Button>}
        {going
          ? <Button variant="ghost" size="iconSm" aria-label={tx("Stop the upload of {0}", u.name)} onClick={() => uploads.cancel(u.key)}><CircleX /></Button>
          : <Button variant="ghost" size="iconSm" aria-label={tx("Remove {0}", u.name)} onClick={() => uploads.remove(u.key)}><X /></Button>}
        {u.state === "uploading" && <span role="progressbar" aria-label={u.name} aria-valuenow={Math.round(u.progress * 100)} aria-valuemin={0} aria-valuemax={100} className="absolute inset-x-1.5 bottom-0 h-0.5 overflow-hidden rounded-full bg-line"><span className="block h-full bg-run" style={{ width: `${u.progress * 100}%` }} /></span>}
      </Frame>
      {open && u.attachment && <AttachmentDialog a={u.attachment} onClose={() => setOpen(false)} />}
    </li>
  );
}
export function UploadList({ uploads, how, className }: { uploads: Uploads; how?: Channel["attachments"]; className?: string }) {
  if (!uploads.list.length) return null;
  return <ul aria-label={tx("Attached files")} className={cn("flex flex-wrap gap-1.5", className)}>{uploads.list.map((u) => <UploadChip key={u.key} u={u} uploads={uploads} how={how} />)}</ul>;
}

/** A stored file. With `delivery` it also says whether an agent was given it, and how. */
export function AttachmentChip({ a, delivery, actions }: { a: Attachment; delivery?: AttachmentDelivery; actions?: ReactNode }) {
  const [open, setOpen] = useState(false);
  const m = delivery && statusMeta(delivery.status);
  const said = delivery && (delivery.status === "DELIVERED" && delivery.mechanism ? tx("Given {0}", HOW[delivery.mechanism] ?? delivery.mechanism) : delivery.status === "PENDING" ? tx("Not given yet") : m?.label);
  return (
    <Frame>
      <button type="button" onClick={() => setOpen(true)} aria-label={tx("Preview {0}", a.name)} className="flex min-w-0 items-center gap-2 text-left">
        <Thumb src={a.kind === "image" ? attachmentUrl(a.id, true) : undefined} kind={a.kind} />
        <Tip content={[a.name, delivery?.error ? tr(delivery.error) : null, a.error ? tr(a.error) : null].filter(Boolean).join("\n")}>
          <span className="min-w-0"><span className="block truncate font-medium text-ink">{a.name}</span>
            <span className={cn("flex items-center gap-1 truncate text-xs [&_svg]:size-3", delivery?.status === "FAILED" || a.status === "FAILED" ? "text-err" : "text-ink-3")}>{delivery ? <><StatusIcon status={delivery.status === "PENDING" ? "QUEUED" : delivery.status} />{said}</> : a.status === "FAILED" ? tx("Its text cannot be read") : formatBytes(a.size)}</span></span>
        </Tip>
      </button>
      {actions}
      {open && <AttachmentDialog a={a} onClose={() => setOpen(false)} />}
    </Frame>
  );
}

export function AttachmentDialog({ a, onClose }: { a: Attachment; onClose: () => void }) {
  const text = useAttachmentText(a.id, a.has_text);
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()} title={<span className="[overflow-wrap:anywhere]">{a.name}</span>} description={[a.mime, formatBytes(a.size), a.meta.width ? `${a.meta.width} × ${a.meta.height}` : null].filter(Boolean).join(" · ")} className="w-[min(96vw,960px)]"
      footer={<>
        {(a.kind === "image" || a.kind === "pdf") && <Button asChild><a href={attachmentUrl(a.id, true)} target="_blank" rel="noreferrer noopener"><ExternalLink />{tx("Open in a new tab")}</a></Button>}
        <Button asChild><a href={attachmentUrl(a.id)} download={a.name}><Download />{tx("Download")}</a></Button>
      </>}>
      {a.error && <p role="alert" className="mb-2 text-sm text-err">{tr(a.error)}</p>}
      {a.kind === "image" ? <img src={attachmentUrl(a.id, true)} alt={a.name} className="mx-auto max-h-[68vh] max-w-full rounded-md object-contain" />
        : a.has_text ? <Gate q={text}>{(t) => <><TextBlock text={t.text} mono={a.kind === "text"} max={20_000} />{t.truncated && <p className="mt-1 text-sm text-ink-3">{tx("The text is shortened. The agent gets the same part.")}</p>}</>}</Gate>
        : <p className="py-8 text-center text-ink-3">{a.kind === "pdf" ? tx("Open the document in a new tab to read it.") : tx("There is no preview for this file.")}</p>}
    </Dialog>
  );
}

/** Takes files that are dropped anywhere on it. */
export function DropZone({ onFiles, disabled, children, className }: { onFiles: (f: File[]) => void; disabled?: boolean; children: ReactNode; className?: string }) {
  const [depth, setDepth] = useState(0);
  const has = (e: DragEvent) => !disabled && [...e.dataTransfer.types].includes("Files");
  return (
    <div
      className={cn("relative", className)}
      onDragEnter={(e) => { if (has(e)) { e.preventDefault(); setDepth((d) => d + 1); } }}
      onDragOver={(e) => { if (has(e)) { e.preventDefault(); e.dataTransfer.dropEffect = "copy"; } }}
      onDragLeave={(e) => { if (has(e)) setDepth((d) => Math.max(0, d - 1)); }}
      onDrop={(e) => { if (!has(e)) return; e.preventDefault(); setDepth(0); if (e.dataTransfer.files.length) onFiles([...e.dataTransfer.files]); }}
    >
      {children}
      {depth > 0 && <div aria-hidden className="pointer-events-none absolute inset-1 z-20 flex items-center justify-center rounded-lg border-2 border-dashed border-accent bg-bg/85 font-medium">{tx("Drop files here")}</div>}
    </div>
  );
}
