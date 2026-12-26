import { ChevronRight, ServerOff } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import type { InboxItem, Task } from "@/api/types";
import { SimulatedBadge, Status } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { formatInt } from "@/lib/format";
import { useStored } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { gist, headline, KINDS, nextStep } from "../inbox/kinds";
import { usePlaces } from "../shell/place";

/** A part of the page. Without content it is one quiet line. */
export function Block({ title, count, note, empty, more, children }: { title: string; count: number | undefined; note?: string; empty: string; more?: ReactNode; children?: ReactNode }) {
  if (count === 0) return <section aria-label={title} className="flex flex-wrap items-baseline gap-x-2"><h2 className="font-semibold">{title}</h2><p className="text-ink-3">{empty}</p></section>;
  return (
    <section aria-label={title} className="min-w-0">
      <div className="mb-2 flex items-baseline gap-2"><h2 className="text-md font-semibold">{title}</h2>{count !== undefined && <span className="tnum text-ink-3">{formatInt(count)}</span>}{note && <span className="text-sm text-ink-3">{note}</span>}<span className="ml-auto text-sm">{more}</span></div>
      {children}
    </section>
  );
}

/** Something finished: one quiet line. */
export function DoneRow({ t, href, place }: { t: Task; href: string; place?: string | null }) {
  return (
    <li className="flex min-w-0 items-center gap-2.5 px-3 py-1.5 text-sm">
      <Status status={t.status} basis={t.status_basis} reason={t.status_reason} compact />
      <Link to={href} title={t.title} className="min-w-0 truncate hover:underline">{t.title}</Link>
      {t.simulated && <SimulatedBadge />}
      <span className="ml-auto flex shrink-0 items-center gap-3 text-ink-3">{place && <span className="max-w-40 truncate max-sm:hidden">{place}</span>}<RelTime at={t.completed_at ?? t.last_activity_at} className="tnum" /></span>
    </li>
  );
}

/** Something that waits for the person: what is asked, and the way to the place where it can be settled. */
export function NeedCard({ i, first }: { i: InboxItem; first: boolean }) {
  const to = useTo();
  const place = useWorkspaceOf()(i.workspace_id);
  const here = to("/inbox", { item: i.key });
  const title = headline(i), ask = gist(i);
  const Icon = KINDS[i.kind].icon;
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-3 rounded-lg border border-l-4 border-warn/40 border-l-warn bg-surface p-4">
      <Icon className="size-5 shrink-0 self-start text-warn" strokeWidth={1.75} aria-hidden />
      <div className="min-w-0 flex-1 basis-48">
        <p className="line-clamp-2 font-semibold [overflow-wrap:anywhere]"><Link to={i.work_id ? to(`/tasks/${i.work_id}`) : here} title={title} className="hover:underline">{title}</Link></p>
        <p className="mt-0.5 line-clamp-2 [overflow-wrap:anywhere]" title={ask}>{ask}</p>
        <p className="mt-0.5 flex gap-2 text-xs text-ink-3">{place && <span className="max-w-40 truncate">{place}</span>}<RelTime at={i.at} className="tnum" /></p>
      </div>
      <Button asChild variant={first ? "primary" : "default"} className="ml-auto"><Link to={here}>{nextStep(i)}</Link></Button>
    </li>
  );
}

/** The name of the workspace, on the page that shows all of them. */
export function useWorkspaceOf() {
  const places = usePlaces();
  const all = useTo()("/").includes("workspace=all");
  return (id: string | null) => (all ? places.workspace(id) : null);
}

/** Shown only while something is wrong. A machine is no task, so it is not in the number of things that need you. */
export function MachineTrouble({ items }: { items: InboxItem[] }) {
  const to = useTo();
  if (!items.length) return null;
  return (
    <ul className="space-y-1">{items.map((i) => (
      <li key={i.key} className="flex flex-wrap items-center gap-x-2 text-sm"><ServerOff className="size-4 text-warn" strokeWidth={1.75} aria-hidden />
        <span><span className="font-medium">{i.title}</span>: {gist(i).toLowerCase()} · <RelTime at={i.at} className="tnum text-ink-3" /></span>
        <Link to={to("/inbox", { item: i.key })} className="text-accent hover:underline">{tx("How to fix this")}</Link>
      </li>
    ))}</ul>
  );
}

/** Sessions that Mission Control only watches. They wait too, but nobody asked for anything, so they stay folded and are not counted above. */
export function OpenSessions({ tasks }: { tasks: Task[] }) {
  const to = useTo();
  const place = useWorkspaceOf();
  const [open, setOpen] = useStored("amc.overview.sessions", false);
  if (!tasks.length) return null;
  return (
    <div className="mt-2">
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="flex items-center gap-1 text-sm text-ink-3 hover:text-ink"><ChevronRight className={open ? "size-3.5 rotate-90" : "size-3.5"} aria-hidden />{tx("{0} open sessions wait for your next message", tasks.length)}</button>
      {open && <ul className="mt-1.5 divide-y overflow-hidden rounded-lg border bg-surface">{tasks.map((t) => <li key={t.id} className="flex items-center gap-3 px-4 py-2 text-sm"><Link to={to(`/tasks/${t.id}`)} title={t.title} className="min-w-0 flex-1 truncate hover:underline">{t.title}</Link><span className="shrink-0 text-ink-3">{place(t.workspace_id)}</span><RelTime at={t.last_activity_at} className="tnum shrink-0 text-ink-3" /></li>)}</ul>}
    </div>
  );
}
