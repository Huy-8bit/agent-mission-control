import { useQueryClient } from "@tanstack/react-query";
import { Archive, ArrowLeft, ArrowRight, CircleCheck, ExternalLink, Lightbulb, SquareTerminal, Undo2 } from "lucide-react";
import { useEffect, useRef, type ReactNode } from "react";
import { Link } from "react-router";
import type { InboxItem, TaskDetail } from "@/api/types";
import { useApprovals, useIsAdmin, useSetTaskStatus, useTask } from "@/api/queries";
import { TextBlock } from "@/components/layout";
import { RichText } from "@/components/markdown";
import { Problem } from "@/components/problem";
import { ErrorState, RowSkeleton } from "@/components/states";
import { SimulatedBadge, StatusIcon } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { tr, tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { statusMeta, TONE_TEXT } from "@/lib/status";
import { ApprovalCard } from "../panels/approvals";
import { Place } from "../shell/place";
import { RunButton, StatusMenu } from "../tasks/actions";
import { RetryBanner, stoppedRun } from "../tasks/retry";
import { headline, KINDS } from "./kinds";
import { Reply } from "./reply";

type Props = { i: InboxItem; aside: boolean; settled: boolean; onDone: () => void; onAside: (i: InboxItem) => void; onBack: () => void };

/** One item in full, with only the actions that work for it. */
export function InboxDetail(p: Props) {
  const { i, aside, settled } = p;
  const to = useTo();
  const admin = useIsAdmin();
  const task = useTask(i.task_id ?? undefined);
  const k = KINDS[i.kind];
  return (
    <article aria-label={headline(i)} tabIndex={-1} data-inbox-detail className="flex h-full min-h-0 flex-col outline-none">
      <header className="shrink-0 border-b bg-surface px-5 py-3">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
          <Button variant="ghost" size="iconSm" className="-ml-1 lg:hidden" aria-label={tx("Back to the list")} onClick={p.onBack}><ArrowLeft /></Button>
          <span className={cn("inline-flex items-center gap-1.5 font-medium", TONE_TEXT[k.tone])}><k.icon className="size-4" strokeWidth={1.75} aria-hidden />{k.label}</span>
          <ItemState i={i} settled={settled} aside={aside} />
          <RelTime at={i.at} className="tnum text-ink-3" />
          <span className="ml-auto flex items-center gap-1.5">
            {i.session_id && <Button asChild variant="ghost" size="sm"><Link to={to(`/sessions/${i.session_id}`)}><SquareTerminal />{tx("Open session")}</Link></Button>}
            {i.task_id && <Button asChild variant="ghost" size="sm"><Link to={to(`/tasks/${i.task_id}`)}><ExternalLink />{tx("Open task")}</Link></Button>}
            {admin && i.can_dismiss && !settled && (
              <Tip content={aside ? tx("It waits in the list again.") : i.kind === "result" ? tx("Takes it off the list. The task stays as it is.") : tx("Nothing is deleted. If it happens again, it comes back.")}>
                <Button size="sm" onClick={() => p.onAside(i)}>{aside ? <Undo2 /> : i.kind === "result" ? <CircleCheck /> : <Archive />}{aside ? tx("Bring back") : i.kind === "result" ? tx("Seen") : tx("Put aside")}<kbd className="font-mono text-2xs text-ink-3">e</kbd></Button>
              </Tip>
            )}
          </span>
        </div>
        <h2 className="mt-2 flex items-center gap-2 text-lg font-semibold tracking-[-0.01em] [overflow-wrap:anywhere]">{headline(i)}{task.data?.simulated && <SimulatedBadge />}</h2>
        {(i.workspace_id || i.agent_name) && <p className="mt-0.5 flex min-w-0 items-center gap-1.5 text-xs text-ink-3">{i.workspace_id && <Place of={task.data ?? { workspace_id: i.workspace_id }} />}{i.agent_name && <span className="min-w-0 [overflow-wrap:anywhere]">· {tx("Agent {0}", i.agent_name)}</span>}</p>}
        {!settled && !aside && <p className="mt-2 flex items-start gap-2 rounded-md bg-hover px-3 py-2 text-sm"><Lightbulb className="mt-0.5 size-4 shrink-0 text-ink-3" aria-hidden /><span><span className="font-semibold">{tx("What to do:")}</span> {whatToDo(i)}</span></p>}
      </header>
      {settled && <p role="status" className="flex shrink-0 flex-wrap items-center gap-2 border-b bg-hover px-5 py-1.5 text-sm text-ink-2"><CircleCheck className="size-3.5 text-ok" aria-hidden />{tx("This is settled. Nothing waits here any more.")}<Button size="sm" className="ml-auto" onClick={p.onDone}>{tx("Next")}<ArrowRight /></Button></p>}
      <Body {...p} task={task} />
    </article>
  );
}

/** One plain sentence about the next step, so that nobody has to guess what the page wants. */
function whatToDo(i: InboxItem): string {
  switch (i.kind) {
    case "approval": return i.state === "OUTSIDE" ? tx("Allow or refuse it in the window where the agent runs.") : tx("Read the request below, then allow or refuse it.");
    case "question": return i.state === "OUTSIDE" ? tx("Answer in the window where the agent runs.") : tx("Read the question below and write your answer.");
    case "review": return tx("Read the result below, then approve it or say what to change.");
    case "result": return tx("Read the result below if you like. Nothing else is needed.");
    case "failed": case "interrupted": return tx("Read what went wrong, then try again or give new instructions.");
    case "blocked": return tx("Remove the cause, then set the task to Ready.");
    case "message_failed": return tx("Send the message again.");
    case "file_failed": return tx("Send the file again in another form, or write what matters from it.");
    case "machine_offline": return tx("Wake the machine up and start the collector there.");
    case "provider_problem": return tx("Sign in to the AI tool on that machine.");
  }
}

/** Kinds whose label says the state already do not repeat it. */
function ItemState({ i, settled, aside }: { i: InboxItem; settled: boolean; aside: boolean }) {
  const text = settled ? tx("Settled") : aside ? tx("Aside") : i.state === "OUTSIDE" ? tx("Answer it in its own window") : null;
  return text && <span className="rounded-sm border px-1.5 text-xs text-ink-2">{text}</span>;
}

/** On a wide panel the answer stands beside what is read, otherwise below it. */
const Scroll = ({ children, footer }: { children: ReactNode; footer?: ReactNode }) => (
  <div className="@container min-h-0 flex-1">
    <div className={cn("flex h-full min-h-0 flex-col", footer && "@min-[1200px]:flex-row")}>
      <div className="min-h-0 min-w-0 flex-1 overflow-y-auto px-5 py-4 [--md-width:100ch]"><div className="max-w-[110ch] space-y-4">{children}</div></div>
      {footer && <footer className="max-h-[60%] shrink-0 overflow-y-auto border-t bg-surface px-5 py-3 @min-[1200px]:max-h-none @min-[1200px]:w-[min(44%,720px)] @min-[1200px]:border-t-0 @min-[1200px]:border-l"><div className="space-y-2.5">{footer}</div></footer>}
    </div>
  </div>
);
const Note = ({ children, action }: { children: ReactNode; action?: ReactNode }) => (
  <div role="note" className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-md border border-line-strong bg-surface px-3 py-2 text-sm text-ink-2"><span className="min-w-0 flex-1 basis-80">{children}</span>{action}</div>
);

function Body(p: Props & { task: ReturnType<typeof useTask> }) {
  const { i, settled } = p;
  const to = useTo();
  if (i.kind === "approval") return <ApprovalBody {...p} />;
  if (i.kind === "machine_offline") return (
    <Scroll>
      <p>{tx("Mission Control hears nothing from this machine. Agents on it may still work, but their steps arrive only after it is connected again.")}</p>
      <Note action={<Button asChild size="sm"><Link to={to("/settings/machines")}>{tx("Open machines")}</Link></Button>}>{tx("Wake the machine up and start the collector there: type amc in a terminal. This item then goes away by itself.")}</Note>
    </Scroll>
  );
  if (i.kind === "provider_problem") return (
    <Scroll>
      <p>{tr(i.detail)}</p>
      <Note action={<Button asChild size="sm"><Link to={to("/integrations")}>{tx("Open integrations")}</Link></Button>}>{tx("Sign in with the provider's own program on that machine. Mission Control never asks for that login.")}</Note>
    </Scroll>
  );
  if (i.kind === "question" && i.state === "OUTSIDE") return (
    <Scroll>
      {i.detail && <TextBlock text={i.detail} />}
      <Note>{tx("This session runs in its own window, and only there can the question be answered. Mission Control sees it, but it cannot pass an answer on.")}</Note>
    </Scroll>
  );
  if (!i.task_id) return <Scroll>{i.detail && <TextBlock text={tr(i.detail)} />}</Scroll>;
  if (!p.task.data) return p.task.error ? <ErrorState error={p.task.error} retry={() => void p.task.refetch()} /> : <RowSkeleton rows={5} />;
  const t = p.task.data;
  const reply = (label: string, extra?: { initial?: string; agent_id?: string; placeholder?: string }) => !settled && i.task_id && (
    <Reply key={i.key} id={i.key} scope={{ task_id: i.task_id, agent_id: extra?.agent_id }} workspace_id={i.workspace_id} initial={extra?.initial} label={label} placeholder={extra?.placeholder} onSent={p.onDone} />
  );
  if (i.kind === "message_failed") {
    const m = t.messages.find((x) => x.id === i.message_id);
    return (
      <Scroll footer={reply(tx("Message to the agent"), { initial: m?.text ?? i.title, agent_id: i.agent_id ?? undefined })}>
        <Problem text={i.detail} />
        <TextBlock text={m?.text ?? i.title} />
        {!settled && <p className="text-sm text-ink-3">{tx("The message is in the box below. Change it if you like and send it again.")}</p>}
      </Scroll>
    );
  }
  if (i.kind === "file_failed") return (
    <Scroll footer={reply(tx("Message to the agent"), { placeholder: tx("Attach the file in another form, or write what matters from it") })}>
      <p><span className="font-medium [overflow-wrap:anywhere]">{i.title}</span></p>
      <Problem text={i.detail} />
    </Scroll>
  );
  if (i.kind === "blocked") return <Blocked i={i} t={t} settled={settled} />;
  if (i.kind === "failed" || i.kind === "interrupted") return (
    <>
      {!settled && <RetryBanner task={t} />}
      <Scroll footer={reply(tx("Message to the agent"), { placeholder: tx("Say what it should do differently") })}>
        <Problem text={t.error ?? i.detail} />
        {t.result && <RichText text={t.result} />}
        {!settled && !stoppedRun(t) && <RunButton task={t} />}
      </Scroll>
    </>
  );
  const question = i.kind === "question";
  return (
    <Scroll footer={<>{(question || i.kind === "review") && !settled && <ApproveResult t={t} question={question} onDone={p.onDone} />}{reply(question ? tx("Your answer") : tx("Message to the agent"), { placeholder: question ? tx("Write your answer") : i.kind === "review" ? tx("Not good yet? Write what should change") : tx("Ask something, or give the next piece of work") })}</>}>
      {t.result ?? i.detail ? <RichText text={t.result ?? tr(i.detail) ?? ""} /> : <p className="text-ink-3">{tx("The run left no written result. Open the task to see its steps and changes.")}</p>}
    </Scroll>
  );
}

function ApproveResult({ t, question, onDone }: { t: TaskDetail; question: boolean; onDone: () => void }) {
  const set = useSetTaskStatus();
  const admin = useIsAdmin();
  if (!admin || t.status !== "WAITING_FOR_USER" || t.active_execution_id || !t.allowed_transitions.includes("COMPLETED")) return null;
  const more = t.stage && t.stage.index < t.stage.total;
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
      <Button variant={question ? "default" : "primary"} disabled={set.isPending} onClick={() => set.mutate({ id: t.id, status: "COMPLETED" }, { onSuccess: onDone })}><CircleCheck />{more ? tx("Approve, next stage") : question ? tx("No answer needed, it is done") : tx("Approve the result")}</Button>
      <span className="text-sm text-ink-3">{more ? tx("The next stage then begins with this result.") : tx("The task is then completed.")}</span>
    </div>
  );
}

