import { ChevronRight, CircleCheck, Hand, LoaderCircle, type LucideIcon, ServerOff } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import type { InboxItem, Task } from "@/api/types";
import { RoleAvatar } from "@/components/role";
import { SimulatedBadge, Status } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { formatInt } from "@/lib/format";
import { useStored } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { TONE_SOFT, TONE_TEXT } from "@/lib/status";
import { gist, headline, KINDS, nextStep } from "../inbox/kinds";
import { usePlaces } from "../shell/place";
import { taskLine } from "../tasks/words";

/** A part of the page. Without content it is one quiet line. */
export function Block({ title, count, note, empty, more, children }: { title: string; count: number | undefined; note?: string; empty: string; more?: ReactNode; children?: ReactNode }) {
  if (count === 0) return <section aria-label={title} className="flex flex-wrap items-baseline gap-x-2"><h2 className="font-semibold">{title}</h2><p className="text-ink-3">{empty}</p></section>;
  return (
    <section aria-label={title} className="min-w-0">
      <div className="mb-2.5 flex items-baseline gap-2"><h2 className="text-lg font-semibold">{title}</h2>{count !== undefined && <span className="tnum text-ink-3">{formatInt(count)}</span>}{note && <span className="text-sm text-ink-3">{note}</span>}<span className="ml-auto text-sm">{more}</span></div>
      {children}
    </section>
  );
}

/** The three numbers of the day. Each leads to its list. A number that is not known yet is a dash. */
export function Counters({ waiting, running, done }: { waiting: number; running: number | undefined; done: number | undefined }) {
  const to = useTo();
  const tile = (path: string, label: string, n: number | undefined, Icon: LucideIcon, tint: string) => (
    <Link to={to(path)} className="group flex min-w-0 items-center gap-3 rounded-xl border bg-surface p-3 shadow-card hover:border-line-strong hover:bg-hover sm:p-4 max-sm:flex-col max-sm:gap-1.5 max-sm:text-center">
      <span className={cn("flex size-11 shrink-0 items-center justify-center rounded-xl max-sm:size-9", n ? tint : "bg-hover text-ink-3")}><Icon className="size-5.5" strokeWidth={1.75} aria-hidden /></span>
      <span className="min-w-0 flex-1">
        <span className="tnum block text-2xl leading-tight font-semibold">{n === undefined ? "–" : formatInt(n)}</span>
        <span className="block text-sm text-ink-2 max-sm:text-xs">{label}</span>
      </span>
      <ChevronRight className="size-4 shrink-0 text-ink-3 group-hover:text-ink max-sm:hidden" aria-hidden />
    </Link>
  );
  return (
    <div className="grid grid-cols-3 gap-2 sm:gap-3">
      {tile("/inbox", tx("Waits for you"), waiting, Hand, TONE_SOFT.warn)}
      {tile("/tasks?show=running", tx("Running"), running, LoaderCircle, TONE_SOFT.run)}
      {tile("/tasks?show=recent", tx("Done in 7 days"), done, CircleCheck, TONE_SOFT.ok)}
    </div>
  );
}

/** For a day on which nothing is open: what happens after a request is handed over. */
export function HowItWorks({ admin }: { admin: boolean }) {
  const step = (n: number, art: ReactNode, title: string, text: string) => (
    <li className="flex min-w-0 flex-col items-start gap-2 rounded-xl border bg-surface p-4">
      <span aria-hidden className="flex -space-x-1.5">{art}</span>
      <p className="font-semibold">{formatInt(n)}. {title}</p>
      <p className="text-sm text-ink-2">{text}</p>
    </li>
  );
  return (
    <section aria-label={tx("How it works")}>
      <h2 className="text-lg font-semibold">{tx("Nothing is open right now")}</h2>
      <p className="mb-3 text-sm text-ink-3">{admin ? tx("Write above what you want. This is what happens then.") : tx("Tasks appear here as soon as somebody hands one over.")}</p>
      <ol className="grid gap-3 sm:grid-cols-3">
        {step(1, <RoleAvatar role="documenter" />, tx("You ask"), tx("Describe the result you want in your own words."))}
        {step(2, <><RoleAvatar main /><RoleAvatar role="implementer" /><RoleAvatar role="tester" /></>, tx("Agents work"), tx("You can watch who does what, and answer when asked."))}
        {step(3, <RoleAvatar role="reviewer" />, tx("You check"), tx("Read the result, then approve it or say what to change."))}
      </ol>
    </section>
  );
}

