import { Check, FolderOpen } from "lucide-react";
import { useState } from "react";
import { useAttachments } from "@/api/queries";
import type { Attachment } from "@/api/types";
import { attachmentUrl } from "@/api/upload";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { SearchInput } from "@/components/ui/input";
import { Popover, PopoverContent, PopoverTrigger, Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { formatBytes } from "@/lib/format";
import { useDebounced } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { kindIcon } from "./attachments";

/** Files that the workspace has already. Choosing one a second time takes it back. */
export function FilePicker({ workspaceId, chosen, onToggle, disabled, label }: { workspaceId?: string; chosen: readonly string[]; onToggle: (a: Attachment) => void; disabled?: boolean; label?: string }) {
  const [open, setOpen] = useState(false);
  const [text, setText] = useState("");
  const q = useAttachments({ workspace_id: workspaceId, q: useDebounced(text.trim(), 180) || undefined }, open);
  const name = tx("Choose from the files that are here already");
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <Tip content={label ? undefined : name}>
        <PopoverTrigger asChild><Button variant="ghost" size={label ? "sm" : "icon"} aria-label={label ? undefined : name} disabled={disabled}><FolderOpen />{label}</Button></PopoverTrigger>
      </Tip>
      <PopoverContent className="z-60 w-[min(92vw,360px)]" aria-label={name}>
        <div className="border-b p-2"><SearchInput value={text} onChange={setText} placeholder={tx("Find a file")} className="w-full" /></div>
        <ul className="max-h-72 overflow-y-auto p-1">
          {q.rows.map((a) => {
            const Icon = kindIcon(a.kind), on = chosen.includes(a.id);
            return (
              <li key={a.id}>
                <button type="button" aria-pressed={on} disabled={a.status !== "AVAILABLE"} onClick={() => onToggle(a)} className={cn("flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-hover disabled:opacity-50", on && "bg-selected")}>
                  {a.kind === "image" ? <img src={attachmentUrl(a.id, true)} alt="" loading="lazy" className="size-7 shrink-0 rounded border bg-bg object-cover" /> : <span className="flex size-7 shrink-0 items-center justify-center rounded bg-hover text-ink-2"><Icon className="size-4" aria-hidden /></span>}
                  <span className="min-w-0 flex-1"><span className="block [overflow-wrap:anywhere]">{a.name}</span><span className="block truncate text-xs text-ink-3">{formatBytes(a.size)} · <RelTime at={a.created_at} className="tnum" /></span></span>
                  {on && <Check className="size-4 shrink-0 text-accent" aria-hidden />}
                </button>
              </li>
            );
          })}
          {!q.rows.length && <li className="px-3 py-6 text-center text-sm text-ink-3">{q.error ? tx("Could not load this") : q.isFetching ? tx("Searching") : tx("No files here yet")}</li>}
          {q.hasNextPage && <li className="p-1 text-center"><Button size="sm" variant="ghost" disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>{tx("Load more")}</Button></li>}
        </ul>
      </PopoverContent>
    </Popover>
  );
}
