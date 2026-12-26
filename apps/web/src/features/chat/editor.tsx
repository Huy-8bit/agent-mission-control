import { Eye, Paperclip, PencilLine, SendHorizontal } from "lucide-react";
import { useRef, useState, type ClipboardEvent, type KeyboardEvent, type ReactNode, type Ref } from "react";
import type { Channel } from "@/api/types";
import { Md } from "@/components/markdown";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";
import { UploadList } from "./attachments";
import type { Uploads } from "./uploads";

/** True when there is something to send and nothing of it is still on its way. */
export const canSend = (text: string, uploads?: Uploads) => (!!text.trim() || !!uploads?.ids.length) && !uploads?.busy && !uploads?.broken;

/** The box in which every message is written: text with Markdown, files by button, paste or drop (wrap the area in a DropZone). */
export function MessageEditor({
  value, onChange, onSend, uploads, how, label, placeholder, disabled, sending, blocked, autoFocus, sendLabel, tools, actions, className, inputRef,
}: {
  value: string; onChange: (v: string) => void; onSend: () => void; uploads?: Uploads; how?: Channel["attachments"]; label: string; placeholder?: string; disabled?: boolean; sending?: boolean;
  /** Sending is not possible now, writing is. */
  blocked?: boolean; autoFocus?: boolean; sendLabel?: string; tools?: ReactNode; actions?: ReactNode; className?: string; inputRef?: Ref<HTMLTextAreaElement>;
}) {
  const pick = useRef<HTMLInputElement>(null);
  const [preview, setPreview] = useState(false);
  const ready = canSend(value, uploads) && !disabled && !sending && !blocked;
  const onKey = (e: KeyboardEvent) => {
    // An input method, such as one for Vietnamese, uses Enter to finish a word.
    if (e.key !== "Enter" || e.shiftKey || e.nativeEvent.isComposing) return;
    e.preventDefault();
    if (ready) onSend();
  };
  const onPaste = (e: ClipboardEvent) => {
    const files = [...e.clipboardData.files];
    // Text copied from an office program comes with a picture of itself. The text is meant.
    if (!uploads || !files.length || e.clipboardData.getData("text/plain")) return;
    e.preventDefault();
    uploads.add(files);
  };
  const waiting = uploads?.busy ? tx("Wait for the upload") : uploads?.broken ? tx("Remove the file that failed, or upload it again") : tx("Enter sends, Shift + Enter makes a new line");
  return (
    <div className={cn("rounded-xl border border-line-strong bg-bg focus-within:border-accent", disabled && "opacity-60", className)}>
      {uploads && <UploadList uploads={uploads} how={how} className="p-2 pb-0" />}
      {preview
        ? <div className="max-h-72 min-h-12 overflow-y-auto px-3 py-2">{value.trim() ? <Md text={value} /> : <p className="text-ink-3">{tx("Nothing to show yet")}</p>}</div>
        : <textarea ref={inputRef} aria-label={label} autoFocus={autoFocus} rows={1} disabled={disabled} value={value} onChange={(e) => onChange(e.target.value)} onKeyDown={onKey} onPaste={onPaste} placeholder={placeholder}
            className="field-sizing-content block max-h-72 min-h-11 w-full resize-none bg-transparent px-3 py-2.5 outline-none" />}
      <div className="flex flex-wrap items-center gap-1 px-1.5 pb-1.5">
        {uploads && <>
          <input ref={pick} type="file" multiple hidden aria-hidden tabIndex={-1} data-testid="file-input" onChange={(e) => { if (e.target.files?.length) uploads.add([...e.target.files]); e.target.value = ""; }} />
          <Tip content={tx("Attach files. You can also paste or drop them")}><Button variant="ghost" size="icon" aria-label={tx("Attach files")} disabled={disabled} onClick={() => pick.current?.click()}><Paperclip /></Button></Tip>
        </>}
        <Tip content={preview ? tx("Write on") : tx("Preview the formatting")}><Button variant="ghost" size="icon" aria-pressed={preview} aria-label={tx("Preview the formatting")} disabled={disabled} onClick={() => setPreview(!preview)}>{preview ? <PencilLine /> : <Eye />}</Button></Tip>
        {tools}
        <span className="ml-auto flex items-center gap-1.5">
          {actions}
          <Tip content={waiting}>
            <Button aria-label={sendLabel ? undefined : tx("Send")} size={sendLabel ? "md" : "icon"} aria-disabled={!ready} onClick={() => ready && onSend()}><SendHorizontal />{sendLabel}</Button>
          </Tip>
        </span>
      </div>
    </div>
  );
}
