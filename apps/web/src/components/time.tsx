import { useNow } from "@/lib/hooks";
import { formatDateTime, formatDuration, formatRelative, ms } from "@/lib/format";
import { Unknown } from "./status";
import { Tip } from "./ui/overlay";
import { tx } from "@/lib/i18n";

/** For things that happened. The shared clock ticks slowly, so a newer time counts as "now", never as the future. */
export function RelTime({ at, why, className }: { at: string | null | undefined; why?: string; className?: string }) {
  const now = useNow("slow");
  if (!at) return <Unknown why={why ?? tx("Not observed yet.")} />;
  return (
    <Tip content={formatDateTime(at)}>
      <time dateTime={at} className={className ?? "tnum whitespace-nowrap text-ink-2"}>{formatRelative(at, Math.max(now, ms(at) ?? now))}</time>
    </Tip>
  );
}

/** Ends at `to`, or keeps counting while `running`. An unknown end that is not running stays unknown. */
export function Duration({ from, to, running, value }: { from?: string | null; to?: string | null; running?: boolean; value?: number | null }) {
  const now = useNow(running && !to ? "second" : "off");
  const a = ms(from);
  const b = ms(to) ?? (running ? now : null);
  const v = value ?? (a !== null && b !== null ? b - a : null);
  const text = formatDuration(v);
  return text ? <span className="tnum whitespace-nowrap">{text}</span> : <Unknown why={a === null ? tx("The start was not observed.") : tx("The end was not observed.")} />;
}
