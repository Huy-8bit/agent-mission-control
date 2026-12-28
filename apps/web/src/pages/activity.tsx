import { Activity as Icon, CircleX, X } from "lucide-react";
import { useMemo } from "react";
import type { ActivityItem } from "@/api/types";
import { useActivity, useGraph, useSessions, useTask } from "@/api/queries";
import { CARD, Page, PageHeader } from "@/components/layout";
import { Empty, ErrorState, RowSkeleton } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/controls";
import { Drawer } from "@/components/ui/overlay";
import { Panel, PanelGroup, ResizeHandle } from "@/components/ui/resizable";
import { useWide } from "@/features/monitor/use-wide";
import { cn } from "@/lib/cn";
import { ActivityRow, activityTitle } from "@/features/activity/activity-list";
import { ActivityDetails } from "@/features/activity/details";
import { ClearFilters, MultiFilter } from "@/features/filters";
import { agentLabel, sessionLabel } from "@/features/monitor/model";
import { TaskPicker } from "@/features/tasks/pickers";
import { formatDay } from "@/lib/format";
import { useFilters } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { useWhere } from "@/lib/nav";

/** Kinds as a person names them. Several kinds of the server can be one here. */
const KINDS: Record<string, { label: string; of: ActivityItem["kind"][] }> = {
  changes: { label: tx("File changes"), of: ["edited", "artifact"] },
  reading: { label: tx("Reading and searching"), of: ["read", "searched"] },
  commands: { label: tx("Commands and tests"), of: ["ran", "tested"] },
  agents: { label: tx("Sub-agents"), of: ["delegated", "agent_started", "agent_completed", "agent_failed"] },
  messages: { label: tx("Messages"), of: ["said", "asked"] },
  runs: { label: tx("Runs"), of: ["run_started", "run_ended"] },
  tools: { label: tx("Other tools"), of: ["tool"] },
};
const PARAMS = ["task", "session", "agent", "kind", "problems"];
const isProblem = (a: ActivityItem) => a.failed > 0 || a.status === "FAILED" || a.kind === "agent_failed" || !!a.error;

