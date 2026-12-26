import { flexRender, getCoreRowModel, useReactTable, type ColumnDef } from "@tanstack/react-table";
import { useVirtualizer } from "@tanstack/react-virtual";
import { useEffect, useMemo, useRef, type ReactNode } from "react";
import { cn } from "@/lib/cn";
import { plural } from "@/lib/format";
import { tx } from "@/lib/i18n";
import { useListKeys } from "@/lib/hooks";
import type { Paged } from "@/api/queries";
import { ErrorState, RowSkeleton } from "./states";

declare module "@tanstack/react-table" {
  // eslint-disable-next-line @typescript-eslint/no-unused-vars
  interface ColumnMeta<TData, TValue> {
    /** Minimum width of the table container, in px, at which the column is shown. */
    from?: number;
    align?: "right";
    grow?: number;
  }
}

type GroupRow = { group: string; label: ReactNode; count: number };

/**
 * Virtualized rows on a CSS grid. The first column is the row's own label and stays readable at
 * any width; others drop out by container width through `meta.from`.
 */
export function DataTable<T extends { id: string }>({
  columns, paged, rows, onOpen, empty, rowHeight = 32, selectedId, groupBy, label, className,
}: {
  columns: ColumnDef<T>[];
  paged?: Paged<T>;
  rows: T[];
  onOpen?: (row: T) => void;
  empty: ReactNode;
  rowHeight?: number;
  selectedId?: string;
  groupBy?: (row: T) => { id: string; label: ReactNode; order?: number };
  label: string;
  className?: string;
}) {
  const scroll = useRef<HTMLDivElement>(null);
  const table = useReactTable({ data: rows, columns, getCoreRowModel: getCoreRowModel(), getRowId: (r) => r.id });
  const model = table.getRowModel().rows;

  const list = useMemo(() => {
    if (!groupBy) return model;
    const groups = new Map<string, { label: ReactNode; order: number; rows: typeof model }>();
    for (const r of model) {
      const g = groupBy(r.original);
      const cur = groups.get(g.id) ?? { label: g.label, order: g.order ?? 0, rows: [] };
      cur.rows.push(r);
      groups.set(g.id, cur);
    }
    return [...groups.entries()].sort((a, b) => a[1].order - b[1].order).flatMap(([id, g]) => [{ group: id, label: g.label, count: g.rows.length } satisfies GroupRow, ...g.rows]);
  }, [model, groupBy]);
  const rowAt = useMemo(() => list.flatMap((r, i) => ("group" in r ? [] : [i])), [list]);

  const v = useVirtualizer({ count: list.length, getScrollElement: () => scroll.current, estimateSize: () => rowHeight, overscan: 12, initialRect: { width: 1000, height: 640 } });
  const [active, setActive] = useListKeys(
    rowAt.length,
    (i) => {
      const r = list[rowAt[i] ?? -1];
      if (r && !("group" in r)) onOpen?.(r.original);
    },
    (i) => v.scrollToIndex(rowAt[i] ?? 0),
  );

  const { hasNextPage, isFetchingNextPage, fetchNextPage } = paged ?? {};
  const vItems = v.getVirtualItems();
  const lastIndex = vItems[vItems.length - 1]?.index ?? 0;
  useEffect(() => {
    if (hasNextPage && !isFetchingNextPage && lastIndex >= list.length - 20) void fetchNextPage?.();
  }, [hasNextPage, isFetchingNextPage, fetchNextPage, lastIndex, list.length]);

  if (paged && !paged.data) return paged.error ? <ErrorState error={paged.error} retry={() => void paged.refetch()} /> : <RowSkeleton rows={12} />;
  if (!rows.length) return <>{empty}</>;

  const headers = table.getHeaderGroups()[0]?.headers ?? [];

  return (
    <div className={cn("@container flex min-h-0 flex-1 flex-col", className)}>
      <div ref={scroll} role="table" aria-label={label} aria-rowcount={rows.length} className="min-h-0 flex-1 overflow-auto">
        <div role="row" className="sticky top-0 z-10 flex h-7 items-center border-b bg-surface px-3 text-xs text-ink-3">
          {headers.map((h) => (
            <div key={h.id} role="columnheader" style={cellStyle(h.column.columnDef, h.getSize())} className={cn("min-w-0 items-center pr-3", FROM[h.column.columnDef.meta?.from ?? 0] ?? "flex", h.column.columnDef.meta?.align === "right" && "justify-end")}>
              <span className="truncate">{flexRender(h.column.columnDef.header, h.getContext())}</span>
            </div>
          ))}
        </div>
        <div className="relative" style={{ height: v.getTotalSize() }}>
          {vItems.map((item) => {
            const r = list[item.index];
            if (!r) return null;
            const pos = { height: item.size, transform: `translateY(${item.start}px)` };
            if ("group" in r) {
              return (
                <div key={`g-${r.group}`} role="row" style={pos} className="absolute inset-x-0 flex items-center gap-2 border-b bg-bg px-3 text-sm font-medium">
                  <span role="cell">{r.label}</span><span className="tnum text-xs font-normal text-ink-3">{r.count}</span>
                </div>
              );
            }
            const isActive = rowAt[active] === item.index;
            return (
              <div
                key={r.id}
                role="row"
                aria-selected={r.id === selectedId || undefined}
                data-active={isActive || undefined}
                onClick={(e) => {
                  if ((e.target as HTMLElement).closest("a,button,input,[role=checkbox]")) return;
                  setActive(rowAt.indexOf(item.index));
                  onOpen?.(r.original);
                }}
                style={pos}
                className={cn(
                  "absolute inset-x-0 flex items-center border-b px-3 hover:bg-hover data-active:shadow-[inset_2px_0_0_var(--accent)] data-active:bg-hover aria-selected:bg-selected",
                  onOpen && "cursor-pointer",
                )}
              >
                {r.getVisibleCells().map((c) => (
                  <div key={c.id} role="cell" style={cellStyle(c.column.columnDef, c.column.getSize())} className={cn("min-w-0 items-center gap-1.5 overflow-hidden pr-3", FROM[c.column.columnDef.meta?.from ?? 0] ?? "flex", c.column.columnDef.meta?.align === "right" && "justify-end")}>
                    {flexRender(c.column.columnDef.cell, c.getContext())}
                  </div>
                ))}
              </div>
            );
          })}
        </div>
        {isFetchingNextPage && <RowSkeleton rows={2} />}
      </div>
      <div className="flex h-7 shrink-0 items-center gap-2 border-t bg-surface px-3 text-xs text-ink-3">
        <span className="tnum">{plural(rows.length, "row")}{hasNextPage && ` · ${tx("more below")}`}</span>
      </div>
    </div>
  );
}

function cellStyle(def: { meta?: { grow?: number } }, size: number) {
  return { flex: `${def.meta?.grow ?? 0} ${def.meta?.grow ? 1 : 0} ${size}px` };
}

// Written out, because Tailwind only finds complete class names.
const FROM: Record<number, string> = {
  0: "flex",
  560: "hidden @min-[560px]:flex",
  700: "hidden @min-[700px]:flex",
  860: "hidden @min-[860px]:flex",
  1000: "hidden @min-[1000px]:flex",
  1150: "hidden @min-[1150px]:flex",
};
