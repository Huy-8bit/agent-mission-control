import { ChevronDown } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { Tab, TabsList } from "@/components/ui/controls";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";

export type StripItem<V extends string> = { value: V; label: ReactNode; count?: number; /** Stays in the strip however narrow it is. */ keep?: boolean };

const GAP = 16, PADDING = 40; // gap-4 and px-5 of TabsList

/** Which tabs stand in the strip: those that are kept, the chosen one, and then as many of the others as fit, in their order. */
export function fitting<V extends string>(items: readonly StripItem<V>[], widths: readonly number[], room: number, menu: number, chosen: V): Set<V> {
  const all = new Set(items.map((i) => i.value));
  if (!room || !widths.some((w) => w > 0)) return new Set(items.filter((i) => i.keep || i.value === chosen).map((i) => i.value));
  const cost = (i: number) => (widths[i] ?? 0) + GAP;
  if (items.reduce((n, _, i) => n + cost(i), PADDING - GAP) <= room) return all;
  const shown = new Set<V>();
  let used = PADDING - GAP + menu;
  items.forEach((x, i) => { if (x.keep || x.value === chosen) { shown.add(x.value); used += cost(i); } });
  for (const [i, x] of items.entries()) {
    if (shown.has(x.value)) continue;
    if (used + cost(i) > room) break;
    shown.add(x.value);
    used += cost(i);
  }
  return shown;
}

/**
 * The tabs of a page. All of them stand in the strip when there is room; what does not fit is in a
 * menu at the end. Must be inside `Tabs`.
 */
export function TabStrip<V extends string>({ items, value, onChange, menuLabel = tx("Details") }: { items: readonly StripItem<V>[]; value: V; onChange: (v: V) => void; menuLabel?: string }) {
  const box = useRef<HTMLDivElement>(null);
  const ghost = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState<{ room: number; menu: number; widths: number[] }>({ room: 0, menu: 0, widths: [] });
  useLayoutEffect(() => {
    const measure = () => {
      const parts = [...(ghost.current?.children ?? [])] as HTMLElement[];
      const next = { room: box.current?.clientWidth ?? 0, menu: parts.at(-1)?.offsetWidth ?? 0, widths: parts.slice(0, -1).map((x) => x.offsetWidth) };
      setSize((old) => (old.room === next.room && old.menu === next.menu && old.widths.join() === next.widths.join() ? old : next));
    };
    measure();
    const ro = new ResizeObserver(measure);
    if (box.current) ro.observe(box.current);
    // The labels change their width when the font has arrived or a count changes.
    if (ghost.current) ro.observe(ghost.current);
    return () => ro.disconnect();
  });
  const shown = fitting(items, size.widths, size.room, size.menu, value);
  const rest = items.filter((i) => !shown.has(i.value));
  // With many tabs the chosen one may still lie outside a very narrow strip.
  useEffect(() => { list.current?.querySelector("[data-state=active]")?.scrollIntoView?.({ block: "nearest", inline: "nearest" }); }, [value, size.room]);
  const count = (n: number | undefined) => !!n && <span className="tnum rounded-full bg-hover px-1.5 text-2xs font-medium text-ink-2">{n}</span>;
  const menuText = <><span className="max-sm:sr-only">{menuLabel}</span><ChevronDown /></>;
  return (
    <div ref={box} className="relative flex min-w-0 flex-1 items-stretch">
      {/* Only measured: every tab at its own width, with the weight of a chosen one. */}
      <div ref={ghost} aria-hidden className="invisible absolute top-0 left-0 flex h-0 w-max overflow-hidden whitespace-nowrap">
        {items.map((i) => <span key={i.value} className="flex shrink-0 items-center gap-1.5 font-semibold">{i.label}{count(i.count)}</span>)}
        <span className="inline-flex shrink-0 items-center gap-1.5 px-3 font-medium [&_svg]:size-4">{menuText}</span>
      </div>
      <TabsList ref={list} className={cn("min-w-0 border-b-0 max-sm:gap-3 max-sm:px-3", "flex-1")}>
        {items.filter((i) => shown.has(i.value)).map((i) => <Tab key={i.value} value={i.value} count={i.count}>{i.label}</Tab>)}
      </TabsList>
      {rest.length > 0 && (
        <Menu>
          <MenuTrigger asChild><Button variant="ghost" className="m-1 shrink-0">{menuText}</Button></MenuTrigger>
          <MenuContent align="end">
            {rest.map((i) => <MenuItem key={i.value} onSelect={() => onChange(i.value)}><span className="flex-1">{i.label}</span>{i.count ? <span className="tnum text-xs text-ink-3">{i.count}</span> : null}</MenuItem>)}
          </MenuContent>
        </Menu>
      )}
    </div>
  );
}
