import { ChartLine } from "lucide-react";
import { useMemo, type ReactNode } from "react";
import { Bar, BarChart, CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import type { Analytics } from "@/api/types";
import { useAnalytics } from "@/api/queries";
import { axis, ChartTip, Legend } from "@/components/chart";
import { Body, CARD, Page, PageHeader, Section } from "@/components/layout";
import { Problem } from "@/components/problem";
import { Empty, Gate, Skeleton } from "@/components/states";
import { MetricValue, StatusIcon, Unknown, type MetricKind } from "@/components/status";
import { PlanUsage } from "@/features/usage/plan-usage";
import { ClearFilters, MachineFilter, ProviderFilter, RangeFilter, RepositoryFilter } from "@/features/filters";
import { cn } from "@/lib/cn";
import { formatCompact, formatDay, formatDuration, formatInt, formatPercent } from "@/lib/format";
import { useFilters } from "@/lib/hooks";
import { useNames, useWhere } from "@/lib/nav";
import { columnOf, statusMeta, TASK_COLUMNS, TONE_VAR } from "@/lib/status";
import { tr, tx } from "@/lib/i18n";

const METRICS: { title: string; items: { key: keyof Analytics["summary"]; label: string; kind: MetricKind }[] }[] = [
  { title: tx("Outcome"), items: [{ key: "task_completion_rate", label: tx("Tasks done"), kind: "percent" }, { key: "task_failure_rate", label: tx("Tasks with an error"), kind: "percent" }, { key: "retry_rate", label: tx("Tasks retried"), kind: "percent" }, { key: "tool_error_rate", label: tx("Tool calls failed"), kind: "percent" }] },
  { title: tx("Time"), items: [{ key: "avg_execution_ms", label: tx("Average execution"), kind: "ms" }, { key: "avg_session_ms", label: tx("Average session"), kind: "ms" }, { key: "avg_task_wait_ms", label: tx("Task waiting time"), kind: "ms" }, { key: "avg_approval_wait_ms", label: tx("Approval waiting time"), kind: "ms" }] },
  { title: tx("Load and cost"), items: [{ key: "max_concurrent_agents", label: tx("Most agents at once"), kind: "number" }, { key: "agent_utilization", label: tx("Agent utilization"), kind: "percent" }, { key: "estimated_cost_usd", label: tx("Cost"), kind: "usd" }] },
];

/** Shares whose base is not obvious say it without a tooltip. */
const SCOPED: ReadonlySet<string> = new Set(["task_completion_rate", "task_failure_rate"]);

export default function AnalyticsPage() {
  const { get } = useFilters();
  const q = useAnalytics({ ...useWhere(), provider: get("provider"), machine_id: get("machine"), repository_id: get("repository"), range: get("range") ?? "7d" });
  return (
    <Page>
      <PageHeader title={tx("Analytics")} intro={tx("Results, time and cost over a period.")} >
        <RepositoryFilter /><ProviderFilter /><MachineFilter /><RangeFilter fallback="7d" /><ClearFilters params={["provider", "machine", "repository"]} />
      </PageHeader>
      <Body>
        <PlanUsage />
        <Gate q={q} skeleton={<div className="space-y-4" role="status" aria-label={tx("Loading")}><Skeleton className="h-28 w-full" /><Skeleton className="h-60 w-full" /></div>}>
          {(a) => (
            <div className={cn("space-y-4", q.isPlaceholderData && "opacity-60")}>
              <Summary s={a.summary} />
              <Daily rows={a.daily} />
              <div className="grid items-start gap-4 @min-[1000px]:grid-cols-2 @min-[1900px]:grid-cols-3">
                <TasksByStatus rows={a.tasks_by_status} />
                <Tokens rows={a.tokens} />
                <Providers rows={a.providers} />
              </div>
              <div className="grid items-start gap-4 @min-[1500px]:grid-cols-2">
                <Tools rows={a.tools} />
                <Errors rows={a.errors} />
              </div>
            </div>
          )}
        </Gate>
      </Body>
    </Page>
  );
}

function Summary({ s }: { s: Analytics["summary"] }) {
  return (
    <div className={cn(CARD, "grid @min-[1800px]:grid-cols-3 @min-[1800px]:divide-x")}>
      {METRICS.map((g) => (
        <div key={g.title} className="grid grid-cols-2 content-start border-b last:border-0 @min-[640px]:grid-cols-[110px_repeat(4,minmax(0,1fr))] @min-[1800px]:border-b-0">
          <h2 className="px-3 py-2 text-sm font-semibold text-ink-2 @max-[640px]:col-span-2 @max-[640px]:pb-0">{g.title}</h2>
          {g.items.map((i) => (
            <div key={i.key} className="px-3 py-2"><p className="text-xs text-ink-3">{i.label}</p><p className="mt-0.5"><MetricValue metric={s[i.key]} kind={i.kind} className="text-lg font-semibold tracking-[-0.01em]" /></p>{SCOPED.has(i.key) && s[i.key].note && <p className="text-xs text-ink-3">{tr(s[i.key].note)}</p>}</div>
          ))}
        </div>
      ))}
    </div>
  );
}

const Frame = ({ children }: { children: React.ReactElement }) => <div className="h-56"><ResponsiveContainer width="100%" height="100%">{children}</ResponsiveContainer></div>;
const margin = { top: 4, right: 8, bottom: 0, left: -10 };
const Head = ({ children }: { children: ReactNode }) => <thead><tr className="h-7 border-b text-left text-xs text-ink-3 [&_th]:px-3 [&_th]:font-normal">{children}</tr></thead>;
const R = "tnum px-3 text-right";

function Daily({ rows }: { rows: Analytics["daily"] }) {
  const data = useMemo(() => rows.map((d) => ({ ...d, ok: Math.max(0, d.tool_calls - d.tool_errors) })), [rows]);
  if (!data.length) return <Section title={tx("Per day")}><Empty icon={ChartLine} title={tx("No activity in this time range")}>{tx("Choose a longer range.")}</Empty></Section>;
  const x = <XAxis dataKey="at" {...axis} axisLine={{ stroke: "var(--line-strong)" }} minTickGap={40} tickFormatter={(v: string) => formatDay(v)} />;
  const y = <YAxis {...axis} axisLine={false} allowDecimals={false} width={50} tickFormatter={(v: number) => formatCompact(v)} />;
  const grid = <CartesianGrid vertical={false} stroke="var(--grid)" />;
  const tip = <Tooltip cursor={{ fill: "var(--hover)", stroke: "var(--line-strong)" }} isAnimationActive={false} content={<ChartTip title={(l) => formatDay(l)} />} />;
  const dot = data.length < 3 ? { r: 3 } : false;
  return (
    <div className="grid gap-4 lg:grid-cols-3">
      <Section title={tx("Tool calls per day")}>
        <Legend items={[{ label: tx("Done"), color: "var(--ok)" }, { label: tx("Error"), color: "var(--err)" }]} />
        <Frame><BarChart data={data} margin={margin} barCategoryGap="22%">{grid}{x}{y}{tip}<Bar dataKey="ok" name={tx("Done")} stackId="a" fill="var(--ok)" maxBarSize={24} isAnimationActive={false} /><Bar dataKey="tool_errors" name={tx("Error")} stackId="a" fill="var(--err)" maxBarSize={24} radius={[3, 3, 0, 0]} isAnimationActive={false} /></BarChart></Frame>
      </Section>
      <Section title={tx("Sessions and agents per day")}>
        <Legend items={[{ label: tx("Sessions"), color: "var(--series-1)", line: true }, { label: tx("Agents"), color: "var(--series-2)", line: true }]} />
        <Frame><LineChart data={data} margin={margin}>{grid}{x}{y}{tip}<Line dataKey="sessions" name={tx("Sessions")} stroke="var(--series-1)" strokeWidth={2} dot={dot} isAnimationActive={false} /><Line dataKey="agents" name={tx("Agents")} stroke="var(--series-2)" strokeWidth={2} dot={dot} isAnimationActive={false} /></LineChart></Frame>
      </Section>
      <Section title={tx("Tokens per day")}>
        <Legend items={[{ label: tx("Input"), color: "var(--series-1)", line: true }, { label: tx("Output"), color: "var(--series-2)", line: true }]} />
        {data.some((d) => d.input_tokens || d.output_tokens) ? <Frame><LineChart data={data} margin={margin}>{grid}{x}{y}{tip}<Line dataKey="input_tokens" name={tx("Input")} stroke="var(--series-1)" strokeWidth={2} dot={dot} isAnimationActive={false} /><Line dataKey="output_tokens" name={tx("Output")} stroke="var(--series-2)" strokeWidth={2} dot={dot} isAnimationActive={false} /></LineChart></Frame>
          : <div className="flex h-48 items-center justify-center"><p className="text-ink-3">{tx("Not available: no provider reported usage.")}</p></div>}
      </Section>
    </div>
  );
}

function TasksByStatus({ rows }: { rows: Analytics["tasks_by_status"] }) {
  // The words of the other pages. Open sessions wait for you too, but they are not in the number next to the inbox, so this line has its own name.
  const sorted = TASK_COLUMNS.map((c) => ({ id: c.id, status: c.statuses[0] ?? "UNKNOWN", label: c.id === "waiting" ? tx("Waits for you, with open sessions") : c.label, count: rows.reduce((n, r) => n + (columnOf(r.status) === c ? r.count : 0), 0) }))
    .filter((c) => c.count > 0).sort((a, b) => b.count - a.count);
  const max = Math.max(1, ...sorted.map((r) => r.count));
  return (
    <Section title={tx("Tasks by status")}>
      {sorted.length ? <ul className="space-y-1.5">{sorted.map((r) => <li key={r.id} className="flex items-center gap-2"><StatusIcon status={r.id === "running" ? "RUNNING" : r.status} /><span className="w-44 shrink-0 [overflow-wrap:anywhere]">{r.label}</span><span className="h-2 flex-1"><span className="block h-full rounded-r-sm" style={{ width: `${(r.count / max) * 100}%`, background: TONE_VAR[statusMeta(r.status).tone] }} /></span><span className="tnum w-12 text-right">{formatInt(r.count)}</span></li>)}</ul> : <Empty title={tx("No tasks in this time range.")} />}
    </Section>
  );
}

function Tools({ rows }: { rows: Analytics["tools"] }) {
  const max = Math.max(1, ...rows.map((r) => r.calls));
  return (
    <Section title={tx("Tools")} count={rows.length} flush>
      {rows.length ? (
        <div className="overflow-x-auto">
          <table className="w-full min-w-140">
            <Head><th>{tx("Tool")}</th><th className="w-1/3">{tx("Calls")}</th><th className="text-right">{tx("Errors")}</th><th className="text-right">{tx("Average")}</th><th className="text-right">{tx("95th percentile")}</th></Head>
            <tbody>
              {[...rows].sort((a, b) => b.calls - a.calls).map((t) => (
                <tr key={t.name} className="h-8 border-b last:border-0 hover:bg-hover">
                  <td className="mono px-3 [overflow-wrap:anywhere]">{t.name}</td>
                  <td className="px-3"><span className="flex items-center gap-2"><span className="tnum w-14 text-right">{formatInt(t.calls)}</span><span className="h-2 flex-1"><span className="block h-full min-w-px rounded-r-sm" style={{ width: `${(t.calls / max) * 100}%`, background: "var(--series-1)" }} /></span></span></td>
                  <td className={cn(R, t.errors ? "text-err" : "text-ink-3")}>{formatInt(t.errors)}{t.errors > 0 && <span className="ml-1 text-xs text-ink-3">{formatPercent(t.errors / Math.max(1, t.calls))}</span>}</td>
                  <td className={R}>{formatDuration(t.avg_ms) ?? <Unknown why={tx("No duration was observed.")} />}</td>
                  <td className={R}>{formatDuration(t.p95_ms) ?? <Unknown why={tx("No duration was observed.")} />}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : <p className="px-3 py-2.5 text-ink-3">{tx("No tool calls in this time range.")}</p>}
    </Section>
  );
}

function Errors({ rows }: { rows: Analytics["errors"] }) {
  return (
    <Section title={tx("Most frequent errors")} count={rows.length} flush>
      {rows.length ? <ul>{rows.map((e, i) => <li key={i} className="flex items-start gap-3 border-b px-3 py-1.5 last:border-0"><span className="tnum w-8 shrink-0 text-right font-medium">{formatInt(e.count)}</span><span className="min-w-0 flex-1"><Problem text={e.message} />{e.tool && <span className="text-xs text-ink-3">{e.tool}</span>}</span></li>)}</ul> : <p className="px-3 py-2.5 text-ink-3">{tx("No errors in this time range.")}</p>}
    </Section>
  );
}

function Providers({ rows }: { rows: Analytics["providers"] }) {
  const names = useNames();
  return (
    <Section title={tx("Providers")} flush>
      {rows.length ? (
        <div className="overflow-x-auto"><table className="w-full"><Head><th>{tx("Provider")}</th><th className="text-right">{tx("Sessions")}</th><th className="text-right">{tx("Agents")}</th><th className="text-right">{tx("Calls")}</th><th className="text-right">{tx("Errors")}</th><th className="text-right">{tx("Average session")}</th></Head>
          <tbody>{rows.map((p) => <tr key={p.provider} className="h-8 border-b last:border-0"><td className="px-3">{names.provider(p.provider)}</td><td className={R}>{formatInt(p.sessions)}</td><td className={R}>{formatInt(p.agents)}</td><td className={R}>{formatInt(p.tool_calls)}</td><td className={R}>{formatInt(p.tool_errors)}</td><td className={R}>{formatDuration(p.avg_session_ms) ?? <Unknown why={tx("No session with a known start and end.")} />}</td></tr>)}</tbody></table></div>
      ) : <p className="px-3 py-2.5 text-ink-3">{tx("No provider was active in this time range.")}</p>}
    </Section>
  );
}

function Tokens({ rows }: { rows: Analytics["tokens"] }) {
  return (
    <Section title={tx("Tokens by model")} flush>
      {rows.length ? (
        <div className="overflow-x-auto"><table className="w-full"><Head><th>{tx("Model")}</th><th className="text-right">{tx("Input")}</th><th className="text-right">{tx("Output")}</th><th className="text-right">{tx("Cache read")}</th><th className="text-right">{tx("Cache written")}</th></Head>
          <tbody>{rows.map((m) => <tr key={m.model} className="h-8 border-b last:border-0"><td className="mono px-3 [overflow-wrap:anywhere]">{m.model || tx("Unknown model")}</td>{[m.input_tokens, m.output_tokens, m.cache_read_tokens, m.cache_creation_tokens].map((n, i) => <td key={i} className={R}>{formatInt(n)}</td>)}</tr>)}</tbody></table></div>
      ) : <p className="px-3 py-2.5 text-ink-3">{tx("Not available. No provider reported token usage in this time range.")}</p>}
    </Section>
  );
}
