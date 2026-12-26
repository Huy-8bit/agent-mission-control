import { ChartGantt } from "lucide-react";
import { useSessions, useTasks } from "@/api/queries";
import { Page, PageHeader } from "@/components/layout";
import { Empty } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Segmented, Select } from "@/components/ui/controls";
import { TimelinePanel } from "@/features/panels/scoped";
import { shortId } from "@/lib/format";
import { useFilters } from "@/lib/hooks";
import { useTo, useWhere } from "@/lib/nav";
import { Link } from "react-router";
import { sessionTitle } from "./sessions";
import { tx } from "@/lib/i18n";

export default function TimelinePage() {
  const { get, set } = useFilters();
  const to = useTo();
  const where = useWhere();
  const by = get("task") || get("by") === "task" ? "task" : "session";
  const sessions = useSessions(where, 100, by === "session");
  const tasks = useTasks(where, 200, by === "task");
  const options = by === "session" ? sessions.rows.map((s) => ({ value: s.id, label: sessionTitle(s) })) : tasks.rows.map((t) => ({ value: t.id, label: t.title }));
  // Without a choice the most recent one is shown, so the page is useful at once.
  const chosen = get(by) ?? options[0]?.value;
  const loading = by === "session" ? sessions.isPending : tasks.isPending;
  if (chosen && !options.some((o) => o.value === chosen)) options.unshift({ value: chosen, label: shortId(chosen) });
  return (
    <Page>
      <PageHeader title={tx("Timeline")} intro={tx("Who worked when, what ran at the same time, and where time was lost waiting.")} actions={chosen && <Button asChild><Link to={to(by === "session" ? `/sessions/${chosen}` : `/tasks/${chosen}`)}>{by === "session" ? tx("Open session") : tx("Open task")}</Link></Button>}>
        <Segmented label={tx("Timeline of")} value={by} onChange={(v) => set({ by: v === "task" ? "task" : undefined, session: undefined, task: undefined })} options={[{ value: "session", label: tx("Session") }, { value: "task", label: tx("Task") }]} />
        <Select size="sm" className="w-100 max-w-full" label={by === "session" ? tx("Session") : tx("Task")} placeholder={loading ? tx("Loading") : by === "session" ? tx("Choose a session") : tx("Choose a task")} value={chosen} onChange={(v) => set({ [by]: v })} options={options} />
      </PageHeader>
      <div className="min-h-0 flex-1">
        {chosen ? <TimelinePanel key={chosen} scope={by === "session" ? { session_id: chosen } : { task_id: chosen }} /> : !loading && <Empty icon={ChartGantt} title={tx("Nothing to show yet")}>{tx("Timelines are drawn from sessions. They appear when an agent starts working.")}</Empty>}
      </div>
    </Page>
  );
}
