import { Info } from "lucide-react";
import { useState, type ReactNode } from "react";
import type { Attachment, AttachmentDelivery, Channel, TaskMessage } from "@/api/types";
import { Md } from "@/components/markdown";
import { StatusIcon } from "@/components/status";
import { RelTime } from "@/components/time";
import { Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { tr, tx } from "@/lib/i18n";
import { statusMeta } from "@/lib/status";
import { AttachmentChip } from "./attachments";
import { addedContext, ownWords } from "./text";

/** What happens to a message, in the words of a person. One table for composer, bubbles and inbox. */
export const WAY: Record<Channel["mechanism"], { label: string; help: string }> = {
  direct: { label: tx("Goes to the running agent"), help: tx("The agent gets it at its next step. Its present work goes on.") },
  parent_agent: { label: tx("Goes through the supervisor"), help: tx("The provider takes messages only for the supervisor. It gets this with the request to pass it on.") },
  queued: { label: tx("Waits for the end of the run"), help: tx("This agent takes no messages while it works. Afterwards a new run begins with your message.") },
  resume: { label: tx("Starts a new run"), help: tx("No agent works on this now. Your message goes on with the same conversation, in a new run.") },
  none: { label: tx("Cannot be sent"), help: "" },
};

/** One message. `mine` are the words of the person. */
export function Bubble({ mine, text, files, deliveries, footer, header, as: As = "li" }: {
  mine: boolean; text: string; files?: Attachment[]; deliveries?: AttachmentDelivery[]; footer?: ReactNode; header?: ReactNode; as?: "li" | "div";
}) {
  const [open, setOpen] = useState(false);
  const added = mine ? addedContext(text) : null;
  const words = mine ? ownWords(text) : text;
  return (
    <As className={cn("flex min-w-0 flex-col gap-1", mine ? "items-end" : "items-start")}>
      {header}
      {!!files?.length && <ul className={cn("flex max-w-[92%] flex-wrap gap-1.5", mine && "justify-end")}>{files.map((a) => <li key={a.id} className="min-w-0"><AttachmentChip a={a} delivery={deliveries?.find((d) => d.attachment_id === a.id)} /></li>)}</ul>}
      {words && (mine
        ? <div className="max-w-[85%] rounded-2xl rounded-br-md bg-selected px-3.5 py-2 whitespace-pre-wrap [overflow-wrap:anywhere]"><span className="sr-only">{tx("You:")} </span>{words}</div>
        : <div className="w-full min-w-0"><Md text={words} inner /></div>)}
      {added && <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="flex items-center gap-1 text-xs text-ink-3 hover:text-ink"><Info className="size-3" aria-hidden />{tx("Context sent along")}</button>}
      {added && open && <pre className="max-w-[92%] rounded-md border bg-bg px-2.5 py-1.5 font-sans text-xs whitespace-pre-wrap text-ink-2 [overflow-wrap:anywhere]">{added}</pre>}
      {footer}
    </As>
  );
}

/** Where a message is on its way. Delivered and received by the agent are different facts. */
export function MessageState({ m, children }: { m: TaskMessage; children?: ReactNode }) {
  const meta = statusMeta(m.status);
  const way = m.mechanism ?? (m.status === "QUEUED" ? "queued" : null);
  return (
    <span className={cn("flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-xs", m.status === "FAILED" ? "text-err" : "text-ink-3")}>
      <Tip content={[way ? WAY[way].help : null, m.status === "DELIVERED" ? tx("It was written to the provider. The agent has not confirmed it yet.") : null].filter(Boolean).join("\n") || meta.label}>
        <span className="flex items-center gap-1"><StatusIcon status={m.status} className="size-3" />{meta.label}{m.target === "sub_agent" && ` · ${tx("for {0}", m.agent_name ?? tx("a sub-agent"))}`}</span>
      </Tip>
      {m.error && <span className="[overflow-wrap:anywhere]">{tr(m.error)}</span>}
      <RelTime at={m.created_at} className="tnum text-ink-3" />
      {children}
    </span>
  );
}

/** Says before sending how the message will travel. */
export function WayNote({ c, className }: { c: Channel; className?: string }) {
  const w = WAY[c.mechanism];
  return (
    <Tip content={[w.help, tr(c.reason)].filter(Boolean).join("\n")}>
      <span role="note" className={cn("inline-flex min-w-0 items-center gap-1 text-xs", c.mechanism === "none" ? "text-warn" : "text-ink-2", className)}><StatusIcon status={c.mechanism === "none" ? "BLOCKED" : c.mechanism === "queued" ? "QUEUED" : c.mechanism === "resume" ? "READY" : "SENDING"} className="size-3" /><span className="min-w-0 [overflow-wrap:anywhere]">{c.mechanism === "none" ? tr(c.reason) : c.agent_name && c.mechanism === "parent_agent" ? `${w.label} → ${c.agent_name}` : w.label}</span></span>
    </Tip>
  );
}
