import { Bot, CircleStop, ListPlus } from "lucide-react";
import { useMemo, useRef, useState } from "react";
import { ApiError } from "@/api/client";
import { errorText, useApprovals, useCancelExecution, useChannel, useDeleteMessage, useEvents, useExecutionTargets, useIsAdmin, useSendMessage, useStartConversation, useTask, useToolCalls } from "@/api/queries";
import type { Attachment, TaskDetail } from "@/api/types";
import { ErrorState, RowSkeleton } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { tr, tx } from "@/lib/i18n";
import { DropZone } from "../chat/attachments";
import { canSend, MessageEditor } from "../chat/editor";
import { Bubble, WayNote } from "../chat/message";
import { FileButton, useCompose, useMessageId } from "../chat/message-box";
import { ownWords } from "../chat/text";
import { buildThread, type Entry } from "../chat/thread";
import { ScrollBox, Thread, Unfinished, Working } from "../chat/thread-view";
import { lastRun } from "../tasks/place";
import { openTaskDraft, titleOf } from "../tasks/draft";
import { Ask, Used } from "./answers";
import { ScopeChip, useScope } from "./scope";

const NOBODY: ReadonlySet<string> = new Set();
export const Face = ({ className }: { className?: string }) => <span aria-hidden className={cn("flex size-7 shrink-0 items-center justify-center rounded-full bg-accent/15 text-accent", className)}><Bot className="size-4" /></span>;

type ChatProps = { id: string | undefined; onStarted: (id: string) => void; onGone: () => void; autoFocus?: boolean };

/** One conversation with the assistant, or the beginning of a new one. The same in the window, the side panel and the page. */
export function AssistantChat({ id, onStarted, onGone, autoFocus }: ChatProps) {
  const q = useTask(id);
  if (id && !q.data) {
    const gone = q.error instanceof ApiError && q.error.status === 404;
    if (gone) return <div className="flex flex-1 flex-col items-center justify-center gap-2 p-6 text-center text-ink-2"><p>{tx("This conversation does not exist any more.")}</p><Button onClick={onGone}>{tx("New conversation")}</Button></div>;
    return q.error ? <ErrorState error={q.error} retry={() => void q.refetch()} /> : <RowSkeleton rows={6} />;
  }
  return <Chat key={id ?? "new"} t={id ? q.data : undefined} onStarted={onStarted} autoFocus={autoFocus} />;
}

