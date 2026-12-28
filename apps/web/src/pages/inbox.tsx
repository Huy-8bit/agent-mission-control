import { ArrowLeft, CheckCheck, Flag, type LucideIcon, MailOpen, MessageCircleQuestion, ServerOff, SquareCheckBig, TriangleAlert } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { Link } from "react-router";
import { toast } from "sonner";
import type { InboxItem } from "@/api/types";
import { useDismiss, useInbox, useIsAdmin } from "@/api/queries";
import { Page, PageHeader } from "@/components/layout";
import { Empty, ErrorState, RowSkeleton } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Panel, PanelGroup, ResizeHandle } from "@/components/ui/resizable";
import { InboxDetail } from "@/features/inbox/detail";
import { InboxLine } from "@/features/inbox/item-row";
import { GROUPS, isMachineProblem, KINDS, needsPerson, needsYou } from "@/features/inbox/kinds";
import { OldNotices } from "@/features/inbox/old";
import { cn } from "@/lib/cn";
import { isTyping, overlayOpen, useFilters } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { useTo, useWhere } from "@/lib/nav";

type View = "needs" | "aside" | "old";
const EMPTY: Record<"needs" | "aside", [string, string]> = {
  needs: [tx("Nothing waits for you"), tx("Questions, permission requests, results and problems of all agents arrive here.")],
  aside: [tx("Nothing is put aside"), tx("What you put aside is kept here. You can bring it back at any time.")],
};
const PART: Record<string, { icon: LucideIcon; hint: string; tone: string }> = {
  answer: { icon: MessageCircleQuestion, hint: tx("An agent waits until you answer."), tone: "text-warn" },
  review: { icon: SquareCheckBig, hint: tx("Read the result, then approve it or say what to change."), tone: "text-warn" },
  problem: { icon: TriangleAlert, hint: tx("Something stopped. Decide how it goes on."), tone: "text-err" },
  machine: { icon: ServerOff, hint: tx("Agents cannot work there until this is repaired."), tone: "text-warn" },
  result: { icon: Flag, hint: tx("Nothing to do. Mark them as seen."), tone: "text-ok" },
};
/** The parts of the list. Machines and finished work are no question to you, so they come last and are not in the number. */
const PARTS: { id: string; label: string; has: (i: InboxItem) => boolean }[] = [
  ...GROUPS.map((g) => ({ ...g, has: (i: InboxItem) => KINDS[i.kind].group === g.id && !isMachineProblem(i) && needsPerson(i) })),
  { id: "machine", label: tx("Machines and AI tools"), has: isMachineProblem },
  { id: "result", label: tx("Finished, for your information"), has: (i) => !needsPerson(i) },
];

