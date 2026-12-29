import { TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import type { Plugin } from "@/api/plugins";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";
import { STATUS } from "./words";

export function Tag({ children, className }: { children: ReactNode; className?: string }) {
  return <span className={cn("inline-flex shrink-0 items-center rounded-full bg-hover px-2 py-0.5 text-2xs font-medium text-ink", className)}>{children}</span>;
}
export const StatusTag = ({ status }: { status: Plugin["status"] }) => <Tag className={STATUS[status].tone}>{STATUS[status].label}</Tag>;

export const ToolTag = ({ readOnly }: { readOnly: boolean }) => <Tag className={readOnly ? undefined : "bg-warn-soft"}>{readOnly ? tx("Read-only (author's claim)") : tx("Can change things")}</Tag>;

export function Warn({ children, alert, className }: { children: ReactNode; alert?: boolean; className?: string }) {
  return (
    <div role={alert ? "alert" : "note"} className={cn("flex items-start gap-2 rounded-md px-3 py-2 text-sm text-ink [overflow-wrap:anywhere]", alert ? "bg-err-soft" : "bg-warn-soft", className)}>
      <TriangleAlert aria-hidden className={cn("mt-0.5 size-3.5 shrink-0", alert ? "text-err" : "text-warn")} />
      <div className="min-w-0">{children}</div>
    </div>
  );
}
