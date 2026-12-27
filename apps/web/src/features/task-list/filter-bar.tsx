import { ListFilter, X } from "lucide-react";
import type { ReactNode } from "react";
import { RANGES, useProviders, useRepositories } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/overlay";
import { useFilters } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { useWorkspaceFilter } from "@/lib/nav";
import { ORIGINS, statusMeta } from "@/lib/status";

/** What narrows the list. `group` only sorts it, so it is not one of them. */
export const FILTERS = ["status", "tag", "origin", "provider", "repository", "range"] as const;
type Param = (typeof FILTERS)[number];

export function FilterMenu({ children }: { children: ReactNode }) {
  const { get } = useFilters();
  const on = FILTERS.filter((p) => get(p)).length;
  return (
    <Popover>
      <PopoverTrigger asChild><Button className="bg-surface font-normal"><ListFilter className="text-ink-3" />{tx("Filter")}{on > 0 && <span className="tnum rounded-full bg-ink px-1.5 text-2xs font-semibold text-bg">{on}</span>}</Button></PopoverTrigger>
      <PopoverContent align="end" className="max-h-[var(--radix-popover-content-available-height)] w-64 overflow-y-auto p-2">
        <div className="flex flex-col gap-1.5 [&_button]:w-full [&_button]:max-w-none [&_button]:justify-start [&_button>svg:last-child:not(:first-child)]:ml-auto">{children}</div>
      </PopoverContent>
    </Popover>
  );
}

/** Every filter that is on, in words, each with its own way off. Nothing is shown while none is on. */
export function ActiveFilters() {
  const { get } = useFilters();
  if (!FILTERS.some((p) => get(p))) return null;
  return <Chips />;
}

function Chips() {
  const { get, set } = useFilters();
  const providers = useProviders().data;
  const repositories = useRepositories(useWorkspaceFilter()).data;
  const names: Record<Param, [string, (v: string) => string]> = {
    status: [tx("Status"), (v) => statusMeta(v).exact],
    tag: [tx("Tag"), (v) => v],
    origin: [tx("Origin"), (v) => ORIGINS[v]?.label ?? v],
    provider: [tx("Provider"), (v) => providers?.find((p) => p.descriptor.id === v)?.descriptor.name ?? v],
    repository: [tx("Repository"), (v) => repositories?.find((r) => r.id === v)?.name ?? v],
    range: [tx("Time range"), (v) => RANGES.find((r) => r.id === v)?.label ?? v],
  };
  return (
    <div role="group" aria-label={tx("Active filters")} className="flex basis-full flex-wrap items-center gap-1.5">
      {FILTERS.flatMap((p) => {
        const value = get(p);
        if (!value) return [];
        const [label, word] = names[p];
        const text = `${label}: ${value.split(",").map(word).join(", ")}`;
        return [<button key={p} type="button" title={tx("Remove this filter")} onClick={() => set({ [p]: undefined })} className="inline-flex h-7 max-w-full items-center gap-1.5 rounded-full border border-line-strong bg-surface pr-2 pl-3 text-sm hover:bg-hover"><span className="truncate">{text}</span><X className="size-3.5 shrink-0 text-ink-3" aria-hidden /><span className="sr-only">({tx("Remove this filter")})</span></button>];
      })}
      <Button variant="ghost" size="sm" onClick={() => set(Object.fromEntries(FILTERS.map((p) => [p, undefined])))}>{tx("Clear all filters")}</Button>
    </div>
  );
}
