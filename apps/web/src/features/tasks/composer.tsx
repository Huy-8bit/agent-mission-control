import type { Execution, Session, TaskDetail, TaskMessage } from "@/api/types";
import { useDeleteMessage, useTask } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { tx } from "@/lib/i18n";
import { MessageState } from "../chat/message";
import { MessageBox, useCompose } from "../chat/message-box";
import { ownWords } from "../chat/text";

/** The conversation that a message to this task continues: that of the last run, else the newest one. */
export function conversationOf(t: Pick<TaskDetail, "executions" | "sessions">): Session | undefined {
  const byRun = [...t.executions].sort((a, b) => b.attempt - a.attempt).map((x) => t.sessions.find((s) => s.id === x.session_id)).find(Boolean);
  return byRun ?? [...t.sessions].sort((a, b) => b.last_activity_at.localeCompare(a.last_activity_at))[0];
}

/** The box to write in below a view that is not the conversation, with the messages that are still on their way. */
export function Composer({ taskId, session, active, messages }: { taskId: string | undefined; session: Session | undefined; active?: Execution; messages: TaskMessage[] }) {
  const compose = useCompose(taskId ? `task:${taskId}` : `session:${session?.id}`, useTask(taskId).data?.workspace_id ?? session?.workspace.id);
  const drop = useDeleteMessage();
  const waiting = messages.filter((m) => m.status === "QUEUED" || m.status === "FAILED");
  return (
    <>
      {waiting.length > 0 && (
        <ul aria-label={tx("Messages that were not sent yet")} className="shrink-0 space-y-1 border-t bg-surface px-4 py-2">
          {waiting.map((m) => <li key={m.id} className="mx-auto flex max-w-280 flex-wrap items-center gap-x-2 text-sm"><span className="min-w-0 flex-1 [overflow-wrap:anywhere] whitespace-pre-wrap">{ownWords(m.text)}</span><MessageState m={m} />{taskId && <Button variant="ghost" size="sm" disabled={drop.isPending} onClick={() => drop.mutate({ id: taskId, message_id: m.id })}>{tx("Take back")}</Button>}</li>)}
        </ul>
      )}
      <MessageBox taskId={taskId} sessionId={session?.id} active={active} compose={compose} />
    </>
  );
}
