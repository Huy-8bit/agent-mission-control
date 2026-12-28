import { Archive, ArrowLeftRight, Bell, Boxes, HeartPulse, KeyRound, Layers, MailWarning, Palette, Play, Plug, ScrollText, Server, type LucideIcon } from "lucide-react";
import type { ReactNode } from "react";
import { Link, useLocation } from "react-router";
import { Page } from "@/components/layout";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";
import { useTo, useWorkspaceFilter } from "@/lib/nav";

type Item = [path: string, label: string, hint: string, icon: LucideIcon];
const GROUPS: { label: string; items: Item[] }[] = [
  { label: tx("Workspace"), items: [["/workspace", tx("This workspace"), tx("What it holds and how its tasks run"), Layers], ["/workspaces", tx("All workspaces"), tx("Keep separate work apart"), Boxes]] },
  { label: tx("Connections"), items: [["/integrations", tx("Integrations"), tx("Your AI tools"), Plug], ["/settings/machines", tx("Machines"), tx("Run agents, sleep or shut down"), Server], ["/settings/tokens", tx("Tokens"), tx("Keys for signing in and connecting"), KeyRound]] },
  { label: tx("Interface"), items: [["/settings/appearance", tx("Appearance"), tx("Colours, spacing and language"), Palette], ["/settings/notifications", tx("Notifications"), tx("What you are told about"), Bell]] },
  { label: tx("Running and data"), items: [["/settings/execution", tx("Execution"), tx("How many tasks run and how long they wait"), Play], ["/settings/retention", tx("Retention"), tx("How long history is kept"), Archive], ["/transfer", tx("Export and import"), tx("Move the setup to another machine"), ArrowLeftRight]] },
  { label: tx("Troubleshooting"), items: [["/settings/system", tx("System health"), tx("Is everything working? Updates"), HeartPulse], ["/settings/audit", tx("Audit log"), tx("Who changed what"), ScrollText], ["/settings/dead-letters", tx("Dead letters"), tx("Data that could not be saved"), MailWarning]] },
];

/** Everything that is set up once and rarely looked at. */
export function SettingsFrame({ children }: { children: ReactNode }) {
  const { pathname } = useLocation();
  const to = useTo();
  const chosen = useWorkspaceFilter();
  const at = pathname === "/settings" ? "/settings/appearance" : pathname;
  return (
    <div className="flex h-full min-h-0 max-md:flex-col">
      <nav aria-label={tx("Settings")} className="relative flex w-64 shrink-0 flex-col gap-4 overflow-y-auto border-r bg-surface p-3 max-md:w-full max-md:flex-row max-md:gap-2 max-md:overflow-x-auto max-md:border-r-0 max-md:border-b">
        {GROUPS.map((g) => (
          <div key={g.label} role="group" aria-label={g.label} className="flex shrink-0 flex-col gap-px max-md:flex-row">
            <p className="px-2.5 pb-1 text-xs font-medium text-ink-3 max-md:sr-only">{g.label}</p>
            {g.items.filter(([p]) => p !== "/workspace" || chosen).map(([p, label, hint, Icon]) => (
              <Link key={p} to={to(p)} aria-label={label} title={hint} aria-current={at === p ? "page" : undefined} className={cn("flex shrink-0 items-start gap-2.5 rounded-md px-2.5 py-1.5 text-ink-2 hover:bg-hover hover:text-ink max-md:items-center", at === p && "bg-selected font-medium text-ink")}>
                <Icon className="mt-0.5 size-4 shrink-0 max-md:mt-0" strokeWidth={1.75} aria-hidden />
                <span className="min-w-0"><span className="block whitespace-nowrap">{label}</span><span className="block text-xs font-normal text-ink-3 max-md:hidden">{hint}</span></span>
              </Link>
            ))}
          </div>
        ))}
      </nav>
      <div className="min-h-0 min-w-0 flex-1"><Page>{children}</Page></div>
    </div>
  );
}
