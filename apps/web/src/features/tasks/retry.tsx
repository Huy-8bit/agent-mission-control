import { Hourglass, Play, TriangleAlert } from "lucide-react";
import type { Execution, TaskDetail } from "@/api/types";
import { errorText, useExecutionTargets, useIsAdmin, useSendMessage } from "@/api/queries";
import { Banner } from "@/components/layout";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/overlay";
import { tr, tx } from "@/lib/i18n";
import { plainError } from "@/lib/plain";
import { useMessageId } from "../chat/message-box";
import { RunButton, StopButton } from "./actions";
import { conversationOf } from "./composer";

const STOPPED = ["FAILED", "INTERRUPTED", "CANCELLED"];

/** The last run, if it did not reach its end and nobody has settled the task since. */
export function stoppedRun(t: TaskDetail): Execution | undefined {
  if (t.active_execution_id || !STOPPED.includes(t.status)) return undefined;
  const last = t.executions.reduce<Execution | undefined>((a, b) => (a && a.attempt > b.attempt ? a : b), undefined);
  return last && STOPPED.includes(last.status) ? last : undefined;
}

/** Says why a task stands still and offers the way on. */
export function RetryBanner({ task: t }: { task: TaskDetail }) {
  const admin = useIsAdmin();
  const targets = useExecutionTargets(admin).data;
  const send = useSendMessage();
  const ids = useMessageId();
  if (!admin) return null;

  const targetOf = (machine: string, provider: string) => targets?.find((x) => x.machine_id === machine && x.provider === provider);
  const problem = (machine: string, provider: string) => {
    if (!targets) return null;
    const x = targetOf(machine, provider);
    return !x ? tx("The machine or provider of this task is not connected.") : x.available ? null : (tr(x.reason) ?? tx("The target cannot run tasks now."));
  };

  const active = t.executions.find((x) => x.id === t.active_execution_id);
  if (active) {
    const why = active.status === "QUEUED" ? problem(active.machine_id, active.provider) : null;
    if (!why) return null;
    return <Banner tone="warn" icon={<Hourglass />} action={<StopButton execution={active} size="sm" />}>{tx("Attempt {0} waits.", active.attempt)} {why.replace(/[.!?]?$/, ".")} {tx("It starts by itself when the collector runs again: type amc in a terminal.")}</Banner>;
  }

  const last = stoppedRun(t);
  if (!last) return null;
  const session = conversationOf(t);
  const why = !session ? tx("The agent had not begun a conversation, so there is nothing to continue.") : session.can_resume ? null : (problem(session.machine.id, session.provider) ?? tx("This conversation cannot be continued now."));
  const off = !!why || send.isPending;
  const text = last.status === "FAILED" ? tx("Attempt {0} failed.", last.attempt) : last.status === "CANCELLED" ? tx("Attempt {0} was stopped.", last.attempt) : tx("Attempt {0} was interrupted.", last.attempt);
  const detail = last.status === "CANCELLED" ? tr(last.status_reason) : `${plainError(last.status_reason ?? last.error)}.`;
  return (
    <Banner tone="warn" icon={<TriangleAlert className="text-warn" />} action={
      <span className="flex flex-wrap items-center gap-2">
        <RunButton task={t} label={tx("Start over")} />
        <Tip content={why ?? tx("The same conversation goes on, so the agent knows what it has done.")}>
          <Button size="sm" variant="primary" aria-disabled={off} onClick={() => !off && session && send.mutate({ task_id: t.id, message_id: ids.of(last.id), session_id: session.id, text: tx("Continue from where you stopped. The last run ended early, so check what is done before you repeat it.") })}><Play />{tx("Continue")}</Button>
        </Tip>
      </span>}>
      {text}{detail && <span className="text-ink-2"> {detail}</span>}{send.error && <span role="alert" className="text-err"> {errorText(send.error)}</span>}
    </Banner>
  );
}