function Chat({ t, onStarted, autoFocus }: { t: TaskDetail | undefined; onStarted: (id: string) => void; autoFocus?: boolean }) {
  const admin = useIsAdmin();
  const targets = useExecutionTargets(admin);
  const of = { task_id: t?.id };
  const says = useEvents({ ...of, type: "message.*" }, { enabled: !!t });
  const calls = useToolCalls(of, !!t);
  const asked = useApprovals({ ...of, status: "PENDING" }, 100, !!t).rows;
  const channel = useChannel(of, admin && !!t);
  const start = useStartConversation();
  const send = useSendMessage();
  const drop = useDeleteMessage();
  const cancel = useCancelExecution();
  const scope = useScope();
  const ids = useMessageId();
  const input = useRef<HTMLTextAreaElement>(null);
  const compose = useCompose(`assistant:${t?.id ?? "new"}`, undefined);
  const { text, setText, uploads } = compose;
  const [error, setError] = useState<string>();
  const [echo, setEcho] = useState<{ text: string; files: Attachment[] } | null>(null);

  const entries = useMemo(() => (t ? buildThread({ events: says.rows, messages: t.messages, calls: calls.rows, task: t, executions: t.executions, mains: NOBODY, whole: !!says.data && !says.hasNextPage }).filter((x) => x.kind !== "run") : []), [t, says.rows, says.data, says.hasNextPage, calls.rows]);

  const c = channel.data;
  const run = t && lastRun(t);
  const active = t?.executions.find((x) => ["QUEUED", "DISPATCHED", "RUNNING"].includes(x.status));
  const failed = run && !active && ["FAILED", "INTERRUPTED"].includes(run.status) ? run : undefined;
  const target = targets.data?.find((x) => (t ? x.machine_id === run?.machine_id && x.provider === run.provider : x.available && x.assistant));
  const off = !!targets.data && !target?.available;
  const unfit = off && !t && !!targets.data?.some((x) => x.available);
  const why = !admin ? tx("Only an admin can use the assistant.")
    : unfit ? tx("No connected AI tool can run the assistant. It needs one that asks you before each change.")
    : off ? tx("The assistant works on your machine, and its collector is not connected or may not run agents. Type amc in a terminal.")
    : c?.mechanism === "none" ? tr(c.reason)
    : null;
  const busy = start.isPending || send.isPending;

  const submit = (words: string) => {
    const w = words.trim();
    if (why || busy || !canSend(w, uploads) || (t && !c)) return;
    const files = uploads.list.flatMap((u) => (u.attachment ? [u.attachment] : []));
    const body = { text: w, attachment_ids: uploads.ids.length ? uploads.ids : undefined, scope: scope.body };
    setError(undefined);
    setEcho({ text: w, files });
    const done = { onError: (e: unknown) => { setError(errorText(e)); setEcho(null); if (e instanceof ApiError && e.code === "channel_changed") void channel.refetch(); } };
    // What was typed stays in the box until it has arrived.
    if (!t) start.mutate(body, { ...done, onSuccess: (n) => { setText(""); uploads.clear(); onStarted(n.id); } });
    else send.mutate({ task_id: t.id, message_id: ids.of(body), session_id: c?.session_id ?? undefined, ...body, mechanism: c?.mechanism === "none" ? undefined : c?.mechanism }, { ...done, onSuccess: () => { ids.done(); setText(""); uploads.clear(); setEcho(null); } });
  };

  const ideas = [
    ...(scope.focus?.kind === "task" ? [tx("How far is this task?")] : scope.focus?.kind === "session" ? [tx("What does this session do?")] : scope.focus?.kind === "agent" ? [tx("What does this agent do?")] : []),
    tx("What runs now, and what waits for me?"), tx("Which tasks failed, and why?"), tx("Create a task for me"),
  ];
  const files = [...new Map([...(t?.attachments ?? []), ...entries.flatMap((x) => (x.kind === "mine" ? (x.files ?? []) : []))].map((a) => [a.id, a])).values()];
  const makeTask = (words: string, picked: Attachment[]) => openTaskDraft({ title: titleOf(words), description: words, workspace_id: scope.body?.workspace_id, project_id: scope.body?.project_id, conversation_id: t?.id, files, picked: picked.map((a) => a.id) });
  const all = entries.flatMap((x) => (x.kind === "mine" && x.m?.status !== "CANCELLED" ? [ownWords(x.text)] : [])).filter(Boolean).join("\n\n");
  const extra = (x: Extract<Entry, { kind: "mine" | "agent" }>) => admin && <Tip content={tx("Make a task from this message")}><button type="button" aria-label={tx("Make a task from this message")} onClick={() => makeTask(ownWords(x.text), x.kind === "mine" ? (x.files ?? []) : [])} className="rounded p-0.5 text-ink-3 hover:text-ink [&_svg]:size-3.5"><ListPlus /></button></Tip>;

  return (
    <DropZone className="flex min-h-0 flex-1 flex-col" disabled={!admin || off} onFiles={uploads.add}>
      <ScrollBox compact className="bg-bg" mark={`${entries.length}:${entries.at(-1)?.key ?? ""}:${asked.length}:${!!echo}:${active?.status}`}>
        {!t && !echo ? (
          <div className="mx-auto flex min-h-full max-w-120 flex-col items-center justify-center gap-3 text-center text-ink-2">
            <Face className="size-12 [&_svg]:size-6" />
            <p>{tx("Ask about your tasks and agents, or say what to do: create a task, run it, stop it, write to its agent, change its status or the knowledge of a folder. It can also change workflows, agent roles and settings.")}</p>
            <p className="text-sm text-ink-3">{tx("It looks things up by itself. Before each change it asks you here. Of your files it sees only those that you attach.")}</p>
            {!why && <ul className="mt-1 flex flex-wrap justify-center gap-2">{ideas.map((x) => <li key={x}><Button className="h-auto rounded-2xl px-3 py-1.5 whitespace-normal" disabled={busy} onClick={() => { if (x === tx("Create a task for me")) { setText(`${tx("Create a task:")} `); input.current?.focus(); } else submit(x); }}>{x}</Button></li>)}</ul>}
          </div>
        ) : (
          <Thread entries={entries} more={says.hasNextPage} busy={says.isFetchingNextPage || drop.isPending} onMore={() => void says.fetchNextPage()} extra={extra} call={(x) => <Used c={x.call} />}
            onCancel={admin && t ? (m) => drop.mutate({ id: t.id, message_id: m.id }) : undefined}
            onEdit={admin && t ? (m) => { compose.take(ownWords(m.text), m.attachments); drop.mutate({ id: t.id, message_id: m.id }); input.current?.focus(); } : undefined}>
            {echo && <Bubble mine text={echo.text} files={echo.files} footer={<span className="text-xs text-ink-3">{tx("Sending")}</span>} />}
            {asked.map((a) => <li key={a.id}><Ask a={a} /></li>)}
            {active && !asked.length && <Working waits={active.status === "QUEUED"}>{active.status === "QUEUED" ? tx("Waiting for your machine") : tx("Working on it")}</Working>}
            {failed && <Unfinished><span className="font-medium text-err">{tx("The answer was not finished.")}</span> {tr(failed.status_reason) ?? failed.error}</Unfinished>}
          </Thread>
        )}
      </ScrollBox>
      <div className="shrink-0 border-t bg-surface p-2.5">
        <div className="mx-auto max-w-200 space-y-1.5">
          {why && <p role="note" className="px-1 text-sm text-ink-2">{why}</p>}
          {error && <p role="alert" className="px-1 text-sm text-err">{error}</p>}
          <MessageEditor
            inputRef={input} label={tx("Message to the assistant")} placeholder={tx("Ask, or say what to do")} value={text} onChange={setText} onSend={() => submit(text)} uploads={uploads} how={c?.attachments}
            disabled={!admin || off} blocked={!!why || (!!t && !c)} sending={busy} autoFocus={autoFocus}
            tools={<FileButton uploads={uploads} workspaceId={scope.body?.workspace_id} disabled={!admin || off} />}
            actions={active?.can_cancel && !active.cancel_requested_at && <Tip content={tx("Stop")}><Button size="icon" variant="ghost" aria-label={tx("Stop")} disabled={cancel.isPending} onClick={() => cancel.mutate(active.id)}><CircleStop /></Button></Tip>}
          />
          <div className="flex min-h-6 min-w-0 items-center gap-2 px-0.5">
            <ScopeChip scope={scope} />
            {active && c && c.mechanism !== "none" && <WayNote c={c} />}
            {t && admin && all && <Button variant="ghost" size="sm" className="ml-auto shrink-0" onClick={() => makeTask(all, files)}><ListPlus />{tx("Make a task from this")}</Button>}
          </div>
        </div>
      </div>
    </DropZone>
  );
}
