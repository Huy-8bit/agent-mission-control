import { CircleCheck, Hand, Layers, LoaderCircle, type LucideIcon } from "lucide-react";
import { useTaskViews, type Where } from "@/api/queries";
import { cn } from "@/lib/cn";
import { formatInt } from "@/lib/format";
import { tx } from "@/lib/i18n";
import { GROUPS, MAIN, type Show } from "./groups";

const ICONS: Partial<Record<Show, LucideIcon>> = { attention: Hand, running: LoaderCircle, recent: CircleCheck, tracked: Layers };

/** Which tasks are shown. The counts come from the same rules as the lists behind them. A list chosen under "More" is shown here while it is on. */
export function GroupBar({ value, onChange, where }: { value: Show; onChange: (v: Show) => void; where: Where }) {
  const counts = useTaskViews(where).data;
  return (
    <div role="group" aria-label={tx("Which tasks")} className="flex max-w-full min-w-0 items-center gap-1 overflow-x-auto rounded-xl border bg-surface p-1 [scrollbar-width:none] max-sm:w-full max-sm:flex-wrap">
      {(MAIN.includes(value) ? MAIN : [...MAIN, value]).map((id) => {
        const n = id === "all" ? undefined : counts?.[id];
        const Icon = ICONS[id];
        return (
          <button key={id} type="button" aria-pressed={value === id} title={GROUPS[id].help} onClick={() => onChange(id)}
            className={cn("flex h-8 shrink-0 items-center gap-1.5 rounded-lg px-3 text-sm text-ink-2 hover:bg-hover hover:text-ink max-sm:px-2", value === id && "bg-selected font-medium text-ink")}>
            {Icon && <Icon className={cn("size-4 max-sm:hidden", id === "attention" && n ? "text-warn" : "text-ink-3")} aria-hidden />}{GROUPS[id].label}{n !== undefined && <span className={cn("tnum text-xs font-normal", id === "attention" && n > 0 ? "text-warn" : "text-ink-3")}>{formatInt(n)}</span>}
          </button>
        );
      })}
    </div>
  );
}
