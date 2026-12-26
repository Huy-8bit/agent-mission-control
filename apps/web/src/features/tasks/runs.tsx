import { BookOpen, History } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import type { Execution, TaskDetail } from "@/api/types";
import { Disclosure, KV, Section } from "@/components/layout";
import { RichText } from "@/components/markdown";
import { Problem } from "@/components/problem";
import { Empty } from "@/components/states";
import { Status, StatusIcon, Unknown, Val } from "@/components/status";
import { Duration, RelTime } from "@/components/time";
import { formatDuration } from "@/lib/format";
import { tr, tx } from "@/lib/i18n";
import { useNames, useTo } from "@/lib/nav";
import { statusMeta } from "@/lib/status";
import { HOW } from "../chat/attachments";
import { modelName } from "../factory/models";
import { Cost } from "../panels/agent-detail";
import { useMachineWords } from "@/features/shell/machines";
import { StopButton } from "./actions";

/** Every run of the task, the newest first: where it ran, what it was given and how it ended. */
export function RunsPanel({ t }: { t: TaskDetail }) {
  if (!t.executions.length) return <Empty icon={History} title={tx("No runs yet")}>{t.sessions.length ? tx("This task was worked on in a session outside Mission Control.") : tx("Run the task to create the first one.")}</Empty>;
  return <div className="max-w-240 space-y-4">{[...t.executions].sort((a, b) => b.attempt - a.attempt).map((x) => <Run key={x.id} x={x} />)}</div>;
}

function Run({ x }: { x: Execution }) {
  const names = useNames();
  const to = useTo();
  const { on } = useMachineWords();
  const live = x.status === "RUNNING" || x.status === "DISPATCHED";
  return (
    <Section title={<>{tx("Run {0}", x.attempt)}{x.resume && <span className="font-normal text-ink-3"> {tx("(same conversation)")}</span>}</>} actions={<><Status status={x.status} /><StopButton execution={x} size="sm" /></>}>
      <div className="@container"><div className="grid gap-x-8 @2xl:grid-cols-2">
        <KV items={[
          [tx("Target"), on(names.provider(x.provider), names.machine(x.machine_id))],
          [tx("Requested"), <RelTime key="r" at={x.requested_at} />],
          [tx("Started"), <RelTime key="s" at={x.started_at} why={tx("Not started yet.")} />],
          [tx("Duration"), x.started_at ? <Duration key="d" from={x.started_at} to={x.ended_at} running={live} /> : <Unknown key="d" why={tx("Not started yet.")} />],
          [tx("Session"), x.session_id ? <Link key="se" className="text-accent hover:underline" to={to(`/sessions/${x.session_id}`)}>{tx("Open session")}</Link> : <Unknown key="se" why={tx("The provider has not started a session yet.")} />],
          [tx("Model"), x.config.model ? <span key="m">{modelName(x.config.model)}</span> : <span key="m" className="text-ink-3">{tx("The usual model")}</span>],
          ...(x.cancel_requested_at ? [[tx("Stop requested"), <RelTime key="c" at={x.cancel_requested_at} />] as [string, ReactNode]] : []),
        ]} />
        <KV items={[
          [tx("Exit code"), <Val key="e" className="mono tnum" why={tx("The process has not ended, or its exit was not seen.")}>{x.exit_code === null ? null : String(x.exit_code)}</Val>],
          [tx("Provider says"), <Val key="o" why={tx("The provider has not reported an outcome.")}>{x.provider_outcome}</Val>],
          [tx("Cost"), <Cost key="u" usd={x.estimated_cost_usd} />],
          [tx("Directory"), <Val key="c" className="mono">{x.config.cwd}</Val>],
          [tx("Worktree"), x.config.use_worktree ? tx("New worktree") : tx("No")],
          [tx("Permission mode"), <Val key="p" className="mono">{x.config.permission_mode}</Val>],
          [tx("Max duration"), x.config.max_duration_sec ? formatDuration(x.config.max_duration_sec * 1000) : tx("No limit")],
        ]} />
      </div></div>
      {x.deliveries.length > 0 && (
        <div className="mt-3">
          <h3 className="mb-1 text-sm font-medium">{tx("Files given to this run")}</h3>
          <ul className="space-y-1">{x.deliveries.map((d) => (
            <li key={d.attachment_id} className="flex flex-wrap items-center gap-x-2 text-sm"><StatusIcon status={d.status === "PENDING" ? "QUEUED" : d.status} /><span className="min-w-0 [overflow-wrap:anywhere]">{d.name}</span>
              <span className={d.status === "FAILED" || d.status === "UNSUPPORTED" ? "text-err" : "text-ink-3"}>{d.status === "DELIVERED" && d.mechanism ? (HOW[d.mechanism] ?? d.mechanism) : d.status === "PENDING" ? tx("Not given yet") : statusMeta(d.status).label}{d.error && ` · ${tr(d.error)}`}</span></li>
          ))}</ul>
        </div>
      )}
      <div className="mt-3">
        {x.context.length > 0
          ? <Disclosure summary={<span className="flex items-center gap-1.5"><BookOpen className="size-3.5" aria-hidden />{tx("Knowledge it was told about: {0}", x.context.length)}</span>}>
              <ul className="space-y-1 text-sm">{x.context.map((c) => <li key={`${c.project}:${c.path}`} className="[overflow-wrap:anywhere]"><span className="mono">{c.path}</span> <span className="text-ink-3">{c.project || tx("Whole workspace")}{c.shared && c.project && ` · ${tx("shared in the workspace")}`}{c.about && ` · ${c.about}`}</span></li>)}</ul>
            </Disclosure>
          : <p className="text-sm text-ink-3">{tx("This run was told about no knowledge sources.")}</p>}
      </div>
      {x.status_reason && <p className="mt-3 text-ink-2">{tr(x.status_reason)}</p>}
      {x.error && <div className="mt-3"><Problem text={x.error} /></div>}
      {x.result && <RichText className="mt-3" text={x.result} />}
    </Section>
  );
}
