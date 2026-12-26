import { useTaskViews, type Where } from "@/api/queries";
import { cn } from "@/lib/cn";
import { formatInt } from "@/lib/format";
import { tx } from "@/lib/i18n";
import { GROUPS, MAIN, type Show } from "./groups";

/** Which tasks are shown. The counts come from the same rules as the lists behind them. A list chosen under "More" is shown here while it is on. */
export function GroupBar({ value, onChange, where }: { value: Show; onChange: (v: Show) => void; where: Where }) {
  const counts = useTaskViews(where).data;
  return (
    <div role="group" aria-label={tx("Which tasks")} className="-ml-2.5 flex min-w-0 items-center gap-0.5 overflow-x-auto [scrollbar-width:none]">
      {(MAIN.includes(value) ? MAIN : [...MAIN, value]).map((id) => {
        const n = id === "all" ? undefined : counts?.[id];
        return (
          <button key={id} type="button" aria-pressed={value === id} title={GROUPS[id].help} onClick={() => onChange(id)}
            className={cn("flex h-7 shrink-0 items-center gap-1.5 rounded-md px-2.5 text-sm text-ink-2 hover:bg-hover hover:text-ink", value === id && "bg-selected font-medium text-ink")}>
            {GROUPS[id].label}{n !== undefined && <span className={cn("tnum text-xs font-normal", id === "attention" && n > 0 ? "text-warn" : "text-ink-3")}>{formatInt(n)}</span>}
          </button>
        );
      })}
    </div>
  );
}
