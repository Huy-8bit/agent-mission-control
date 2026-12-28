import { Gauge } from "lucide-react";
import { Link } from "react-router";
import type { AccountUsage, PlanLimit } from "@/api/types";
import { useAccountUsage } from "@/api/queries";
import { Section } from "@/components/layout";
import { ErrorState, Skeleton } from "@/components/states";
import { Unknown } from "@/components/status";
import { RelTime } from "@/components/time";
import { formatCompact, formatDateTime, formatPercent } from "@/lib/format";
import { tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";

const REASON: Record<NonNullable<AccountUsage["reason"]>, string> = {
  not_installed: tx("the program is not installed."),
  old_version: tx("the installed version is too old to report it."),
  no_limits: tx("the provider answered without limits. This happens without a subscription login, for example with an API key."),
  failed: tx("the program did not give a usable answer."),
};
const why = (u: AccountUsage) => (!u.supported ? tx("the provider has no supported way to report it.")
  : u.reason ? REASON[u.reason] : tx("nothing was read yet. The collector of this machine may be off or an old version."));
const percent = (n: number) => formatPercent(n / 100);
const name = (l: PlanLimit) => (l.kind === "session" ? tx("Session (5 hours)") : l.kind === "weekly" ? tx("Week, all models") : l.kind === "weekly_model" ? tx("Week, {0}", l.scope) : (l.scope ?? tx("Unknown")));

/** What the account has used and has left. It is about the account, so no filter of a page applies. */
export function PlanUsage() {
  const q = useAccountUsage();
  if (q.error && !q.data) return <ErrorState error={q.error} retry={() => void q.refetch()} />;
  if (!q.data) return <Skeleton className="mb-4 h-28 w-full" />;
  if (!q.data.length) return null;
  return <div className="mb-4 grid grid-cols-[repeat(auto-fill,minmax(min(100%,720px),1fr))] items-start gap-4">{q.data.map((u) => <Account key={`${u.machine_id} ${u.provider}`} u={u} />)}</div>;
}

function Account({ u }: { u: AccountUsage }) {
  return (
    <Section title={`${tx("Usage of the plan")} · ${u.provider_name} · ${u.machine_name}`} actions={u.read_at && <span className="text-xs text-ink-3">{tx("Reported by {0}", u.provider_name)} · <RelTime at={u.read_at} /></span>}>
      {u.limits.length ? <ul className="space-y-2">{u.limits.map((l, i) => <Limit key={i} l={l} />)}</ul> : <p>{tx("What is left is not known: {0}", why(u))}</p>}
      {u.limits.length > 0 && u.stale && <p className="mt-2 text-warn">{tx("This reading is old. The present numbers can be higher.")}</p>}
      {u.limits.length > 0 && u.reason && <p className="mt-2 text-ink-2">{tx("The last try to read new numbers gave nothing: {0}", REASON[u.reason])}</p>}
      <Estimate u={u} />
    </Section>
  );
}

function Limit({ l }: { l: PlanLimit }) {
  const used = l.used_percent;
  const color = used === null ? "transparent" : used >= 95 ? "var(--err)" : used >= 80 ? "var(--warn)" : "var(--series-1)";
  return (
    <li className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 sm:grid-cols-[150px_minmax(0,1fr)_170px_190px]">
      <span className="font-medium [overflow-wrap:anywhere]">{name(l)}</span>
      <span className="h-2 overflow-hidden rounded-sm bg-hover max-sm:order-last max-sm:col-span-2" aria-hidden><span className="block h-full" style={{ width: `${Math.min(100, used ?? 0)}%`, background: color }} /></span>
      <span className="tnum text-right">{used === null || l.remaining_percent === null
        ? <Unknown why={l.was_reset ? tx("It has reset since the last reading. The new number is not known yet.") : undefined} />
        : <><span className="text-ink-2">{tx("{0} used", percent(used))}</span> · <strong>{tx("{0} left", percent(l.remaining_percent))}</strong></>}</span>
      <span className="text-xs text-ink-3 max-sm:col-span-2 sm:text-right">{l.resets_at ? tx("resets {0}", formatDateTime(l.resets_at)) : tx("Reset time not known")}</span>
    </li>
  );
}

function Estimate({ u }: { u: AccountUsage }) {
  const text = u.local_tokens.map((t) => tx(t.window === "session" ? "5 hours: {0} in, {1} out" : "Week: {0} in, {1} out", formatCompact(t.input_tokens), formatCompact(t.output_tokens)));
  return (
    <div className="mt-3 border-t pt-2 text-xs text-ink-3">
      <p>≈ {tx("Estimate from the logs of this machine")}: {text.length ? text.join(" · ") : tx("Not available: the logs have no tokens for this time.")}</p>
      {text.length > 0 && <p>{tx("Tokens without the cache. Other machines and the provider's web chat are not in it, so it does not say what is left.")}</p>}
    </div>
  );
}

/** One line for the overview. It is there only while the numbers are known and fresh. */
export function PlanLine() {
  const to = useTo();
  const rows = (useAccountUsage().data ?? []).filter((u) => u.machine_connected && !u.stale).flatMap((u) => {
    const left = (kind: PlanLimit["kind"]) => u.limits.find((l) => l.kind === kind)?.remaining_percent ?? null;
    const s = left("session"), w = left("weekly");
    const parts = [s !== null && tx("Session: {0} left", percent(s)), w !== null && tx("Week: {0} left", percent(w))].filter(Boolean);
    return parts.length ? [{ key: `${u.machine_id} ${u.provider}`, text: [u.provider_name, ...parts].join(" · ") }] : [];
  });
  if (!rows.length) return null;
  return <div className="mb-4 space-y-0.5 border-t pt-3 text-sm text-ink-3">{rows.map((r) => <p key={r.key} className="flex items-center gap-2"><Gauge className="size-3.5 shrink-0" aria-hidden /><Link to={to("/analytics")} className="hover:underline">{r.text}</Link></p>)}</div>;
}
