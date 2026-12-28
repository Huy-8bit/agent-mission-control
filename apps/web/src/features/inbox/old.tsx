import { Bell } from "lucide-react";
import { useNavigate } from "react-router";
import { useIsAdmin, useMarkRead, useNotifications } from "@/api/queries";
import { Body, CARD } from "@/components/layout";
import { Empty, Gate, RowSkeleton } from "@/components/states";
import { StatusIcon } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { tr, tx } from "@/lib/i18n";
import { plainError } from "@/lib/plain";

const ICON = { error: "FAILED", warn: "WAITING_FOR_USER", info: "READY" } as const;

/** What was reported at some time, whether or not it still matters. It is a history, so nothing here counts as open. */
export function OldNotices() {
  const q = useNotifications();
  const read = useMarkRead();
  const admin = useIsAdmin();
  const navigate = useNavigate();
  return (
    <Body>
      <Gate q={q} skeleton={<RowSkeleton rows={8} />}>
        {({ items, unread }) => items.length ? (
          <>
            <div className="mb-2 flex min-h-7 flex-wrap items-center gap-2 text-sm text-ink-3"><p>{tx("The last {0} messages, also about things that are settled by now.", items.length)}</p>{admin && unread > 0 && <Button size="sm" className="ml-auto" onClick={() => read.mutate([])}>{tx("Mark all as read")}</Button>}</div>
            <ul className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,560px),1fr))] gap-2">
              {items.map((n) => (
                <li key={n.id} className={cn(CARD, "overflow-hidden")}>
                  <button type="button" className="flex h-full w-full items-start gap-2.5 px-4 py-2.5 text-left hover:bg-hover" onClick={() => {
                    if (admin && !n.read_at) read.mutate([n.id]);
                    // Only paths inside this app: the text of a notification can come from an agent.
                    if (n.link?.startsWith("/") && !n.link.startsWith("//")) void navigate(n.link);
                  }}>
                    <StatusIcon status={ICON[n.severity]} className="mt-1" />
                    <span className="min-w-0 flex-1">
                      <span className={cn("block [overflow-wrap:anywhere]", !n.read_at && "font-medium")}>{tr(n.title)}{!n.read_at && <span className="sr-only"> ({tx("Unread")})</span>}</span>
                      {n.body && <span className="block text-sm text-ink-3 [overflow-wrap:anywhere]">{n.kind === "approval" ? tx("Asks for permission") : n.severity === "error" ? plainError(n.body) : tr(n.body)}</span>}
                    </span>
                    <RelTime at={n.created_at} className="tnum shrink-0 text-xs text-ink-3" />
                  </button>
                </li>
              ))}
            </ul>
          </>
        ) : <Empty icon={Bell} title={tx("Nothing yet")} />}
      </Gate>
    </Body>
  );
}
