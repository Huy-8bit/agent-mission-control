import { Check, Ellipsis } from "lucide-react";
import { Link, useLocation } from "react-router";
import { Button } from "@/components/ui/button";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { cn } from "@/lib/cn";
import { useFilters } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { AREAS, areaOf, useTo, type NavItem } from "@/lib/nav";

/** The pages of one entry of the sidebar. Views for a closer look are behind "More". */
export function AreaNav() {
  const { pathname } = useLocation();
  const { get } = useFilters();
  const to = useTo();
  const area = AREAS[areaOf(pathname) ?? ""];
  if (!area) return null;
  const root = `/${pathname.split("/")[1] ?? ""}`;
  // A chosen task or session goes along from view to view.
  const scope = { session: get("session") ?? (root === "/sessions" ? pathname.split("/")[2] : undefined), task: get("task") };
  const href = (i: NavItem) => to(i.path, area.more.length ? scope : {});
  const extra = area.more.find((i) => i.path === root);
  const tab = (i: NavItem) => (
    <Link key={i.path} to={href(i)} aria-current={root === i.path ? "page" : undefined}
      className={cn("-mb-px flex h-10 shrink-0 items-center gap-1.5 border-b-2 border-transparent px-2.5 text-sm text-ink-2 hover:text-ink", root === i.path && "border-ink font-semibold text-ink")}><i.icon aria-hidden className={cn("size-4", root === i.path && "text-ink")} />{i.label}</Link>
  );
  return (
    <nav aria-label={area.label} className="flex shrink-0 items-center gap-1 overflow-x-auto border-b bg-surface px-3 [scrollbar-width:none]">
      {area.tabs.map(tab)}
      {extra && <><span aria-hidden className="mx-1 h-4 w-px shrink-0 bg-line-strong" />{tab(extra)}</>}
      {area.more.length > 0 && (
        <Menu>
          <MenuTrigger asChild><Button variant="ghost" size="sm" className="font-normal"><Ellipsis />{tx("More")}</Button></MenuTrigger>
          <MenuContent>{area.more.map((i) => <MenuItem key={i.path} asChild><Link to={href(i)}><i.icon /><span className="flex-1">{i.label}</span>{i === extra && <Check />}</Link></MenuItem>)}</MenuContent>
        </Menu>
      )}
    </nav>
  );
}
