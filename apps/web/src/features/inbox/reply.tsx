import { useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { toast } from "sonner";
import { ApiError } from "@/api/client";
import { errorText, useChannel, useIsAdmin, useSendMessage, type ScopeIds } from "@/api/queries";
import { tr, tx } from "@/lib/i18n";
import { DropZone } from "../chat/attachments";
import { MessageEditor } from "../chat/editor";
import { WayNote } from "../chat/message";
import { useUploads } from "../chat/uploads";

/** What was typed stays when the person looks at another item meanwhile. */
const drafts = new Map<string, string>();

/** Writes to the agent of a task, and says before how the message will travel. */
export function Reply({ id, scope, workspace_id, initial = "", label, placeholder, onSent }: {
  id: string; scope: ScopeIds & { task_id: string }; workspace_id: string | null; initial?: string; label: string; placeholder?: string; onSent: () => void;
}) {
  const admin = useIsAdmin();
  const qc = useQueryClient();
  const channel = useChannel(scope, admin);
  const send = useSendMessage();
  const uploads = useUploads(workspace_id ?? undefined);
  const [text, setText] = useState(() => drafts.get(id) ?? initial);
  const [problem, setProblem] = useState<string>();
  // The same message keeps its id, so sending again after a lost answer cannot send it twice.
  const last = useRef({ id: "", content: "" });
  if (!admin) return <p className="text-sm text-ink-3">{tx("Only an admin can answer")}</p>;
  const c = channel.data;
  if (!c) return channel.error ? <p role="alert" className="text-sm text-err">{errorText(channel.error)}</p> : <p role="status" className="text-sm text-ink-3">{tx("Checking how to reach the agent")}</p>;
  if (c.mechanism === "none") return <p role="note" className="text-sm text-ink-2">{tx("You cannot write to the agent from here.")} {tr(c.reason)}</p>;
  const mechanism = c.mechanism;
  const type = (v: string) => { setText(v); drafts.set(id, v); };
  const submit = () => {
    const content = JSON.stringify([text.trim(), uploads.ids]);
    if (last.current.content !== content) last.current = { id: crypto.randomUUID(), content };
    setProblem(undefined);
    send.mutate({ task_id: c.task_id ?? scope.task_id, message_id: last.current.id, text: text.trim(), session_id: c.session_id ?? undefined, agent_id: c.agent_id ?? undefined, attachment_ids: uploads.ids.length ? uploads.ids : undefined, mechanism }, {
      onSuccess: () => {
        drafts.delete(id);
        setText("");
        uploads.clear();
        toast.success(c.starts_run ? tx("Sent. A new run begins") : tx("Sent to the agent"));
        onSent();
      },
      onError: (e) => {
        const moved = e instanceof ApiError && e.code === "channel_changed";
        setProblem(moved ? tx("The agent changed its state meanwhile, so nothing was sent. Look at how the message goes now, then send again.") : errorText(e));
        if (moved) void qc.invalidateQueries({ queryKey: ["channel"] });
      },
    });
  };
  return (
    <DropZone onFiles={uploads.add} className="space-y-1.5">
      {problem && <p role="alert" className="text-sm text-err">{problem}</p>}
      <MessageEditor value={text} onChange={type} onSend={submit} uploads={uploads} how={c.attachments} label={label} placeholder={placeholder} sending={send.isPending} sendLabel={c.starts_run ? tx("Start a new run") : tx("Send")}
        className="bg-surface" actions={<WayNote c={c} className="max-w-72" />} />
    </DropZone>
  );
}
