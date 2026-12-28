import { Link } from "react-router";
import type { Task } from "@/api/types";
import { useInbox, useIsAdmin, useTasks, useTaskViews } from "@/api/queries";
import { Body, Page, PageHeader } from "@/components/layout";
import { ErrorState, RowSkeleton } from "@/components/states";
import { isMachineProblem, needsYou } from "@/features/inbox/kinds";
import { needsOf } from "@/features/inbox/needs";
import { AskBox } from "@/features/overview/ask";
import { Block, Counters, DoneRow, HowItWorks, MachineTrouble, NeedCard, OpenSessions, useWorkspaceOf } from "@/features/overview/blocks";
import { RunningCards } from "@/features/overview/running";
import { PlanLine } from "@/features/usage/plan-usage";
import { formatInt } from "@/lib/format";
import { tx } from "@/lib/i18n";
import { useTo, useWhere } from "@/lib/nav";

const NEEDS = 6, RECENT = 8;

/** Ask for something, then: what waits for me, what runs, what was just finished. Everything else is on its own page. */
export default function OverviewPage() {
  const to = useTo();
  const where = useWhere();
  const admin = useIsAdmin();
  const place = useWorkspaceOf();
  const inbox = useInbox(where);
  const running = useTasks({ view: "running", ...where }, 50);
  const recent = useTasks({ view: "recent", ...where }, RECENT);
  const open = useTasks({ view: "inferred", status: "WAITING_FOR_USER", ...where }, 50);
  const views = useTaskViews(where).data;

  const failed = [inbox, running, recent].find((q) => q.error && !q.data);
  const needs = inbox.data && needsYou(inbox.data);
  // The lists are loaded one after the other. In between, a task that needs you must not show up twice.
  const mine = inbox.data && needsOf(inbox.data);
  const others = (rows: Task[]) => rows.filter((t) => !mine?.has(t.id));
  // A stage of a workflow is shown on the card of its task.
  const listed = new Set(running.rows.map((t) => t.id));
  const work = others(running.rows).filter((t) => !t.parent_task_id || !listed.has(t.parent_task_id));
  // What came of a finished task, where the inbox still has it.
  const results = new Map((inbox.data ?? []).flatMap((i) => (i.kind === "result" && i.task_id ? [[i.task_id, i.detail] as const] : [])));
  const link = (path: string, text: string) => <Link to={to(path)} className="text-accent hover:underline">{text}</Link>;
  const nothing = !needs?.length && !running.rows.length && !recent.rows.length;
  const ready = needs && running.data && recent.data ? { needs } : null;
  return (
    <Page>
      <PageHeader title={tx("Today")} />
      <Body>
        <div className="grid items-start gap-6 @min-[1500px]:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
          <div className="min-w-0 space-y-6">
            {admin && <AskBox />}
            {failed ? <ErrorState error={failed.error} retry={() => void failed.refetch()} /> : !ready ? <RowSkeleton rows={8} /> : (
              <>
                <MachineTrouble items={(inbox.data ?? []).filter(isMachineProblem)} />
                {nothing ? <><HowItWorks admin={admin} /><OpenSessions tasks={open.rows} /></> : (
                  <>
                    <Counters waiting={ready.needs.length} running={views?.running} done={views?.recent} />
                    <div>
                      <Block title={tx("Needs you")} count={ready.needs.length} empty={tx("Nothing needs you right now.")} more={ready.needs.length > NEEDS && link("/inbox", tx("See all {0}", formatInt(ready.needs.length)))}>
                        {/* One main action on the page: the box above, or for a viewer the first card. */}
                        <ul className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,560px),1fr))] gap-2.5">{ready.needs.slice(0, NEEDS).map((i, n) => <NeedCard key={i.key} i={i} primary={!admin && n === 0} />)}</ul>
                      </Block>
                      <OpenSessions tasks={open.rows} />
                    </div>
                    <Block title={tx("Running")} count={views?.running ?? work.length} empty={tx("No agent is working at the moment.")} more={running.hasNextPage && link("/tasks?show=running", tx("See all"))}>
                      <RunningCards tasks={work} place={place} />
                    </Block>
                  </>
                )}
              </>
            )}
          </div>
          <div className="min-w-0 space-y-6">
            {!failed && ready && !nothing && (
              <Block title={tx("Just done")} note={tx("Last 7 days")} count={views?.recent ?? recent.rows.length} empty={tx("Nothing was completed in the last 7 days.")} more={link("/tasks?show=recent", tx("See all"))}>
                <ul className="divide-y overflow-hidden rounded-xl border bg-surface shadow-card">{others(recent.rows).map((t) => <DoneRow key={t.id} t={t} href={to(`/tasks/${t.id}`)} place={place(t.workspace_id)} result={results.get(t.id)} />)}</ul>
              </Block>
            )}
            <div className="[&>div]:mb-0"><PlanLine /></div>
          </div>
        </div>
      </Body>
    </Page>
  );
}
