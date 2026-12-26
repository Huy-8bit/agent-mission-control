import type { ReactNode } from "react";
import type { TooltipContentProps } from "recharts";

/** Series colours: validated for colour blindness on both surfaces, in this fixed order. */
export const SERIES = ["var(--series-1)", "var(--series-2)", "var(--series-3)"] as const;
export const axis = { stroke: "var(--line-strong)", tick: { fill: "var(--ink-3)", fontSize: 11 }, tickLine: false } as const;

export function Legend({ items }: { items: { label: string; color: string; line?: boolean }[] }) {
  return (
    <ul className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-ink-2">
      {items.map((i) => <li key={i.label} className="flex items-center gap-1.5"><span aria-hidden className={i.line ? "h-0.5 w-3 rounded-full" : "size-2 rounded-xs"} style={{ background: i.color }} />{i.label}</li>)}
    </ul>
  );
}

export function ChartTip({ active, payload, label, title, format }: Partial<TooltipContentProps<number, string>> & { title: (label: string | number) => ReactNode; format?: (n: number) => string }) {
  if (!active || !payload?.length || label === undefined) return null;
  return (
    <div className="rounded-md bg-raised px-2.5 py-1.5 text-sm shadow-pop">
      <p className="mb-1 text-xs text-ink-3">{title(label)}</p>
      {payload.map((p) => (
        <p key={String(p.dataKey)} className="flex items-center gap-2"><span aria-hidden className="size-2 rounded-xs" style={{ background: p.color }} />{p.name}<span className="tnum ml-auto pl-4 font-medium">{format ? format(Number(p.value)) : Number(p.value).toLocaleString("en-US")}</span></p>
      ))}
    </div>
  );
}
