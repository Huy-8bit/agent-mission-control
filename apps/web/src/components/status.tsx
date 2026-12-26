import { FlaskConical, ShieldAlert } from "lucide-react";
import type { ReactNode } from "react";
import type { Basis, Metric, Task } from "@/api/types";
import { cn } from "@/lib/cn";
import { formatCompact, formatDuration, formatPercent, formatUsd } from "@/lib/format";
import { BASIS, isLive, ORIGINS, statusMeta, TONE_SOFT, TONE_TEXT, TONE_VAR } from "@/lib/status";
import { Tip } from "./ui/overlay";
import { tr, tx } from "@/lib/i18n";

/** Null means "not known". It is never shown as zero or left blank. */
export function Unknown({ why = tx("Unknown: the provider has not reported this.") }: { why?: string }) {
  return (
    <Tip content={why}>
      <span className="text-ink-3" tabIndex={-1}><span aria-hidden>–</span><span className="sr-only">{tx("Unknown")}</span></span>
    </Tip>
  );
}
export function Val({ children, why, className }: { children: ReactNode; why?: string; className?: string }) {
  if (children === null || children === undefined || children === "") return <Unknown why={why} />;
  return className ? <span className={className}>{children}</span> : <>{children}</>;
}

export function StatusIcon({ status, className }: { status: string; className?: string }) {
  const m = statusMeta(status);
  return <m.icon aria-hidden className={cn("size-3.5 shrink-0", TONE_TEXT[m.tone], m.spin && "animate-spin-slow", className)} />;
}

/** How a value came to be. Always inside a tooltip, never as a label next to it. */
export const basisHelp = (basis: Basis | undefined) => (basis ? BASIS[basis].help : null);

/** One of the few words for a state. The exact state, its origin and its reason are in the tooltip, which the keyboard reaches too. */
export function Status({
  status, basis, origin, reason, compact, className,
}: { status: string; basis?: Basis; origin?: Task["origin"]; reason?: string | null; compact?: boolean; className?: string }) {
  const m = statusMeta(status);
  const facts = [m.exact === m.label ? null : m.exact, basisHelp(basis), origin && origin !== "created" ? ORIGINS[origin]?.help : null, tr(reason)].filter(Boolean);
  const body = <><StatusIcon status={status} /><span className={cn(compact ? "sr-only" : "truncate", TONE_TEXT[m.tone])}>{m.label}</span></>;
  const cls = cn("inline-flex min-w-0 items-center gap-1.5", className);
  if (!facts.length) return compact ? <Tip content={m.label}><span className={cls}>{body}</span></Tip> : <span className={cls}>{body}</span>;
  return <Tip content={[m.label, ...facts].join("\n")}><span className={cn(cls, "rounded-sm")} {...(basis ? MORE : {})}>{body}</span></Tip>;
}
/** The state as a label that is seen from afar: icon and word on a tint of its tone. `label` says it in other words. */
export function StatusPill({ status, label, className }: { status: string; label?: string; className?: string }) {
  const m = statusMeta(status);
  return (
    <span className={cn("inline-flex h-5.5 max-w-full min-w-0 items-center gap-1.5 rounded-full px-2 text-xs font-medium", TONE_SOFT[m.tone], className)}>
      <StatusIcon status={status} /><span className="truncate">{label ?? m.label}</span>
    </span>
  );
}
/** A text with more behind it. Focus opens the tooltip as the pointer does. */
export const MORE = { tabIndex: 0, role: "note" } as const;

export function SimulatedBadge({ className }: { className?: string }) {
  return (
    <Tip content={tx("Produced by the mock provider. No real agent did this.")}>
      <span className={cn("inline-flex shrink-0 items-center gap-1 rounded-sm bg-ink-3/18 px-1 text-2xs font-medium text-ink-2", className)}>
        <FlaskConical className="size-2.5" aria-hidden />{tx("Simulated")}
      </span>
    </Tip>
  );
}

const SOURCE = {
  reported: tx("Reported by the agent"),
  acceptance_criteria: tx("Share of acceptance criteria checked"),
  child_tasks: tx("Share of child tasks completed"),
} as const;

/** A bar only while the work goes on and the server has evidence for a value. A share next to "Done" or "Needs you" would contradict it. */
export function TaskProgress({ task, className }: { task: Pick<Task, "progress" | "status">; className?: string }) {
  const p = isLive(task.status) ? task.progress : null;
  if (p) {
    const pct = Math.round(Math.max(0, Math.min(1, p.value)) * 100);
    return (
      <Tip content={tx("{0}. Confidence: {1}.{2}", SOURCE[p.source], tx(p.confidence), p.note ? `\n${tr(p.note)}` : "")}>
        <span className={cn("inline-flex items-center gap-1.5", className)}>
          <span role="progressbar" aria-valuenow={pct} aria-valuemin={0} aria-valuemax={100} aria-label={tx("Progress")} className="h-1 w-14 overflow-hidden rounded-full bg-line-strong">
            <span className="block h-full rounded-full bg-ink-2" style={{ width: `${pct}%` }} />
          </span>
          <span className="tnum text-xs text-ink-2">{pct}%</span>
        </span>
      </Tip>
    );
  }
  return null;
}

const RISK = { high: "text-err border-err/50", medium: "text-warn border-warn/50", low: "text-ink-2 border-line-strong" } as const;
const RISK_LABEL = { high: tx("High risk"), medium: tx("Medium risk"), low: tx("Low risk") } as const;
export function RiskTag({ level }: { level: "low" | "medium" | "high" }) {
  return (
    <span className={cn("inline-flex shrink-0 items-center gap-1 rounded-sm border px-1 text-2xs font-medium", RISK[level])}>
      {level !== "low" && <ShieldAlert className="size-2.5" aria-hidden />}
      {RISK_LABEL[level]}
    </span>
  );
}

export type MetricKind = "ms" | "percent" | "usd" | "number";
export function formatMetric(value: number, kind: MetricKind): string {
  return kind === "ms" ? (formatDuration(value) ?? "") : kind === "percent" ? formatPercent(value) : kind === "usd" ? formatUsd(value) : formatCompact(value);
}
export function MetricValue({ metric, kind, className }: { metric: Metric; kind: MetricKind; className?: string }) {
  if (metric.value === null || metric.basis === "unavailable") {
    return (
      <Tip content={tr(metric.note) ?? tx("There is no data to calculate this from.")}>
        <span className="text-base text-ink-3">{tx("Not available")}</span>
      </Tip>
    );
  }
  const help = [tx(metric.basis === "measured" ? "Measured" : metric.basis === "estimated" ? "Estimated" : "Inferred"), tr(metric.note) ?? MetricHelp[metric.basis]].join("\n");
  return <Tip content={help}><span {...MORE} className={cn("tnum rounded-sm", className)}>{metric.basis !== "measured" && <><span aria-hidden>≈ </span><span className="sr-only">{tx("about")} </span></>}{formatMetric(metric.value, kind)}</span></Tip>;
}
const MetricHelp = {
  measured: tx("Calculated from observed events."),
  estimated: tx("An estimate, not a bill or an exact value."),
  inferred: tx("Derived from incomplete information."),
} as const;

export function ToneDot({ status }: { status: string }) {
  return <span aria-hidden className="inline-block size-1.5 rounded-full" style={{ background: TONE_VAR[statusMeta(status).tone] }} />;
}
