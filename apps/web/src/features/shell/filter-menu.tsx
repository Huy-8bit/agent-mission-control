import { ListFilter } from "lucide-react";
import type { ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/overlay";
import { useFilters } from "@/lib/hooks";
import { tx } from "@/lib/i18n";

/** The rarely used filters behind one button, which says how many of them are on. */
export function FilterMenu({ params, children }: { params: string[]; children: ReactNode }) {
  const { get, set } = useFilters();
  const on = params.filter((p) => get(p)).length;
  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button className="bg-surface font-normal"><ListFilter className="text-ink-3" />{tx("Filter")}{on > 0 && <span className="tnum rounded-full bg-accent px-1.5 text-2xs font-semibold text-accent-ink">{on}</span>}</Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-64 p-3">
        <div className="flex flex-col gap-2 [&_button]:w-full [&_button]:max-w-none [&_button]:justify-between">{children}</div>
        {on > 0 && <Button variant="ghost" size="sm" className="mt-2 w-full" onClick={() => set(Object.fromEntries(params.map((p) => [p, undefined])))}>{tx("Clear all filters")}</Button>}
      </PopoverContent>
    </Popover>
  );
}
