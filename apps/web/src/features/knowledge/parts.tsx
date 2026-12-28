import { CircleAlert, CircleCheck, CircleDashed, CircleHelp, EyeOff, type LucideIcon } from "lucide-react";
import { useState, type ReactNode } from "react";
import type { Check, Excluded } from "@/api/knowledge";
import { errorText } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { tr, tx } from "@/lib/i18n";
import { reasonText, STATE } from "./words";

const LOOK: Record<Check["status"], [LucideIcon, string]> = {
  ok: [CircleCheck, "bg-ok-soft text-ok"], missing: [CircleAlert, "bg-err-soft text-err"], outside: [CircleAlert, "bg-err-soft text-err"],
  unreadable: [CircleAlert, "bg-err-soft text-err"], empty: [CircleDashed, "bg-warn-soft text-warn"], secret: [EyeOff, "bg-warn-soft text-warn"],
};

export function Tag({ children, className }: { children: ReactNode; className?: string }) {
  return <span className={cn("inline-flex max-w-full items-center gap-1 rounded-full bg-hover px-2 text-2xs font-medium text-ink-2 [overflow-wrap:anywhere] [&_svg]:size-3 [&_svg]:shrink-0", className)}>{children}</span>;
}

export function StateTag({ check }: { check: Check | null | undefined }) {
  if (!check) return <Tag><CircleHelp aria-hidden />{tx("Not checked yet")}</Tag>;
  const [Icon, tone] = LOOK[check.status];
  return <Tag className={tone}><Icon aria-hidden />{STATE[check.status]}</Tag>;
}

export function Alert({ children }: { children: ReactNode }) {
  return <p role="alert" className="flex items-start gap-2 rounded-md bg-err-soft px-3 py-2 text-sm text-ink [overflow-wrap:anywhere] [&_svg]:mt-0.5 [&_svg]:size-3.5 [&_svg]:shrink-0 [&_svg]:text-err"><CircleAlert aria-hidden /><span className="min-w-0">{children}</span></p>;
}

export type Paged<T> = { rows: T[]; total: number; left: boolean; busy?: boolean; error?: unknown; more: () => void };

/** A long list that is here as a whole, shown a page at a time. */
export function usePage<T>(all: T[], size = 200): Paged<T> {
  const [n, setN] = useState(size);
  return { rows: all.slice(0, n), total: all.length, left: all.length > n, more: () => setN((x) => x + size) };
}

export function More({ list }: { list: Paged<unknown> }) {
  if (!list.left && !list.error) return null;
  return (
    <div className="space-y-2 border-t px-3 py-1.5">
      {!!list.error && <Alert>{errorText(list.error)}</Alert>}
      <p className="flex flex-wrap items-center gap-2 text-sm text-ink-3">
        <span className="tnum">{tx("Showing {0} of {1}", list.rows.length, list.total)}</span>
        <Button size="sm" disabled={list.busy} onClick={list.more}>{list.busy ? tx("Loading") : tx("Show more")}</Button>
      </p>
    </div>
  );
}

/** What did not go along, and why. */
export function LeftOutList({ list, title }: { list: Paged<Excluded | { path: string; reason: string | null; detail?: string | null }>; title: string }) {
  if (!list.total) return null;
  return (
    <section aria-label={title} className="rounded-md border">
      <h3 className="border-b bg-warn-soft px-3 py-1.5 text-sm font-semibold">{title} ({list.total})</h3>
      <ul className="max-h-[40vh] divide-y overflow-y-auto">
        {list.rows.map((x, i) => (
          <li key={i} className="px-3 py-1.5 text-sm">
            <p className="mono [overflow-wrap:anywhere]">{x.path}</p>
            <p className="text-ink-2">{reasonText(x.reason ?? "")}{x.detail && <span className="text-ink-3"> ({tr(x.detail)})</span>}</p>
          </li>
        ))}
      </ul>
      <More list={list} />
    </section>
  );
}

export function LeftOut({ excluded, title }: { excluded: Excluded[]; title: string }) {
  return <LeftOutList list={usePage(excluded)} title={title} />;
}
