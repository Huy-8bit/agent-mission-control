import type { ReactNode } from "react";
import { Link, useLocation } from "react-router";
import { Page } from "@/components/layout";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";
import { useTo, useWorkspaceFilter } from "@/lib/nav";

const GROUPS: { label: string; items: [string, string][] }[] = [
  { label: tx("Workspace"), items: [["/workspace", tx("This workspace")], ["/workspaces", tx("All workspaces")]] },
  { label: tx("Connections"), items: [["/integrations", tx("Integrations")], ["/settings/machines", tx("Machines")], ["/settings/tokens", tx("Tokens")]] },
  { label: tx("Interface"), items: [["/settings/appearance", tx("Appearance")], ["/settings/notifications", tx("Notifications")]] },
  { label: tx("System"), items: [["/settings/execution", tx("Execution")], ["/settings/retention", tx("Retention")], ["/settings/system", tx("System health")], ["/settings/audit", tx("Audit log")], ["/settings/dead-letters", tx("Dead letters")]] },
];

/** Everything that is set up once and rarely looked at. */
export function SettingsFrame({ children }: { children: ReactNode }) {
  const { pathname } = useLocation();
  const to = useTo();
  const chosen = useWorkspaceFilter();
  const at = pathname === "/settings" ? "/settings/appearance" : pathname;
  return (
    <div className="flex h-full min-h-0 max-md:flex-col">
      <nav aria-label={tx("Settings")} className="flex w-50 shrink-0 flex-col gap-4 overflow-y-auto border-r bg-surface p-3 max-md:w-full max-md:flex-row max-md:gap-2 max-md:overflow-x-auto max-md:border-r-0 max-md:border-b">
        {GROUPS.map((g) => (
          <div key={g.label} role="group" aria-label={g.label} className="flex shrink-0 flex-col gap-px max-md:flex-row">
            <p className="px-2.5 pb-1 text-xs font-medium text-ink-3 max-md:sr-only">{g.label}</p>
            {g.items.filter(([p]) => p !== "/workspace" || chosen).map(([p, label]) => <Link key={p} to={to(p)} aria-current={at === p ? "page" : undefined} className={cn("flex h-7.5 shrink-0 items-center rounded-md px-2.5 text-ink-2 hover:bg-hover hover:text-ink", at === p && "bg-selected font-medium text-ink")}>{label}</Link>)}
          </div>
        ))}
      </nav>
      <div className="min-h-0 min-w-0 flex-1"><Page>{children}</Page></div>
    </div>
  );
}
