import { Check, ChevronDown, ListChecks, X } from "lucide-react";
import type { ReactNode } from "react";
import { useTaskViews, type Where } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { formatInt } from "@/lib/format";
import { useFilters } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { GROUPS, OTHER, type Show } from "./groups";

type Choice = { value: string; label: string; icon: ReactNode };
/** The lists, views and filters that are needed now and then. What is chosen here also shows in the bar, so it is never on unnoticed. */
export function More({ show, onShow, layouts, layout, onLayout, params, where, selecting, onSelecting, children }: {
  show: Show; onShow: (v: Show) => void; layouts: Choice[]; layout: string; onLayout: (v: string) => void; params: string[]; where: Where; selecting: boolean; onSelecting?: (v: boolean) => void; children: ReactNode;
}) {
  const { get, set } = useFilters();
  const counts = useTaskViews(where).data;
  const on = params.filter((p) => get(p)).length;
  const part = (title: string, body: ReactNode) => <section aria-label={title}><h3 className="px-2 pb-1 text-xs text-ink-3">{title}</h3>{body}</section>;
  const row = (key: string, chosen: boolean, label: ReactNode, onClick: () => void, end?: ReactNode, help?: string) => (
    <button key={key} type="button" aria-pressed={chosen} title={help} onClick={onClick} className={cn("flex h-7 w-full items-center gap-2 rounded-md px-2 text-left hover:bg-hover [&_svg]:size-3.5 [&_svg]:text-ink-3", chosen && "font-medium")}>{label}<span className="tnum ml-auto flex items-center gap-1.5 text-xs text-ink-3">{end}{chosen && <Check aria-hidden />}</span></button>
  );
  return (
    <Popover>
      <PopoverTrigger asChild><Button className="bg-surface font-normal">{tx("More")}{on > 0 && <span className="tnum rounded-full bg-ink-2 px-1.5 text-2xs font-semibold text-bg">{on}</span>}<ChevronDown className="text-ink-3" /></Button></PopoverTrigger>
      <PopoverContent align="end" className="max-h-[min(640px,var(--radix-popover-content-available-height))] w-72 space-y-3 overflow-y-auto p-2">
        {onSelecting && row("select", selecting, <><ListChecks />{tx("Select several")}</>, () => onSelecting(!selecting))}
        {part(tx("Filter"), <div className="flex flex-col gap-1.5 px-1 [&_button]:w-full [&_button]:max-w-none [&_button]:justify-start [&_button>svg:last-child:not(:first-child)]:ml-auto">{children}{on > 0 && <Button variant="ghost" size="sm" onClick={() => set(Object.fromEntries(params.map((p) => [p, undefined])))}><X />{tx("Clear all filters")}</Button>}</div>)}
        {part(tx("Other lists"), OTHER.map((id) => row(id, show === id, GROUPS[id].label, () => onShow(id), id !== "all" && counts?.[id] !== undefined && formatInt(counts[id]), GROUPS[id].help)))}
        {part(tx("Other views"), layouts.map((l) => row(l.value, layout === l.value, <>{l.icon}{l.label}</>, () => onLayout(l.value))))}
      </PopoverContent>
    </Popover>
  );
}