/** Something finished: the title and what came of it. */
export function DoneRow({ t, href, place, result }: { t: Task; href: string; place?: string | null; result?: string | null }) {
  const line = result?.split("\n").find((l) => l.trim()) ?? taskLine(t);
  return (
    <li className="flex min-w-0 items-start gap-3 px-4 py-2.5">
      <Status status={t.status} basis={t.status_basis} reason={t.status_reason} compact className="mt-1" />
      <div className="min-w-0 flex-1">
        <p className="flex min-w-0 items-start gap-2"><Link to={href} className="min-w-0 font-medium [overflow-wrap:anywhere] hover:underline">{t.title}</Link>{t.simulated && <SimulatedBadge />}</p>
        <p className="line-clamp-2 text-sm text-ink-3 [overflow-wrap:anywhere]" title={line}>{line}</p>
      </div>
      <span className="flex shrink-0 items-center gap-3 text-sm text-ink-3">{place && <span className="max-sm:hidden">{place}</span>}<RelTime at={t.completed_at ?? t.last_activity_at} className="tnum" /></span>
    </li>
  );
}

/** Something that waits for the person: what is asked, about which task, and the way to the place where it can be settled. */
export function NeedCard({ i, primary }: { i: InboxItem; primary: boolean }) {
  const to = useTo();
  const place = useWorkspaceOf()(i.workspace_id);
  const here = to("/inbox", { item: i.key });
  const title = headline(i), ask = gist(i);
  const k = KINDS[i.kind];
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-3 rounded-xl border bg-surface p-4 shadow-card">
      <span className={cn("flex size-11 shrink-0 items-center justify-center self-start rounded-xl", TONE_SOFT[k.tone])}><k.icon className="size-5.5" strokeWidth={1.75} aria-hidden /></span>
      <div className="flex min-w-0 flex-1 basis-48 flex-col">
        <p className="flex flex-wrap items-center gap-x-2 text-xs"><span className={cn("font-semibold", TONE_TEXT[k.tone])}>{k.label}</span><RelTime at={i.at} className="tnum text-ink-3" />{place && <span className="text-ink-3">· {place}</span>}</p>
        <p className="order-2 text-sm text-ink-3 [overflow-wrap:anywhere]"><Link to={i.work_id ? to(`/tasks/${i.work_id}`) : here} className="hover:text-ink hover:underline">{title}</Link></p>
        <p className="order-1 mt-0.5 line-clamp-3 text-md font-semibold [overflow-wrap:anywhere]" title={ask}>{ask}</p>
      </div>
      <Button asChild variant={primary ? "primary" : "default"} size="lg" className="ml-auto max-sm:w-full"><Link to={here}>{nextStep(i)}<ChevronRight /></Link></Button>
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
    <ul className="space-y-1 rounded-lg bg-warn-soft px-4 py-2.5">{items.map((i) => (
      <li key={i.key} className="flex flex-wrap items-center gap-x-2 text-sm"><ServerOff className="size-4 text-warn" strokeWidth={1.75} aria-hidden />
        <span><span className="font-medium">{i.title}</span>: {gist(i).toLowerCase()} · <RelTime at={i.at} className="tnum text-ink-2" /></span>
        <Link to={to("/inbox", { item: i.key })} className="font-medium underline underline-offset-2">{tx("How to fix this")}</Link>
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
      {open && <ul className="mt-1.5 divide-y overflow-hidden rounded-lg border bg-surface">{tasks.map((t) => <li key={t.id} className="flex items-center gap-3 px-4 py-2 text-sm"><Link to={to(`/tasks/${t.id}`)} title={t.title} className="min-w-0 flex-1 [overflow-wrap:anywhere] hover:underline">{t.title}</Link><span className="shrink-0 text-ink-3">{place(t.workspace_id)}</span><RelTime at={t.last_activity_at} className="tnum shrink-0 text-ink-3" /></li>)}</ul>}
    </div>
  );
}