function Blocked({ i, t, settled }: { i: InboxItem; t: TaskDetail; settled: boolean }) {
  const to = useTo();
  const open = t.depends_on.filter((d) => d.status !== "COMPLETED");
  return (
    <Scroll footer={!settled && <div className="flex flex-wrap items-center gap-3"><StatusMenu task={t} /><span className="text-sm text-ink-3">{tx("When the cause is gone, set the task to Ready.")}</span></div>}>
      <p>{tr(i.detail ?? t.status_reason) ?? tx("Nobody said what blocks this task.")}</p>
      {open.length > 0 && (
        <div>
          <h3 className="mb-1 text-sm font-semibold">{tx("It waits for these tasks")}</h3>
          <ul className="divide-y rounded-md border bg-surface">{open.map((d) => <li key={d.id}><Link to={to(`/tasks/${d.id}`)} className="flex items-center gap-2 px-3 py-2 hover:bg-hover"><StatusIcon status={d.status} /><span className="min-w-0 flex-1 [overflow-wrap:anywhere]">{d.title}</span><span className="text-sm text-ink-3">{statusMeta(d.status).label}</span></Link></li>)}</ul>
        </div>
      )}
    </Scroll>
  );
}

function ApprovalBody({ i, onDone }: Props) {
  const qc = useQueryClient();
  const q = useApprovals({ session_id: i.session_id ?? undefined }, 100, !!i.session_id);
  const a = q.rows.find((x) => x.id === i.approval_id);
  const before = useRef(a?.status);
  const done = useRef(onDone);
  done.current = onDone;
  useEffect(() => {
    const was = before.current;
    before.current = a?.status;
    if (was !== "PENDING" || !a || a.status === "PENDING") return;
    void qc.invalidateQueries({ queryKey: ["inbox"] });
    // Answered here: go on. What was settled elsewhere stays, so that the person can see it.
    if (a.status === "APPROVED" || a.status === "REJECTED") done.current();
  }, [a, qc]);
  if (!q.data) return q.error ? <ErrorState error={q.error} retry={() => void q.refetch()} /> : <RowSkeleton rows={5} />;
  if (!a) return <Scroll>{i.detail && <TextBlock mono text={i.detail} />}<p className="text-ink-3">{tx("The request itself is no longer stored.")}</p></Scroll>;
  return (
    <Scroll>
      {i.state === "OUTSIDE" && a.status === "PENDING" && <Note>{tx("This session runs in its own window, and only there can you allow or refuse this. Mission Control sees the request, but it cannot pass an answer on.")}</Note>}
      <ApprovalCard a={a} hideTask />
    </Scroll>
  );
}
