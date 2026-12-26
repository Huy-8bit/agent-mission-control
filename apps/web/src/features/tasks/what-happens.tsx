import { Bot, FolderOpen, Paperclip, ShieldCheck, type LucideIcon } from "lucide-react";
import type { ReactNode } from "react";
import { useProviders } from "@/api/queries";
import type { AttachmentKind, ExecutionTarget, Project, ProviderStatus } from "@/api/types";
import { useMachineWords } from "@/features/shell/machines";
import { tr, tx } from "@/lib/i18n";
import { HOW } from "../chat/attachments";
import type { Uploads } from "../chat/uploads";
import { effortName, modelName } from "../factory/models";
import type { ExecForm } from "./form";

/** How a run of this provider would take a file. The server decides by the same rule. */
export function deliveryOf(kind: AttachmentKind, d: ProviderStatus["descriptor"] | undefined): keyof typeof HOW | undefined {
  if (!d) return undefined;
  const can = (c: string) => { const l = d.capabilities[c]?.level; return !!l && l !== "unsupported"; };
  if (kind === "image" && can("image_input")) return "native_image";
  if (kind === "pdf" && can("document_input")) return "native_document";
  if (kind === "office") return "extracted_text";
  return can("file_input") ? "file_reference" : "unsupported";
}

const Line = ({ icon: Icon, children }: { icon: LucideIcon; children: ReactNode }) => <li className="flex min-w-0 items-start gap-2"><Icon className="mt-0.5 size-3.5 shrink-0 text-ink-3" aria-hidden /><span className="min-w-0 [overflow-wrap:anywhere]">{children}</span></li>;

/** Where and how a new task runs, in one line, also while the options are folded. */
export function WhatHappens({ exec, target, staged, project, uploads, className }: { exec: ExecForm; target: ExecutionTarget | undefined; staged: boolean; project: Project | undefined; uploads: Uploads; className?: string }) {
  const descriptor = useProviders().data?.find((p) => p.machine_id === target?.machine_id && p.descriptor.id === target.provider)?.descriptor;
  const { on } = useMachineWords();
  const files = uploads.list.filter((u) => u.attachment);
  const mode = target?.execution_modes.find((m) => m.id === exec.permission_mode);
  return (
    <section aria-label={tx("What will happen")} className={className}>
      {!target ? <p className="text-sm text-ink-2">{tx("The task is only written down. No agent starts until you choose where it runs.")}</p> : (
        <ul className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
          <Line icon={Bot}>{on(target.provider_name, target.machine_name)}{exec.model && ` · ${modelName(exec.model, target.models)}`}{exec.effort && ` · ${effortName(exec.effort)}`}</Line>
          <Line icon={FolderOpen}>{exec.cwd.trim() ? <span className="mono">{exec.cwd}</span> : <span className="text-warn">{tx("No folder chosen yet")}</span>}{exec.use_worktree && !staged && ` · ${tx("in a new Git worktree")}`}{project && <span className="text-ink-3"> · {project.name}</span>}</Line>
          <Line icon={ShieldCheck}>{mode ? tr(mode.name) : <span className="text-warn">{tx("No permission mode chosen yet")}</span>}{mode?.description && <span className="text-ink-3"> · {tr(mode.description)}</span>}</Line>
          {files.length > 0 && <Line icon={Paperclip}>{files.map((u, i) => { const how = u.attachment && deliveryOf(u.attachment.kind, descriptor); return <span key={u.key}>{i > 0 && ", "}{u.name}{how && <span className={how === "unsupported" ? "text-err" : "text-ink-3"}> ({HOW[how]})</span>}</span>; })}</Line>}
        </ul>
      )}
    </section>
  );
}
