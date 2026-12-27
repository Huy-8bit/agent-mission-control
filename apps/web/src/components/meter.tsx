import { cn } from "@/lib/cn";

const TONE = { run: "bg-run", ok: "bg-ok", warn: "bg-warn", err: "bg-err" };

/** How much of something known is used or done. Do not show it for a value that is not known. */
export function Meter({ value, max = 1, tone = "run", label, className }: { value: number; max?: number; tone?: keyof typeof TONE; label: string; className?: string }) {
  const share = max > 0 ? Math.max(0, Math.min(1, value / max)) : 0;
  return (
    <span role="progressbar" aria-label={label} aria-valuemin={0} aria-valuemax={max} aria-valuenow={Math.max(0, Math.min(max, value))} aria-valuetext={`${Math.round(share * 100)}%`}
      className={cn("block h-1.5 w-full overflow-hidden rounded-full bg-line", className)}>
      <span className={cn("block h-full rounded-full transition-[width]", TONE[tone])} style={{ width: `${share * 100}%` }} />
    </span>
  );
}
