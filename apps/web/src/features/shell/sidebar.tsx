import { Menu as MenuIcon, PanelLeftClose, PanelLeftOpen, Plus } from "lucide-react";
import { useSyncExternalStore, type ReactNode } from "react";
import { Link, useLocation } from "react-router";
import { useInbox, useIsAdmin, useTaskViews } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { Menu, MenuContent, MenuItem, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";
import { areaOf, NAV, NAV_GROUPS, NAV_MORE, NAV_TEAM, useTo, useWhere, type NavItem } from "@/lib/nav";
import { useUi } from "@/stores/ui";
import { needsYou } from "../inbox/kinds";

const PHONE = "(max-width: 767px)";
const watchPhone = (changed: () => void) => {
  const q = window.matchMedia(PHONE);
  q.addEventListener("change", changed);
  return () => q.removeEventListener("change", changed);
};
/** A phone gets the bar at the bottom in place of the sidebar. Only one of the two is on the page. */
export const usePhone = () => useSyncExternalStore(watchPhone, () => window.matchMedia(PHONE).matches);

/** What both navigations know: what waits, what runs and where one is. */
function useNav() {
  const where = useWhere();
  const to = useTo();
  const { pathname } = useLocation();
  const waiting = needsYou(useInbox(where).data ?? []).length;
  const running = useTaskViews(where).data?.running ?? 0;
  const area = areaOf(pathname);
  return {
    to, pathname,
    state: (i: NavItem): "page" | "inside" | undefined => (pathname === i.path ? "page" : area === i.path ? "inside" : undefined),
    badge: (path: string) => (path === "/overview" && waiting > 0 ? { n: waiting, tone: "bg-warn text-bg", words: tx("waiting for you") }
      : path === "/tasks" && running > 0 ? { n: running, tone: "bg-run-soft text-run", words: tx("running") } : null),
  };
}
const current = (state: "page" | "inside" | undefined) => (state === "page" ? "page" : state ? "true" : undefined);

function Count({ badge, className }: { badge: { n: number; tone: string; words: string } | null; className?: string }) {
  if (!badge) return null;
  return (
    <span className={cn("tnum flex h-4.5 min-w-4.5 items-center justify-center rounded-full px-1 text-2xs font-semibold", badge.tone, className)}>
      {badge.n > 99 ? "99+" : badge.n}<span className="sr-only"> {badge.words}</span>
    </span>
  );
}

export function Sidebar() {
  const { sidebarCollapsed: rail, toggleSidebar, openCreateTask } = useUi();
  const admin = useIsAdmin();
  const nav = useNav();
  // Narrow windows always get the icon rail; the toggle only matters where there is room for labels.
  const label = rail ? "sr-only" : "max-lg:sr-only";
  const row = (i: NavItem, quiet: boolean) => {
    const state = nav.state(i);
    return (
      <Tip key={i.path} side="right" content={<span>{i.label}<kbd className="ml-2 font-mono text-2xs text-ink-3">g {i.key}</kbd></span>}>
        <Link to={nav.to(i.path)} aria-current={current(state)}
          className={cn("relative flex shrink-0 items-center gap-3 rounded-lg px-2 hover:bg-hover hover:text-ink", quiet ? "h-8 text-sm text-ink-2" : "h-9 font-medium text-ink-2", state && "bg-selected font-semibold text-ink hover:bg-selected")}>
          <i.icon className={cn("size-4.5 shrink-0", state && "text-ink")} strokeWidth={state ? 2.25 : 1.75} aria-hidden />
          <span className={cn("min-w-0 flex-1 truncate", label)}>{i.label}</span>
          <Count badge={nav.badge(i.path)} className={cn("absolute -top-0.5 -right-0.5", !rail && "lg:static")} />
        </Link>
      </Tip>
    );
  };
  return (
    <nav aria-label={tx("Main")} className={cn("flex w-14 shrink-0 flex-col border-r bg-surface", !rail && "lg:w-60")}>
      <Link to={nav.to("/overview")} aria-label={tx("Mission Control, overview")} className={cn("flex h-14 shrink-0 items-center justify-center gap-2.5 px-3 font-bold", !rail && "lg:justify-start lg:px-4")}>
        <img src="/favicon.svg" alt="" className="size-6 shrink-0" /><span className={cn("truncate", rail ? "hidden" : "max-lg:hidden")}>Mission Control</span>
      </Link>
      <div className="flex min-h-0 flex-1 flex-col gap-0.5 overflow-x-hidden overflow-y-auto px-2 pt-1 pb-2">
        {admin && (
          <Tip side="right" content={<span>{tx("New task")}<kbd className="ml-2 font-mono text-2xs text-ink-3">n</kbd></span>}>
            <Button variant="primary" size="lg" className={cn("mb-1 h-10 w-full px-0", !rail && "lg:px-3")} onClick={() => openCreateTask()}><Plus /><span className={label}>{tx("New task")}</span></Button>
          </Tip>
        )}
        {NAV_GROUPS.map((g, n) => (
          <div key={g.label ?? n} role="group" aria-label={g.label} className={cn("flex flex-col gap-0.5", !g.label && "mt-auto border-t pt-2")}>
            {g.label && (
              <>
                <p aria-hidden className={cn("px-2 pt-3 pb-1 text-2xs font-semibold tracking-wider text-ink-3 uppercase", rail ? "hidden" : "max-lg:hidden")}>{g.label}</p>
                <span aria-hidden className={cn("mx-2 my-1.5 border-t", !rail && "lg:hidden")} />
              </>
            )}
            {g.items.map((i) => row(i, !g.label))}
          </div>
        ))}
      </div>
      <div className="hidden border-t p-2 lg:block">
        <Button variant="ghost" className={cn("w-full", rail ? "px-0" : "justify-start")} onClick={toggleSidebar} aria-label={rail ? tx("Expand sidebar") : tx("Collapse sidebar")} aria-expanded={!rail}>{rail ? <PanelLeftOpen /> : <><PanelLeftClose />{tx("Collapse")}</>}</Button>
      </div>
    </nav>
  );
}

const TAB = "relative flex h-14 min-w-0 flex-col items-center justify-center gap-0.5 px-1 text-2xs font-medium text-ink-2";

/** The main places within reach of a thumb. The rest is in the menu. */
export function BottomBar() {
  const openCreateTask = useUi((s) => s.openCreateTask);
  const admin = useIsAdmin();
  const nav = useNav();
  const [today, tasks] = NAV as [NavItem, NavItem, NavItem];
  const team = { ...(NAV_TEAM[0] as NavItem), label: tx("AI team") };
  const rest = [[NAV[2] as NavItem, NAV_TEAM[1] as NavItem], NAV_MORE];
  const inMenu = rest.flat().some((i) => nav.state(i));
  const tab = (i: NavItem, content?: ReactNode) => {
    const state = nav.state(i);
    return (
      <Link key={i.path} to={nav.to(i.path)} aria-current={current(state)} className={cn(TAB, state && "font-semibold text-ink")}>
        <i.icon aria-hidden className="size-5" strokeWidth={state ? 2.25 : 1.75} />
        <span className="max-w-full truncate">{i.label}</span>
        {content}
        <Count badge={nav.badge(i.path)} className="absolute top-1 left-1/2 ml-1.5" />
      </Link>
    );
  };
  return (
    <nav aria-label={tx("Main")} className={cn("grid shrink-0 border-t bg-surface pb-[env(safe-area-inset-bottom)]", admin ? "grid-cols-5" : "grid-cols-4")}>
      {tab(today)}
      {tab(tasks)}
      {admin && (
        <button type="button" onClick={() => openCreateTask()} className={cn(TAB, "text-ink")}>
          <span className="flex h-7 w-11 items-center justify-center rounded-full bg-ink text-bg"><Plus aria-hidden className="size-5" /></span>
          <span className="max-w-full truncate">{tx("New task")}</span>
        </button>
      )}
      {tab(team)}
      <Menu>
        <MenuTrigger className={cn(TAB, inMenu && "font-semibold text-ink")}><MenuIcon aria-hidden className="size-5" /><span className="max-w-full truncate">{tx("Menu")}</span></MenuTrigger>
        <MenuContent side="top" align="end" className="w-56">
          {rest.map((g, n) => (
            <div key={n}>
              {n > 0 && <MenuSeparator />}
              {g.map((i) => <MenuItem key={i.path} asChild><Link to={nav.to(i.path)} aria-current={current(nav.state(i))} className={cn("min-h-10", nav.state(i) && "bg-selected font-semibold")}><i.icon aria-hidden />{i.label}</Link></MenuItem>)}
            </div>
          ))}
        </MenuContent>
      </Menu>
    </nav>
  );
}
