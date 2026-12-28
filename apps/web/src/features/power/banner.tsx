import { Power, X } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { serverSkew } from "@/api/client";
import { useCancelPower, useIsAdmin, useMachinePower, useMachines } from "@/api/queries";
import type { PowerRequest } from "@/api/types";
import { Button } from "@/components/ui/button";
import { ms } from "@/lib/format";
import { useNow } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { actionName, isOpen, outcome, viaName } from "./words";

/**
 * On every page while a machine is about to sleep, restart or shut down, and after that until
 * the person has seen what became of it. Screen readers hear the changes, not the seconds.
 */
export function PowerBanner() {
  const machines = useMachines().data;
  const open = (machines ?? []).flatMap((m) => (m.power ? [m.power] : []));
  const [seen, setSeen] = useState<PowerRequest[]>([]);
  const [ended, setEnded] = useState<PowerRequest[]>([]);
  const [said, setSaid] = useState<Record<string, string>>({});
  // Noticed while rendering, so that the banner does not leave the page between "open" and "over".
  if (machines && open.map((r) => r.id).join() !== seen.map((r) => r.id).join()) {
    const gone = seen.filter((r) => !open.some((o) => o.id === r.id));
    setSeen(open);
    if (gone.length) setEnded((e) => [...e.filter((x) => !gone.some((g) => g.machine_id === x.machine_id)), ...gone]);
  }
  const say = useCallback((id: string, text: string) => setSaid((s) => (s[id] === text ? s : { ...s, [id]: text })), []);
  return (
    <>
      <p role="status" className="sr-only">{Object.values(said).join(" ")}</p>
      {(open.length > 0 || ended.length > 0) && (
        <div role="region" aria-label={tx("Power actions")} className="max-h-[40vh] shrink-0 overflow-y-auto">
          {open.map((r) => <Open key={r.id} r={r} say={say} />)}
          {ended.map((r) => <Ended key={r.id} r={r} say={say} dismiss={() => { setEnded((e) => e.filter((x) => x.id !== r.id)); say(r.id, ""); }} />)}
        </div>
      )}
    </>
  );
}

type Say = (id: string, text: string) => void;
const ROW = "flex flex-wrap items-center gap-x-3 gap-y-1.5 border-b px-4 py-2 text-sm text-ink";

function Open({ r, say }: { r: PowerRequest; say: Say }) {
  const admin = useIsAdmin();
  const cancel = useCancelPower();
  const now = useNow("second");
  // execute_at is a time of the server, and the clock of this browser may be wrong. Without
  // the time of the server, the whole delay is counted from the first sight.
  const [seenAt] = useState(() => Date.now());
  const at = ms(r.execute_at) ?? now;
  const delay = at - (ms(r.requested_at) ?? at);
  const skew = serverSkew();
  const left = Math.ceil(Math.min(delay, skew === null ? delay - (now - seenAt) : at - (now + skew)) / 1000);
  const running = r.status === "RUNNING";
  const name = r.machine_name;
  const headline = running || (left <= 0 && r.status === "COUNTDOWN") ? tx("{0}: “{1}” is being carried out", name, actionName(r.action))
    : left <= 0 ? tx("{0}: the machine has not answered. Without an answer in time, nothing happens", name)
    : { sleep: tx("{0} goes to sleep in {1} s", name, left), restart: tx("{0} restarts in {1} s", name, left), shutdown: tx("{0} shuts down in {1} s", name, left) }[r.action];
  const who = tx("Asked by {0} through {1}", r.requested_by, viaName(r.via));
  const spoken = running ? tx("{0}: “{1}” is being carried out", name, actionName(r.action))
    : tx("{0}: “{1}” was asked for. {2}. It can be cancelled at the top of the page.", name, actionName(r.action), who);
  useEffect(() => say(r.id, spoken), [r.id, spoken, say]);
  return (
    <div className={`${ROW} bg-warn-soft`}>
      <Power className="size-5 shrink-0" aria-hidden />
      <div className="min-w-0 flex-1 basis-56 [overflow-wrap:anywhere]">
        <p className="tnum text-base font-semibold">{headline}</p>
        <p>{who}</p>
      </div>
      {admin && !running && <Button size="lg" className="max-sm:w-full" disabled={cancel.isPending} aria-label={tx("Cancel: {0} of {1}", actionName(r.action), name)} onClick={() => cancel.mutate({ id: r.machine_id, request_id: r.id })}><X />{tx("Cancel")}</Button>}
    </div>
  );
}

function Ended({ r, say, dismiss }: { r: PowerRequest; say: Say; dismiss: () => void }) {
  const last = useMachinePower(r.machine_id).data?.recent.find((x) => x.id === r.id);
  const text = last && !isOpen(last) ? `${last.machine_name}: ${actionName(last.action)}. ${outcome(last)}` : "";
  useEffect(() => { if (text) say(r.id, text); }, [r.id, text, say]);
  if (!text) return null;
  return (
    <div className={`${ROW} ${last?.status === "FAILED" || last?.status === "UNKNOWN" ? "bg-warn-soft" : "bg-hover"}`}>
      <p className="min-w-0 flex-1 [overflow-wrap:anywhere]">{text}</p>
      <Button variant="ghost" size="iconSm" aria-label={tx("Dismiss")} onClick={dismiss}><X /></Button>
    </div>
  );
}
