import { CircleStop, ListPlus, LoaderCircle } from "lucide-react";
import { useEffect, useRef, useState, type Ref } from "react";
import { ApiError } from "@/api/client";
import { errorText, useCancelExecution, useChannel, useExecutionTargets, useIsAdmin, useSendMessage, useSession, useTask } from "@/api/queries";
import type { Agent, Attachment, Execution } from "@/api/types";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/controls";
import { Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { tr, tx } from "@/lib/i18n";
import { statusMeta } from "@/lib/status";
import { EffortSelect, ModelSelect } from "../factory/models";
import { agentLabel } from "../graph/agent-graph";
import { supervises } from "../team/crew";
import { openTaskDraft } from "../tasks/draft";
import { useDraft } from "./drafts";
import { canSend, MessageEditor } from "./editor";
import { WayNote } from "./message";
import { FilePicker } from "./picker";
import { useUploads, type Uploads } from "./uploads";

/** The id of a message is made once and stays while the same message is sent again, so it cannot arrive twice. */
export function useMessageId() {
  const last = useRef({ id: "", of: "" });
  return {
    of: (message: unknown) => {
      const key = JSON.stringify(message);
      if (last.current.of !== key) last.current = { id: crypto.randomUUID(), of: key };
      return last.current.id;
    },
    /** It has arrived. The same words again are a new message. */
    done: () => { last.current = { id: "", of: "" }; },
  };
}

export type Compose = { text: string; setText: (t: string) => void; uploads: Uploads; take: (text: string, files: Attachment[]) => void };
/** What is being written: the text stays when the page is left, files belong to this visit. */
export function useCompose(key: string, workspaceId: string | undefined): Compose {
  const [text, setText] = useDraft(key);
  const uploads = useUploads(workspaceId);
  return { text, setText, uploads, take: (t, files) => { setText(text.trim() && text.trim() !== t.trim() ? `${t}\n\n${text}` : t); for (const f of files) uploads.attach(f); } };
}
export function FileButton({ uploads, workspaceId, disabled }: { uploads: Uploads; workspaceId?: string; disabled?: boolean }) {
  return <FilePicker workspaceId={workspaceId} disabled={disabled} chosen={uploads.ids} onToggle={(a) => { const u = uploads.list.find((x) => x.attachment?.id === a.id); if (u) uploads.remove(u.key); else uploads.attach(a); }} />;
}

/** Writes to an agent. It says before sending how the message travels, and offers only what has an effect. */
export function MessageBox({ taskId, sessionId, agentId, agents = [], active, compose, compact, inputRef }: {
  taskId?: string; sessionId?: string; /** The box writes to this agent only. */ agentId?: string; /** Sub-agents that can be chosen. */ agents?: Agent[]; active?: Execution; compose: Compose; compact?: boolean; inputRef?: Ref<HTMLTextAreaElement>;
}) {
  const admin = useIsAdmin();
  const [picked, setPicked] = useState<string>();
  const to = agentId ?? picked;
  const channel = useChannel({ task_id: taskId, session_id: sessionId, agent_id: to }, admin);
  const c = channel.data;
  const task = useTask(taskId).data;
  const session = useSession(c?.session_id ?? sessionId).data;
  const target = useExecutionTargets(admin && !!c?.starts_run).data?.find((t) => t.machine_id === session?.machine.id && t.provider === session?.provider);
  const send = useSendMessage();
  const cancel = useCancelExecution();
  const ids = useMessageId();
  const [run, setRun] = useState({ model: "", effort: "", mode: "" });
  const [error, setError] = useState<string>();
  const [stopping, setStopping] = useState(false);
  const { text, setText, uploads } = compose;
  const now = useRef(text);
  now.current = text;

  // The round button of the assistant stands above this box, not on its Send button.
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = box.current, root = document.documentElement.style;
    if (!el) return;
    const ro = new ResizeObserver(() => root.setProperty("--dock", `${el.offsetHeight}px`));
    ro.observe(el);
    return () => { ro.disconnect(); root.removeProperty("--dock"); };
  }, [admin]);

  const ready = !!c && c.mechanism !== "none" && !send.isPending && canSend(text, uploads);
  const submit = () => {
    const goal = taskId ?? c?.task_id;
    if (!ready || !goal || c.mechanism === "none") return;
    const words = text;
    const body = {
      session_id: c.session_id ?? undefined, agent_id: c.agent_id ?? undefined, text: words.trim(), attachment_ids: uploads.ids.length ? uploads.ids : undefined,
      ...(c.starts_run ? { model: run.model || undefined, effort: run.effort || undefined, permission_mode: run.mode || undefined } : {}),
    };
    setError(undefined);
    send.mutate({ task_id: goal, message_id: ids.of(body), ...body, mechanism: c.mechanism }, {
      onSuccess: () => { ids.done(); if (now.current === words) setText(""); uploads.clear(); },
      onError: (e) => {
        setError(errorText(e));
        if (e instanceof ApiError && e.code === "channel_changed") void channel.refetch();
      },
    });
  };

  // "Stop and send": the message must not reach the run that ends, so it waits here until a new one can begin.
  const { refetch } = channel;
  useEffect(() => {
    if (!stopping) return;
    const t = setInterval(() => void refetch(), 1500);
    return () => clearInterval(t);
  }, [stopping, refetch]);
  const go = useRef(submit);
  go.current = submit;
  const free = stopping && c?.mechanism === "resume";
  useEffect(() => { if (free) { setStopping(false); go.current(); } }, [free]);

  if (!admin) return <p role="note" className="shrink-0 border-t bg-surface px-4 py-2 text-sm text-ink-3">{tx("Only an admin can write to agents.")}</p>;
  const none = c?.mechanism === "none";
  const chosen = agents.find((a) => a.id === picked);
  const canStop = !!active?.can_cancel && !active.cancel_requested_at && !c?.starts_run && !none;
  return (
    <div ref={box} className={cn("shrink-0 border-t bg-surface", compact ? "p-2.5" : "px-4 py-3")}>
      <div className="mx-auto max-w-280 space-y-1.5">
        {error && <p role="alert" className="text-sm text-err">{error}</p>}
        {channel.error && !c && <p role="alert" className="text-sm text-err">{errorText(channel.error)}</p>}
        <MessageEditor
          inputRef={inputRef} label={tx("Message to the agent")} value={text} onChange={setText} onSend={submit} uploads={uploads} how={c?.attachments} disabled={none} blocked={!c || none || stopping} sending={send.isPending}
          placeholder={none ? tx("Nothing can be sent now") : c?.starts_run ? tx("Write on: ask, correct, or give the next piece of work") : tx("Write to the agent while it works")}
          sendLabel={c?.starts_run ? tx("Start a new run") : undefined}
          tools={<FileButton uploads={uploads} workspaceId={task?.workspace_id ?? session?.workspace.id} disabled={none} />}
          actions={canStop && (text.trim() || uploads.ids.length > 0) && !stopping && (
            <Tip content={tx("Stops the present work. Your message then starts a new run in the same conversation.")}><Button variant="ghost" disabled={!ready} onClick={() => { cancel.mutate(active.id, { onSuccess: () => setStopping(true) }); }}><CircleStop />{tx("Stop and send")}</Button></Tip>
          )}
        />
        <div className="flex min-h-6 flex-wrap items-center gap-x-3 gap-y-1 px-1">
          {!agentId && !none && agents.length > 0 && (
            <Select size="sm" className="h-6 max-w-56 text-xs" label={tx("Write to")} value={picked ?? "main"} onChange={(v) => { setPicked(v === "main" ? undefined : v); setError(undefined); }}
              options={[{ value: "main", label: supervises((sessionId ?? agents[0]?.session_id), task?.executions ?? [], agents) ? tx("Supervisor") : tx("Main agent") }, ...agents.filter((a) => a.status === "RUNNING" || a === chosen).map((a) => ({ value: a.id, label: agentLabel(a), hint: a.status === "RUNNING" ? (a.activity ?? undefined) : statusMeta(a.status).label }))]} />
          )}
          {stopping
            ? <span role="status" className="flex items-center gap-1.5 text-xs text-ink-2"><LoaderCircle className="size-3 animate-spin motion-reduce:animate-none" aria-hidden />{tx("Stopping the run. Your message goes out when it has ended.")}<Button variant="link" size="sm" onClick={() => setStopping(false)}>{tx("Do not send it")}</Button></span>
            : c ? <WayNote c={c} className={none ? "[&>span]:whitespace-normal" : undefined} /> : !channel.error && <span className="text-xs text-ink-3">{tx("Finding out how the message travels")}</span>}
          {none && task && !task.workflow && <Button size="sm" variant="ghost" onClick={() => openTaskDraft({ parent_task_id: task.id, workspace_id: task.workspace_id, project_id: task.project_id ?? undefined, repository_id: task.repository_id ?? undefined, description: text })}><ListPlus />{tx("Create a follow-up task")}</Button>}
          {c?.starts_run && target && (
            <span className="ml-auto flex flex-wrap items-center gap-1.5">
              {target.models.length > 0 && <ModelSelect size="sm" className="h-6 w-32 text-xs" label={tx("Model")} empty={tx("Same model")} models={target.models} value={run.model} onChange={(model) => setRun({ ...run, model })} />}
              {target.efforts.length > 0 && <EffortSelect size="sm" className="h-6 w-32 text-xs" label={tx("Effort")} empty={tx("Same effort")} efforts={target.efforts} value={run.effort} onChange={(effort) => setRun({ ...run, effort })} />}
              <Select size="sm" className="h-6 w-36 text-xs" label={tx("Permission mode")} clearable placeholder={tx("Same permissions")} value={run.mode || undefined} onChange={(v) => setRun({ ...run, mode: v ?? "" })} options={target.execution_modes.map((m) => ({ value: m.id, label: tr(m.name), hint: tr(m.description) }))} />
            </span>
          )}
        </div>
      </div>
    </div>
  );
}
