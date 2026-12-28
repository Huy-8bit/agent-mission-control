import type { ReactNode } from "react";
import { Link } from "react-router";
import type { MachinePower, PowerAction } from "@/api/types";
import { shortId } from "@/lib/format";
import { tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";

export type Interrupted = { key: string; task_id?: string; title: string };

/** What a yes does. The same words in the confirmation and in the request of the assistant. */
export function PowerWarning({ action, delay, tasks, sessions }: { action: PowerAction; delay?: number; tasks: Interrupted[]; sessions: MachinePower["sessions"] }) {
  const to = useTo();
  const sleep = action === "sleep";
  const list = (head: string, rows: [string, ReactNode][]) => (
    <div>
      <p className="font-medium text-ink">{head}</p>
      <ul className="list-disc pl-5 [overflow-wrap:anywhere]">{rows.map(([key, row]) => <li key={key}>{row}</li>)}</ul>
    </div>
  );
  return (
    <div className="space-y-2.5">
      <p>
        {sleep ? tx("Mission Control cannot wake it: somebody has to do that there. Its collector goes offline.")
          : action === "shutdown" ? tx("Mission Control cannot switch it on again: somebody has to do that there. Its collector goes offline.")
          : tx("Its collector goes offline while it restarts. Mission Control cannot wake it or switch it on: if it does not come back, somebody has to go there. After a restart somebody may have to sign in and start the collector.")}
        {" "}{tx("If Mission Control itself runs on this machine, the web app and the bot stop too.")}
      </p>
      {tasks.length
        ? list(sleep ? tx("These tasks pause and can fail:") : tx("These tasks are interrupted:"), tasks.map((t) => [t.key, t.task_id ? <Link to={to(`/tasks/${t.task_id}`)} className="text-accent underline">{t.title}</Link> : t.title]))
        : <p>{tx("No task of Mission Control runs on it now.")}</p>}
      {sessions.length > 0 && list(sleep ? tx("Other sessions that work there now pause too:") : tx("Other sessions that work there now are cut off too:"),
        sessions.map((s) => [s.id, <Link to={to(`/sessions/${s.id}`)} className="text-accent underline">{s.title || tx("Session {0}", shortId(s.id))}</Link>]))}
      <p>
        {delay !== undefined && tx("It happens {0} seconds after you confirm. Until then you can cancel.", delay)}
        {!sleep && <> {tx("An app with unsaved work can still stop it.")}</>}
      </p>
    </div>
  );
}
