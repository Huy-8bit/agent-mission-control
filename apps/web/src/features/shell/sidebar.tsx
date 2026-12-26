import { PanelLeftClose, PanelLeftOpen, type LucideIcon } from "lucide-react";
import { Link, useLocation } from "react-router";
import type { ReactNode } from "react";
import { useInbox } from "@/api/queries";
import type { NavItem } from "@/lib/nav";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";
import { areaOf, NAV, NAV_MORE, useTo, useWhere } from "@/lib/nav";
import { useUi } from "@/stores/ui";
import { needsYou } from "../inbox/kinds";

export function Sidebar() {
  const { sidebarCollapsed: rail, toggleSidebar } = useUi();
  const to = useTo();
  const { pathname } = useLocation();
  const waiting = needsYou(useInbox(useWhere()).data ?? []).length;
  const area = areaOf(pathname);
  // Narrow windows always get the icon rail; the toggle only matters where there is room for labels.
  const wide = rail ? "hidden" : "hidden lg:block";
  const row = (p: { key: string; href: string; label: string; icon: LucideIcon; hint?: string; quiet?: boolean; state?: "page" | "inside"; badge?: ReactNode }) => (
    <Tip key={p.key} side="right" content={<span>{p.label}{p.hint && <kbd className="ml-2 font-mono text-2xs text-ink-3">{p.hint}</kbd>}</span>}>
      <Link to={p.href} aria-current={p.state === "page" ? "page" : p.state ? "true" : undefined}
        className={cn("relative flex shrink-0 items-center gap-2.5 rounded-md px-2 hover:bg-hover hover:text-ink", p.quiet ? "h-7 text-sm text-ink-3" : "h-8 text-ink-2", p.state && "bg-selected font-medium text-ink before:absolute before:inset-y-1.5 before:-left-2 before:w-0.5 before:rounded-full before:bg-ink")}>
        <p.icon className={cn("size-4 shrink-0", p.state && "text-ink")} strokeWidth={1.75} aria-hidden />
        <span className={cn("min-w-0 flex-1 truncate", wide)}>{p.label}</span>
        <span className={cn("sr-only", !rail && "lg:hidden")}>{p.label}</span>
        {p.badge}
      </Link>
    </Tip>
  );
  const entry = (i: NavItem, quiet?: boolean) => row({
    key: i.path, href: to(i.path), label: i.label, icon: i.icon, hint: `g ${i.key}`, quiet,
    state: pathname === i.path ? "page" : area === i.path ? "inside" : undefined,
    badge: i.path === "/overview" && waiting > 0 && (
      <span className={cn("tnum absolute top-0.5 right-0.5 flex h-3.5 min-w-3.5 items-center justify-center rounded-full bg-warn px-1 text-[9px] font-semibold text-bg", !rail && "lg:static lg:h-4.5 lg:min-w-4.5 lg:text-2xs")}>
        {waiting > 99 ? "99+" : waiting}<span className="sr-only"> {tx("waiting for you")}</span>
      </span>
    ),
  });
  return (
    <nav aria-label={tx("Main")} className={cn("flex w-12 shrink-0 flex-col border-r bg-surface", !rail && "lg:w-54")}>
      <Link to={to("/overview")} aria-label={tx("Mission Control, overview")} className="flex h-12 shrink-0 items-center gap-2.5 px-4 font-semibold">
        <img src="/favicon.svg" alt="" className="size-4 shrink-0" /><span className={cn("truncate", wide)}>Mission Control</span>
      </Link>
      <div className="flex min-h-0 flex-1 flex-col gap-0.5 overflow-x-hidden overflow-y-auto px-2 pt-2 pb-2">
        {NAV.map((i) => entry(i))}
        <div className="mt-auto flex flex-col gap-0.5 border-t pt-2">{NAV_MORE.map((i) => entry(i, true))}</div>
      </div>
      <div className="hidden border-t p-2 lg:block">
        <Button variant="ghost" className={cn("w-full", rail ? "px-0" : "justify-start")} onClick={toggleSidebar} aria-label={rail ? tx("Expand sidebar") : tx("Collapse sidebar")} aria-expanded={!rail}>{rail ? <PanelLeftOpen /> : <><PanelLeftClose />{tx("Collapse")}</>}</Button>
      </div>
    </nav>
  );
}
