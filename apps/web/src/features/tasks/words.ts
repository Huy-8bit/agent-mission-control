import type { ActiveTask, InboxItem, Task } from "@/api/types";
import { tr, tx } from "@/lib/i18n";
import { plainError, plainStep } from "@/lib/plain";
import { gist } from "../inbox/kinds";

/** A tool nobody knows here says nothing to a person, so it is only "working". */
const working = (name: string) => { const s = plainStep(name); return s === name ? tx("Is working") : s; };

/** One sentence about where a task stands. It says only what was observed. */
export function taskLine(t: Task, item?: InboxItem, activity?: ActiveTask["activity"]): string {
  if (item) return gist(item);
  switch (t.status) {
    case "QUEUED": return tx("Waits for its turn");
    case "RETRYING": return tx("Tries again");
    case "PLANNING": return tx("Is making a plan");
    case "RUNNING": case "WAITING_FOR_AGENT": case "WAITING_FOR_APPROVAL": return activity ? working(activity.name) : tx("Is working");
    case "COMPLETED": return t.status_basis === "user" ? tx("You approved it") : tx("The agent reported that it finished");
    case "FAILED": case "INTERRUPTED": return plainError(t.status_reason);
    case "CANCELLED": return tr(t.status_reason) ?? tx("Nobody gave a reason");
    case "WAITING_FOR_USER": return t.origin === "inferred" && !t.confirmed ? tx("The agent has answered. You can write on") : tx("There is a result, waiting for your approval");
    case "BLOCKED": return t.blocked_by_count > 0 ? tx("Waits for {0} other tasks", t.blocked_by_count) : (tr(t.status_reason) ?? tx("Something blocks it"));
    case "DRAFT": return tx("Not finished writing");
    case "READY": return tx("Can be started");
    case "UNKNOWN": return tx("The session went quiet. Nobody knows whether it is finished");
  }
}