export default function InboxPage() {
  const { get, set } = useFilters();
  const where = useWhere();
  const to = useTo();
  const admin = useIsAdmin();
  const view: View = (["aside", "old"] as const).find((v) => v === get("group")) ?? "needs";
  const aside = view === "aside";
  const open = useInbox(where);
  const put = useInbox(where, true);
  const q = aside ? put : open;
  const dismiss = useDismiss();
  const groups = useMemo(() => PARTS.map((g) => ({ ...g, items: (q.data ?? []).filter(g.has) })).filter((g) => g.items.length), [q.data]);
  const rows = useMemo(() => groups.flatMap((g) => g.items), [groups]);

  const chosen = get("item");
  // An item that was settled meanwhile stays on screen until the person moves on.
  const [kept, setKept] = useState<InboxItem>();
  const current = rows.find((i) => i.key === chosen) ?? (chosen && kept?.key === chosen ? kept : rows[0]);
  useEffect(() => { if (current) setKept(current); }, [current]);
  const pick = (i: InboxItem | undefined) => set({ item: i?.key });
  const next = (from: InboxItem) => {
    const at = rows.findIndex((i) => i.key === from.key);
    pick(at < 0 ? rows[0] : (rows[at + 1] ?? rows[at - 1]));
  };
  const move = (i: InboxItem, restore: boolean) => dismiss.mutate({ keys: [i.key], restore }, {
    onSuccess: () => toast(restore ? tx("Back in the list") : tx("Put aside"), { action: { label: tx("Undo"), onClick: () => dismiss.mutate({ keys: [i.key], restore: !restore }) } }),
  });
  const onAside = (i: InboxItem) => { next(i); move(i, aside); };

  const keys = useRef<(e: KeyboardEvent) => void>(() => undefined);
  keys.current = (e) => {
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || isTyping(e.target) || overlayOpen() || view === "old" || !current) return;
    const at = rows.indexOf(current);
    if (e.key === "j" || e.key === "ArrowDown") pick(rows[Math.min(rows.length - 1, at + 1)]);
    else if (e.key === "k" || e.key === "ArrowUp") pick(rows[Math.max(0, at - 1)]);
    else if (e.key === "e" && admin && at >= 0 && current.can_dismiss) onAside(current);
    else if (e.key === "Enter" && !(e.target as HTMLElement).closest("a,button,[role=tab]")) { pick(current); document.querySelector<HTMLElement>("[data-inbox-detail]")?.focus(); }
    else return;
    e.preventDefault();
  };
  useEffect(() => {
    const on = (e: KeyboardEvent) => keys.current(e);
    window.addEventListener("keydown", on);
    return () => window.removeEventListener("keydown", on);
  }, []);
  const list = useRef<HTMLDivElement>(null);
  const key = current?.key;
  useEffect(() => { list.current?.querySelector("[aria-current=true]")?.scrollIntoView({ block: "nearest" }); }, [key]);

  const results = rows.filter((i) => i.kind === "result");
  const count = needsYou(open.data ?? []).length;
  const open_ = (id: View) => set({ group: id === "needs" ? undefined : id, item: undefined });
  const other = (id: View, label: string) => <Button variant="ghost" size="sm" aria-pressed={view === id} className={cn("font-normal text-ink-3", view === id && "bg-selected font-medium text-ink")} onClick={() => open_(view === id ? "needs" : id)}>{label}</Button>;
  const title = view === "aside" ? tx("Aside") : view === "old" ? tx("Old notifications") : tx("Needs you");
  const back = view === "needs" ? tx("Back to Today") : tx("Back to what needs you");
  return (
    <Page>
      <PageHeader docTitle={title}
        title={<>{/* On a phone an open item has its own way back, to the list. */}<Button asChild variant="ghost" size="icon" className={cn("-ml-1.5", chosen && view !== "old" && "max-lg:hidden")}><Link to={to(view === "needs" ? "/overview" : "/inbox")} aria-label={back} title={back}><ArrowLeft /></Link></Button>{title}{view === "needs" && count > 0 && <span className="tnum text-base font-normal text-ink-3">{count}</span>}</>}
        >
        <div role="group" aria-label={tx("Show")} className="flex flex-wrap items-center gap-1">{other("aside", tx("Aside"))}{other("old", tx("Old notifications"))}</div>
      </PageHeader>
      {view === "old" ? <OldNotices /> : !q.data ? (q.error ? <ErrorState error={q.error} retry={() => void q.refetch()} /> : <RowSkeleton rows={10} />) : !current ? (
        <Empty icon={aside ? MailOpen : CheckCheck} title={EMPTY[view][0]} className="h-full">{EMPTY[view][1]}</Empty>
      ) : (
        <PanelGroup direction="horizontal" autoSaveId="amc.inbox" className="min-h-0 flex-1">
          <Panel id="list" order={1} defaultSize={30} minSize={20} maxSize={60} className={cn("bg-surface", chosen && "max-lg:hidden")}>
            <div ref={list} className="h-full overflow-y-auto">
              {groups.map((g) => {
                const part = PART[g.id];
                return (
                  <section key={g.id} aria-label={g.label}>
                    <div className="sticky top-0 z-5 border-b bg-bg px-4 py-2">
                      <div className="flex min-h-6 items-center gap-2">
                        {part && <part.icon className={cn("size-4 shrink-0", part.tone)} aria-hidden />}
                        <h2 className="text-sm font-semibold">{g.label}</h2><span className="tnum text-xs text-ink-3">{g.items.length}</span>
                        {g.id === "result" && !aside && admin && results.length > 1 && <Button variant="ghost" size="sm" className="-mr-2 ml-auto font-normal" onClick={() => dismiss.mutate({ keys: results.map((i) => i.key) }, { onSuccess: () => pick(undefined) })}><CheckCheck />{tx("All finished ones are seen")}</Button>}
                      </div>
                      {!aside && part && <p className="text-xs text-ink-3">{part.hint}</p>}
                    </div>
                    <ul>
                      {g.items.map((i) => (
                        <li key={i.key}>
                          <button type="button" aria-current={i === current} onClick={() => pick(i)} className={cn("relative flex w-full items-start gap-3 border-b px-4 py-3 text-left hover:bg-hover", i === current && "bg-selected hover:bg-selected max-lg:bg-transparent before:absolute before:inset-y-0 before:left-0 before:w-0.5 before:bg-ink max-lg:before:hidden")}><InboxLine i={i} /></button>
                        </li>
                      ))}
                    </ul>
                  </section>
                );
              })}
              {!rows.length && <p className="px-5 py-6 text-center text-sm text-ink-3">{EMPTY[view][0]}</p>}
            </div>
          </Panel>
          <ResizeHandle className="max-lg:hidden" />
          <Panel id="detail" order={2} defaultSize={70} minSize={40} className={cn(!chosen && "max-lg:hidden")}>
            <InboxDetail key={current.key} i={current} aside={aside} settled={!rows.includes(current)} onDone={() => next(current)} onAside={onAside} onBack={() => pick(undefined)} />
          </Panel>
        </PanelGroup>
      )}
    </Page>
  );
}
