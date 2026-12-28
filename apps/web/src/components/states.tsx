import { CircleAlert, RefreshCw, type LucideIcon } from "lucide-react";
import type { ReactNode } from "react";
import { ApiError } from "@/api/client";
import { cn } from "@/lib/cn";
import { Button } from "./ui/button";
import { tx } from "@/lib/i18n";

export function Skeleton({ className }: { className?: string }) {
  return <div aria-hidden className={cn("rounded-md bg-line motion-safe:animate-pulse", className)} />;
}
const WIDTHS = ["w-2/5", "w-3/5", "w-1/3", "w-1/2", "w-2/3"];
export function RowSkeleton({ rows = 8, className }: { rows?: number; className?: string }) {
  return (
    <div role="status" aria-label={tx("Loading")} className={className}>
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="flex h-10 items-center gap-3 border-b px-3">
          <Skeleton className="size-3 rounded-full" />
          <Skeleton className={cn("h-2.5", WIDTHS[i % WIDTHS.length])} />
          <Skeleton className="ml-auto h-2.5 w-16" />
        </div>
      ))}
    </div>
  );
}

export function Empty({ icon: Icon, title, children, action, className }: { icon?: LucideIcon; title: string; children?: ReactNode; action?: ReactNode; className?: string }) {
  return (
    <div className={cn("flex flex-col items-center justify-center gap-1.5 px-6 py-10 text-center", className)}>
      {Icon && <span className="mb-1.5 flex size-12 items-center justify-center rounded-full bg-hover text-ink-2"><Icon className="size-6" strokeWidth={1.75} aria-hidden /></span>}
      <p className="text-md font-semibold">{title}</p>
      {children && <div className="max-w-[64ch] text-sm text-ink-3">{children}</div>}
      {action && <div className="mt-2.5 flex flex-wrap justify-center gap-2">{action}</div>}
    </div>
  );
}

export function ErrorState({ error, retry, className }: { error: unknown; retry?: () => void; className?: string }) {
  const e = error instanceof ApiError ? error : null;
  const title = e?.status === 404 ? tx("Not found") : e?.status === 403 ? tx("Not allowed") : e?.status === 0 ? tx("Server not reachable") : tx("Could not load this");
  return (
    <div role="alert" className={cn("flex flex-col items-center gap-1.5 px-6 py-10 text-center", className)}>
      <span className="mb-1.5 flex size-12 items-center justify-center rounded-full bg-err-soft text-err"><CircleAlert className="size-6" strokeWidth={1.75} aria-hidden /></span>
      <p className="text-md font-semibold">{title}</p>
      <p className="max-w-[64ch] text-sm break-words text-ink-3">
        {e?.status === 0 ? tx("Check that amc-server is running, then try again.") : error instanceof Error ? error.message : tx("Unexpected error.")}
      </p>
      {retry && <Button size="sm" className="mt-2" onClick={retry}><RefreshCw />{tx("Try again")}</Button>}
    </div>
  );
}

type Q<T> = { data: T | undefined; error: unknown; isPending: boolean; refetch: () => unknown };
/** Loading, error, then content. Data that is already on screen stays there when a refetch fails. */
export function Gate<T>({ q, skeleton, children }: { q: Q<T>; skeleton?: ReactNode; children: (data: T) => ReactNode }) {
  if (q.data !== undefined) return <>{children(q.data)}</>;
  if (q.error) return <ErrorState error={q.error} retry={() => void q.refetch()} />;
  return <>{skeleton ?? <RowSkeleton />}</>;
}
