import { ArrowRight, ChevronRight, Plus, X } from "lucide-react";
import { useState, type ReactNode } from "react";
import { Link } from "react-router";
import type { Task, TaskDetail } from "@/api/types";
import { useIsAdmin, usePatchTask, useProjects } from "@/api/queries";
import { CopyText, KV } from "@/components/layout";
import { Md } from "@/components/markdown";
import { Status, StatusIcon, TaskProgress, Unknown } from "@/components/status";
import { Duration, RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/controls";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/cn";
import { priorityName } from "@/lib/format";
import { useStored } from "@/lib/hooks";
import { tr, tx } from "@/lib/i18n";
import { useNames, useTo } from "@/lib/nav";
import { isLive } from "@/lib/status";
import { useUi } from "@/stores/ui";
import { AttachmentChip } from "../chat/attachments";
import type { TabId } from "./place";
import { RevisionsButton } from "./revisions";

/** A part of the brief that can be folded. What a person folds stays folded, on every task. */
function Part({ id, title, count, action, closed, children }: { id: string; title: string; count?: ReactNode; action?: ReactNode; closed?: boolean; children: ReactNode }) {
  const [open, setOpen] = useStored(`amc.brief.${id}`, !closed);
  return (
    <section aria-label={title} className="border-b px-3 py-2.5 last:border-0">
      <div className="flex min-h-6 items-center gap-1.5">
        <h2 className="min-w-0"><button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="flex max-w-full items-center gap-1 text-sm font-semibold text-ink-2 hover:text-ink"><ChevronRight className={cn("size-3.5 shrink-0 transition-transform", open && "rotate-90")} aria-hidden /><span className="truncate">{title}</span>{count !== undefined && <span className="tnum font-normal text-ink-3">{count}</span>}</button></h2>
        {action && <span className="ml-auto flex shrink-0 items-center">{action}</span>}
      </div>
      {open && <div className="mt-1.5 min-w-0">{children}</div>}
    </section>
  );
}
/** A long text, low at first. */
function Fold({ text }: { text: string }) {
  const [all, setAll] = useState(false);
  const long = text.length > 480 || text.split("\n").length > 9;
  return (
    <div className="min-w-0">
      <div className={cn("relative [overflow-wrap:anywhere]", long && !all && "max-h-44 overflow-hidden after:absolute after:inset-x-0 after:bottom-0 after:h-10 after:bg-linear-to-t after:from-surface")}><Md text={text} /></div>
      {long && <Button variant="link" size="sm" aria-expanded={all} onClick={() => setAll(!all)}>{all ? tx("Show less") : tx("Show all")}</Button>}
    </div>
  );
}

export function TaskLine({ t, name, action }: { t: Task; name?: ReactNode; action?: ReactNode }) {
  const to = useTo();
  return <li className="flex min-h-7.5 min-w-0 items-center gap-2 rounded-md px-1 hover:bg-hover"><StatusIcon status={t.status} /><Link to={to(`/tasks/${t.id}`)} title={t.title} className="min-w-0 flex-1 truncate hover:underline">{name ?? t.title}</Link><span className="sr-only"><Status status={t.status} /></span><TaskProgress task={t} />{action}</li>;
}

/** What the task is about: what was asked, what counts as done, and what belongs to it. */
export function Brief({ t, onTab, onStage }: { t: TaskDetail; onTab: (tab: TabId) => void; onStage: (id: string) => void }) {
  const admin = useIsAdmin();
  const openCreate = useUi((s) => s.openCreateTask);
  const met = t.acceptance_criteria.filter((c) => c.done).length;
  return (
    <div className="h-full overflow-y-auto bg-surface">
      <Part id="request" title={tx("Request")} action={t.revision_count > 0 && <RevisionsButton t={t} />}>
        {t.description ? <Fold text={t.description} /> : <p className="text-sm text-ink-3">{t.origin === "created" ? tx("No description was written.") : tx("The original request was not captured.")}</p>}
      </Part>
      <Part id="criteria" title={tx("Acceptance criteria")} count={t.acceptance_criteria.length ? `${met}/${t.acceptance_criteria.length}` : undefined}><Criteria t={t} /></Part>
      {t.plan && <Part id="plan" title={tx("Plan")} action={<Button variant="ghost" size="iconSm" aria-label={tx("Open the plan")} onClick={() => onTab("plan")}><ArrowRight /></Button>}><Fold text={t.plan} /></Part>}
      {t.stages.length > 0 ? (
        <Part id="stages" title={tx("Stages")} count={`${t.stages.filter((s) => s.status === "COMPLETED").length}/${t.stages.length}`}>
          <ol>{t.stages.map((s) => <li key={s.id}><button type="button" onClick={() => onStage(s.id)} className="flex min-h-7.5 w-full items-center gap-2 rounded-md px-1 text-left hover:bg-hover"><StatusIcon status={s.status} /><span className="min-w-0 flex-1 truncate"><span className="tnum text-ink-3">{s.stage?.index}. </span>{tr(s.stage?.name)}</span><span className="text-xs text-ink-3"><Status status={s.status} /></span></button></li>)}</ol>
        </Part>
      ) : (t.children.length > 0 || admin) && (
        <Part id="children" title={tx("Child tasks")} count={t.children.length || undefined} action={admin && <Button variant="ghost" size="iconSm" aria-label={tx("Add child")} onClick={() => openCreate(t.id)}><Plus /></Button>}>
          {t.children.length ? <ul>{t.children.map((c) => <TaskLine key={c.id} t={c} />)}</ul> : <p className="text-sm text-ink-3">{tx("None.")}</p>}
        </Part>
      )}
      <Part id="files" title={tx("Files")} count={t.attachments.length || undefined} action={<Button variant="ghost" size="iconSm" aria-label={tx("Open the files")} onClick={() => onTab("files")}><ArrowRight /></Button>}>
        {t.attachments.length ? <ul className="flex flex-wrap gap-1.5">{t.attachments.slice(0, 6).map((a) => <li key={a.id} className="max-w-full"><AttachmentChip a={a} /></li>)}{t.attachments.length > 6 && <li><Button variant="link" size="sm" onClick={() => onTab("files")}>{tx("{0} more", t.attachments.length - 6)}</Button></li>}</ul> : <p className="text-sm text-ink-3">{tx("No files")}</p>}
      </Part>
      <Part id="details" title={tx("Details")} closed><Details t={t} /></Part>
    </div>
  );
}

function Details({ t }: { t: TaskDetail }) {
  const names = useNames();
  const to = useTo();
  const project = useProjects().data?.find((p) => p.id === t.project_id);
  const none = <span className="text-ink-3">{tx("None")}</span>;
  return (
    <KV className="text-sm" items={[
      [tx("Priority"), priorityName(t.priority)],
      [tx("Tags"), t.tags.length ? <span key="t" className="flex flex-wrap gap-1">{t.tags.map((x) => <Link key={x} to={to("/tasks", { view: "table", tag: x })} className="rounded-sm bg-hover px-1 text-xs hover:underline">{x}</Link>)}</span> : none],
      [tx("Workspace"), names.workspace(t.workspace_id)],
      [tx("Project"), t.project_id ? (project?.name ?? <Unknown key="p" why={tx("This project could not be found.")} />) : none],
      [tx("Repository"), names.repository(t.repository_id) ?? none],
      [tx("Provider"), names.provider(t.provider) ?? none],
      [tx("Created"), <RelTime key="c" at={t.created_at} />],
      [tx("Started"), <RelTime key="s" at={t.started_at} why={tx("Not started.")} />],
      [tx("Completed"), <RelTime key="d" at={t.completed_at} why={tx("Not completed.")} />],
      [tx("Duration"), t.started_at ? <Duration key="du" from={t.started_at} to={t.completed_at} running={isLive(t.status)} /> : <Unknown key="du" why={tx("Not started.")} />],
      [tx("Last activity"), <RelTime key="l" at={t.last_activity_at} />],
      ["ID", <CopyText key="i" text={t.id} short />],
    ]} />
  );
}

export function Criteria({ t }: { t: TaskDetail }) {
  const admin = useIsAdmin();
  const patch = usePatchTask();
  const [text, setText] = useState("");
  const list = t.acceptance_criteria;
  const save = (acceptance_criteria: typeof list, done?: () => void) => patch.mutate({ id: t.id, body: { acceptance_criteria } }, { onSuccess: done });
  return (
    <>
      {list.length > 0 && (
        <ul className="mb-2 space-y-1">
          {list.map((c, i) => (
            <li key={`${i}-${c.text}`} className="group flex items-start gap-2">
              <label className="flex min-w-0 flex-1 items-start gap-2"><Checkbox className="mt-0.5" checked={c.done} disabled={!admin || patch.isPending} onCheckedChange={(v) => save(list.map((x, j) => (j === i ? { ...x, done: v === true } : x)))} /><span className={cn("[overflow-wrap:anywhere]", c.done && "text-ink-3")}>{c.text}</span></label>
              {admin && <Button variant="ghost" size="iconSm" className="-my-0.5 opacity-0 group-hover:opacity-100 focus-visible:opacity-100" aria-label={tx("Remove: {0}", c.text)} disabled={patch.isPending} onClick={() => save(list.filter((_, j) => j !== i))}><X /></Button>}
            </li>
          ))}
        </ul>
      )}
      {admin ? (
        <form className="flex gap-1.5" onSubmit={(e) => { e.preventDefault(); if (text.trim()) save([...list, { text: text.trim(), done: false }], () => setText("")); }}>
          <Input aria-label={tx("New criterion")} placeholder={tx("Add a criterion that can be checked")} value={text} onChange={(e) => setText(e.target.value)} />{text.trim() && <Button type="submit" disabled={patch.isPending}><Plus />{tx("Add")}</Button>}
        </form>
      ) : !list.length && <p className="text-sm text-ink-3">{tx("None defined.")}</p>}
    </>
  );
}
