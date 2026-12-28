import type { MachinePower, PowerAction, PowerRequest } from "@/api/types";
import { tr, tx } from "@/lib/i18n";

export const ACTIONS: PowerAction[] = ["sleep", "restart", "shutdown"];
export const actionName = (a: PowerAction) => ({ sleep: tx("Sleep"), restart: tx("Restart"), shutdown: tx("Shut down") })[a];
/** The button that says yes names the action and the machine. */
export const confirmName = (a: PowerAction, machine: string) =>
  ({ sleep: tx("Put {0} to sleep", machine), restart: tx("Restart {0}", machine), shutdown: tx("Shut down {0}", machine) })[a];
export const viaName = (v: PowerRequest["via"]) => ({ web: tx("the web app"), assistant: tx("the assistant"), telegram: "Telegram", api: tx("the API") })[v];

export const reasonText = (r: NonNullable<MachinePower["reason"]>) => ({
  offline: tx("The machine is offline, so nothing can be asked of it. It cannot be woken or switched on from here."),
  unsupported: tx("Its operating system is not supported. For now only macOS is."),
  disabled: tx("The owner of this machine switched power actions off, in the collector's settings on that machine."),
  collector_outdated: tx("Its collector is too old for this. Update it first."),
})[r];

export const isOpen = (r: PowerRequest) => r.status === "REQUESTED" || r.status === "COUNTDOWN" || r.status === "RUNNING";
/** What became of a request. DONE only says that the system accepted the command. */
export function outcome(r: PowerRequest): string {
  switch (r.status) {
    case "REQUESTED": return tx("Waiting for the machine");
    case "COUNTDOWN": return tx("Counting down");
    case "RUNNING": return tx("Being carried out");
    case "DONE": return r.action === "sleep" ? tx("The system accepted it") : tx("The system accepted it. An app with unsaved work can still stop it");
    case "FAILED": return r.error ? tx("Failed: {0}", tr(r.error)) : tx("Failed");
    case "CANCELLED": return tx("Cancelled, nothing was done");
    case "EXPIRED": return tx("Expired, nothing was done");
    case "UNKNOWN": return tx("Unknown: the machine did not report what happened");
  }
}
export const STATUS_ICON: Record<PowerRequest["status"], string> = { REQUESTED: "QUEUED", COUNTDOWN: "QUEUED", RUNNING: "RUNNING", DONE: "COMPLETED", FAILED: "FAILED", CANCELLED: "CANCELLED", EXPIRED: "EXPIRED", UNKNOWN: "UNKNOWN" };
