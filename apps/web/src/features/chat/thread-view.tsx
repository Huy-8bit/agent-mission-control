import { ArrowDown, Check, ChevronRight, Copy, LoaderCircle, Pencil, TriangleAlert, Undo2 } from "lucide-react";
import { memo, useEffect, useRef, useState, type ReactNode } from "react";
import type { ActivityItem, TaskMessage } from "@/api/types";
import { useCopy } from "@/components/layout";
import { StatusIcon } from "@/components/status";
import { Duration, RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { tr, tx } from "@/lib/i18n";
import { statusMeta } from "@/lib/status";
import { ActivityRow, activityTitle } from "../activity/activity-list";
import { Bubble, MessageState } from "./message";
import { ownWords } from "./text";
import type { Entry } from "./thread";

/** Keeps the end in view while the person is there. Somebody who reads further up is not moved. */
export function ScrollBox({ mark, children, className, compact }: { /** Changes when something new is shown. */ mark: string; children: ReactNode; className?: string; compact?: boolean }) {
  const box = useRef<HTMLDivElement>(null);
  const stick = useRef(true);
  const [fresh, setFresh] = useState(false);
  const seen = useRef(mark);
  useEffect(() => {
    if (stick.current) box.current?.scrollTo({ top: box.current.scrollHeight });
    else if (seen.current !== mark) setFresh(true);
    seen.current = mark;
  }, [mark]);
  const toEnd = () => { stick.current = true; setFresh(false); box.current?.scrollTo({ top: box.current.scrollHeight, behavior: "smooth" }); };
  return (
    <div className={cn("relative flex min-h-0 flex-1 flex-col", className)}>
      <div ref={box} data-testid="thread" tabIndex={0} role="region" aria-label={tx("Messages")} className={cn("min-h-0 flex-1 overflow-y-auto outline-offset-[-2px]", compact ? "px-3 py-3" : "px-4 py-5")}
        onScroll={(e) => { const el = e.currentTarget; stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80; if (stick.current) setFresh(false); }}>
        {children}
      </div>
      {fresh && <Button size="md" className="absolute bottom-3 left-1/2 -translate-x-1/2 rounded-full! shadow-pop" onClick={toEnd}><ArrowDown />{tx("New messages")}</Button>}
    </div>
  );
}

export function CopyIcon({ text }: { text: string }) {
  const { done, copy } = useCopy();
  return <Tip content={done ? tx("Copied") : tx("Copy")}><button type="button" aria-label={tx("Copy")} onClick={() => copy(text)} className="rounded p-0.5 text-ink-3 hover:text-ink [&_svg]:size-3.5">{done ? <Check className="text-ok" /> : <Copy />}</button></Tip>;
}

/** What the agent did between two messages: one line, with everything behind it. */
const Steps = memo(function Steps({ items }: { items: ActivityItem[] }) {
  const [open, setOpen] = useState(false);
  const running = items.find((x) => x.status === "RUNNING");
  const failed = items.reduce((n, x) => n + x.failed, 0);
  const kinds = [...items.filter((x) => x.kind !== "said").reduce((m, x) => { const old = m.get(x.kind); return m.set(x.kind, old ? { ...old, count: old.count + x.count, status: "COMPLETED" } : { ...x, status: "COMPLETED" }); }, new Map<string, ActivityItem>()).values()];
  const [first] = items, last = items.at(-1);
  return (
    <li className="text-sm">
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="flex w-full min-w-0 items-center gap-1.5 rounded-md py-0.5 text-left text-ink-3 hover:text-ink">
        <ChevronRight className={cn("size-3.5 shrink-0 transition-transform", open && "rotate-90")} aria-hidden />
        {running && <LoaderCircle className="size-3.5 shrink-0 animate-spin text-run motion-reduce:animate-none" aria-hidden />}
        <span className="min-w-0 [overflow-wrap:anywhere]">{running ? <span className="text-ink-2">{activityTitle(running)}{running.names[0] && <span className="mono"> {running.names[0]}</span>}</span> : kinds.length ? kinds.slice(0, 3).map(activityTitle).join(" · ") + (kinds.length > 3 ? " …" : "") : tx("Notes of a sub-agent")}</span>
        {failed > 0 && <span className="shrink-0 text-xs text-err">{tx("{0} failed", failed)}</span>}
        {!running && first && last?.until && last.until > first.at && <span className="ml-auto shrink-0 text-xs"><Duration from={first.at} to={last.until} /></span>}
      </button>
      {open && <ol className="mt-1 divide-y rounded-lg border bg-surface">{items.map((a) => <ActivityRow key={a.id} a={a} compact />)}</ol>}
    </li>
  );
});

function RunLine({ x, end }: Pick<Extract<Entry, { kind: "run" }>, "x" | "end">) {
  const bad = end && x.status !== "COMPLETED";
  return (
    <li className="flex flex-col items-center gap-1 text-xs text-ink-3">
      <span className="flex w-full items-center gap-2.5 before:h-px before:flex-1 before:bg-line after:h-px after:flex-1 after:bg-line">
        <span className="flex items-center gap-1.5">{end && <StatusIcon status={x.status} className="size-3" />}{end ? tx("Run {0}: {1}", x.attempt, statusMeta(x.status).label) : tx("Run {0} started", x.attempt)}<RelTime at={end ? x.ended_at : x.started_at} className="tnum" /></span>
      </span>
      {bad && (x.status_reason || x.error) && <span className="max-w-200 text-center [overflow-wrap:anywhere] text-ink-2">{tr(x.status_reason) ?? x.error}</span>}
    </li>
  );
}

export type ThreadActions = {
  /** Takes back a message that waits. */
  onCancel?: (m: TaskMessage) => void;
  /** Puts a message that failed back into the box. */
  onEdit?: (m: TaskMessage) => void;
  /** More for one message, such as "Make a task from this". */
  extra?: (x: Extract<Entry, { kind: "mine" | "agent" }>) => ReactNode;
  /** The assistant shows single tools, not summed up steps. */
  call?: (x: Extract<Entry, { kind: "call" }>) => ReactNode;
};

const Row = memo(function Row({ x, next, busy, onCancel, onEdit, extra, call }: { x: Entry; next?: Entry; busy?: boolean } & ThreadActions) {
  switch (x.kind) {
    case "steps": return <Steps items={x.items} />;
    case "run": return <RunLine x={x.x} end={x.end} />;
    case "call": return <>{call?.(x)}</>;
    case "agent": return (
      <Bubble mine={false} text={x.text} footer={next?.kind !== "agent" && <span className="flex items-center gap-1.5 text-xs text-ink-3"><RelTime at={x.at} className="tnum" /><CopyIcon text={x.text} />{extra?.(x)}</span>} />
    );
    case "mine": {
      if (x.m?.status === "CANCELLED") return <li className="flex min-w-0 items-center justify-end gap-1.5 text-xs text-ink-3"><StatusIcon status="CANCELLED" className="size-3" />{tx("Not sent, taken back:")} <s className="min-w-0 [overflow-wrap:anywhere]">{ownWords(x.text)}</s></li>;
      return (
        <Bubble mine text={x.text} files={x.files} deliveries={x.deliveries} footer={
          <span className="flex flex-wrap items-center justify-end gap-x-1.5 gap-y-0.5 text-xs text-ink-3">
            {x.m ? <MessageState m={x.m} /> : x.at && <RelTime at={x.at} className="tnum" />}
            {x.m?.status === "QUEUED" && onCancel && <Button variant="ghost" size="sm" disabled={busy} onClick={() => x.m && onCancel(x.m)}><Undo2 />{tx("Take back")}</Button>}
            {x.m?.status === "FAILED" && onEdit && <Button variant="ghost" size="sm" disabled={busy} onClick={() => x.m && onEdit(x.m)}><Pencil />{tx("Edit and send again")}</Button>}
            {extra?.(x)}
          </span>} />
      );
    }
  }
});

export function Thread({ entries, busy, children, more, onMore, ...actions }: { entries: Entry[]; busy?: boolean; /** What stands at the end: questions of the agent, what it does now. */ children?: ReactNode; more?: boolean; onMore?: () => void } & ThreadActions) {
  return (
    <div className="mx-auto max-w-280">
      {more && <p className="pb-4 text-center"><Button size="sm" disabled={busy} onClick={onMore}>{tx("Load earlier messages")}</Button></p>}
      <ol aria-label={tx("Conversation")} aria-live="polite" aria-relevant="additions" className="space-y-4">
        {entries.map((x, i) => <Row key={x.key} x={x} next={entries[i + 1]} busy={busy} {...actions} />)}
        {children}
      </ol>
    </div>
  );
}

/** What happens at this moment, as the last line of a conversation. */
export function Working({ children, waits }: { children: ReactNode; waits?: boolean }) {
  return <li role="status" className="flex items-center gap-2 text-sm text-ink-2">{waits ? <StatusIcon status="QUEUED" /> : <LoaderCircle className="size-3.5 animate-spin text-run motion-reduce:animate-none" aria-hidden />}<span className="min-w-0 [overflow-wrap:anywhere]">{children}</span></li>;
}
export const Unfinished = ({ children }: { children: ReactNode }) => <li role="alert" className="flex items-start gap-2 rounded-lg border border-line-strong bg-surface px-3 py-2 text-sm"><TriangleAlert className="mt-0.5 size-4 shrink-0 text-err" aria-hidden /><span className="min-w-0 [overflow-wrap:anywhere]">{children}</span></li>;