export default function ActivityPage() {
  const { get, set } = useFilters();
  const where = useWhere();
  const [box, wide] = useWide(1100);
  const { workspace_id } = where;
  const session_id = get("session"), task_id = get("task"), agent_id = get("agent");
  const q = useActivity({ ...where, session_id, task_id, agent_id }, { limit: 100 });
  const sessions = useSessions(where, 100).rows;
  const task = useTask(task_id).data;
  const agents = useGraph({ session_id, task_id }, !!(session_id ?? task_id)).data?.agents ?? [];
  const problems = get("problems") === "on";
  const kinds = get("kind");
  const rows = useMemo(() => {
    const of = kinds ? new Set(kinds.split(",").flatMap((k) => KINDS[k]?.of ?? [])) : null;
    return q.rows.filter((a) => (!of || of.has(a.kind)) && (!problems || isProblem(a)));
  }, [q.rows, kinds, problems]);
  const days = useMemo(() => {
    const m = new Map<string, ActivityItem[]>();
    for (const a of rows) {
      const day = formatDay(a.until ?? a.at);
      const l = m.get(day);
      if (l) l.push(a);
      else m.set(day, [a]);
    }
    return [...m];
  }, [rows]);
  const today = formatDay(new Date().toISOString());
  const local = !!kinds || problems;
  // Not only what the filter leaves: a link to an entry must work.
  const open = q.rows.find((a) => a.id === get("item"));
  const older = q.hasNextPage && <Button size="sm" disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>{tx("Show earlier steps")}</Button>;

  return (
    <Page>
      <PageHeader title={tx("Activity feed")} intro={tx("What the agents did, in words. Steps of the same kind that follow each other are one entry.")}>
        <TaskPicker workspace={workspace_id} onPick={(id) => set({ task: id, session: undefined, agent: undefined })} trigger={<Button className="h-auto min-h-8 max-w-full bg-surface font-normal whitespace-normal"><span className="min-w-0 [overflow-wrap:anywhere]">{task_id ? (task?.title ?? tx("Selected task")) : tx("Any task")}</span></Button>} />
        <Select size="sm" clearable label={tx("Session")} placeholder={tx("All sessions")} className="max-w-96" value={session_id} onChange={(v) => set({ session: v, task: undefined, agent: undefined })}
          options={[...(session_id && !sessions.some((s) => s.id === session_id) ? [{ value: session_id, label: tx("Selected session") }] : []), ...sessions.map((s) => ({ value: s.id, label: sessionLabel(s) }))]} />
        {(session_id ?? task_id ?? agent_id) && (
          <Select size="sm" clearable label={tx("Agent")} placeholder={tx("All agents")} className="max-w-96" value={agent_id} onChange={(v) => set({ agent: v })}
            options={[...(agent_id && !agents.some((a) => a.id === agent_id) ? [{ value: agent_id, label: tx("Selected agent") }] : []), ...agents.map((a) => ({ value: a.id, label: agentLabel(a) }))]} />
        )}
        <MultiFilter param="kind" label={tx("Kinds of step")} options={Object.entries(KINDS).map(([value, k]) => ({ value, label: k.label }))} />
        <Button aria-pressed={problems} className={problems ? "border-err/60 text-err" : "bg-surface font-normal"} onClick={() => set({ problems: problems ? undefined : "on" })}><CircleX />{tx("Only problems")}</Button>
        <ClearFilters params={PARAMS} />
      </PageHeader>
      <div ref={box} className="min-h-0 flex-1">
        <PanelGroup direction="horizontal" autoSaveId="amc.activity">
          <Panel id="list" order={1} minSize={35} className="min-w-0">
            <div className="h-full overflow-y-auto px-5 pt-3 pb-10">
              {!q.data ? (q.error ? <ErrorState error={q.error} retry={() => void q.refetch()} /> : <RowSkeleton rows={12} />) : (
                <div>
                  {local && <p role="status" className="mb-3 text-sm text-ink-3">{tx("{0} of the {1} newest entries match.", rows.length, q.rows.length)}{q.hasNextPage && ` ${tx("Load earlier ones to search further back.")}`}</p>}
                  {days.map(([day, items]) => (
                    <section key={day} aria-label={day} className="mb-5">
                      <h2 className="sticky top-0 z-5 bg-bg py-1.5 text-sm font-semibold">{day === today ? tx("Today") : day}</h2>
                      <ol aria-label={tx("Activity")} className={cn(CARD, "divide-y")}>
                        {items.map((a) => <ActivityRow key={a.id} a={a} showTask={!task_id} selected={a.id === open?.id} onOpen={(x) => set({ item: x.id })} />)}
                      </ol>
                    </section>
                  ))}
                  {!rows.length && <Empty icon={Icon} title={local || PARAMS.some((p) => get(p)) ? tx("Nothing matches the filter") : tx("Nothing happened yet")}>{local ? tx("Remove a filter, or load earlier entries.") : tx("Steps appear here as soon as an agent works.")}</Empty>}
                  {older && <div className="flex justify-center py-2">{older}</div>}
                </div>
              )}
            </div>
          </Panel>
          {wide && <ResizeHandle />}
          {wide && (
            <Panel id="detail" order={2} defaultSize={40} minSize={25} maxSize={60} className="min-w-0">
              <aside aria-label={tx("Details of the step")} className="h-full overflow-y-auto bg-surface">
                {open ? (
                  <>
                    <div className="flex items-start gap-2 border-b px-4 py-2"><h2 className="min-w-0 flex-1 font-semibold [overflow-wrap:anywhere]">{activityTitle(open)}</h2><Button variant="ghost" size="iconSm" aria-label={tx("Close")} onClick={() => set({ item: undefined })}><X /></Button></div>
                    <ActivityDetails key={open.id} a={open} />
                  </>
                ) : <Empty icon={Icon} title={tx("Choose a step")}>{tx("Its calls, text and links show here.")}</Empty>}
              </aside>
            </Panel>
          )}
        </PanelGroup>
      </div>
      {!wide && <Drawer open={!!open} onClose={() => set({ item: undefined })} width={560} title={open && activityTitle(open)}>{open && <ActivityDetails key={open.id} a={open} />}</Drawer>}
    </Page>
  );
}
