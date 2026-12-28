import {
  Ban, Check, CheckCheck, CircleAlert, CircleCheck, CircleDashed, CircleDot, CircleSlash, CircleStop, CircleX, ClockAlert,
  ExternalLink, Hourglass, ListEnd, LoaderCircle, type LucideIcon, Moon, OctagonMinus, PencilLine,
  CircleQuestionMark, RotateCw, Route, SendHorizontal, ShieldCheck, ShieldQuestionMark, ShieldX, TimerOff, Undo2, Unplug, UserRound,
} from "lucide-react";
import type { Basis, TaskStatus } from "@/api/types";
import { tx } from "@/lib/i18n";

export type Tone = "run" | "ok" | "err" | "warn" | "idle" | "muted";
/** `label` is one of the few words that a list shows; `exact` is the state as it was recorded, for tooltips and menus. */
export type StatusMeta = { label: string; exact: string; tone: Tone; icon: LucideIcon; spin?: boolean };

const M = (label: string, tone: Tone, icon: LucideIcon, exact = label, spin?: boolean): StatusMeta => ({ label, exact, tone, icon, spin });

// The four states of work. Every other word below is a detail of one of them, or says that nothing goes on.
const NEEDS_YOU = tx("Needs you"), RUNNING = tx("Running"), ERROR = tx("Error"), DONE = tx("Done");
const NOT_STARTED = tx("Not started"), UNCLEAR = tx("Unclear");

/** One table for every status of every entity: icon shape + label + tone, so colour is never the only signal. */
const STATUS: Record<string, StatusMeta> = {
  DRAFT: M(NOT_STARTED, "muted", PencilLine, tx("Draft")),
  READY: M(NOT_STARTED, "idle", CircleDot, tx("Ready")),
  QUEUED: M(RUNNING, "run", ListEnd, tx("Queued")),
  PLANNING: M(RUNNING, "run", Route, tx("Planning")),
  RUNNING: M(RUNNING, "run", LoaderCircle, RUNNING, true),
  WAITING_FOR_AGENT: M(RUNNING, "run", Hourglass, tx("Waiting for agent")),
  RETRYING: M(RUNNING, "run", RotateCw, tx("Retrying")),
  WAITING_FOR_USER: M(NEEDS_YOU, "warn", UserRound, tx("Waiting for you")),
  WAITING_FOR_APPROVAL: M(NEEDS_YOU, "warn", ShieldQuestionMark, tx("Needs approval")),
  // Not stored: what the inbox knows about a task is newer than the state of the task. See features/inbox/needs.ts.
  NEEDS_ANSWER: M(NEEDS_YOU, "warn", UserRound, tx("Waiting for you")),
  NEEDS_DECISION: M(NEEDS_YOU, "warn", OctagonMinus, tx("Blocked")),
  OPEN_SESSION: M(tx("Session is open"), "muted", Moon, tx("Waits for your next message")),
  PUT_ASIDE: M(tx("Aside"), "muted", Moon, tx("Put aside")),
  BLOCKED: M(NOT_STARTED, "idle", OctagonMinus, tx("Blocked")),
  COMPLETED: M(DONE, "ok", CircleCheck, tx("Completed")),
  FAILED: M(ERROR, "err", CircleX, tx("Failed")),
  INTERRUPTED: M(ERROR, "err", Unplug, tx("Interrupted")),
  CANCELLED: M(tx("Cancelled"), "muted", CircleSlash),
  UNKNOWN: M(UNCLEAR, "muted", CircleQuestionMark),
  ACTIVE: M(RUNNING, "run", LoaderCircle, tx("Active"), true),
  IDLE: M(tx("Idle"), "idle", Moon),
  ENDED: M(tx("Ended"), "muted", CircleStop),
  STALE: M(tx("Stale"), "muted", ClockAlert),
  // Somebody said no. That is an answer, not an error, and it is counted apart.
  DENIED: M(tx("Denied"), "idle", Ban),
  REJECTED: M(tx("Rejected"), "idle", ShieldX),
  DISPATCHED: M(RUNNING, "run", SendHorizontal, tx("Dispatched")),
  SENDING: M(tx("Sending"), "run", SendHorizontal),
  DELIVERED: M(tx("Delivered"), "ok", Check),
  ACKNOWLEDGED: M(tx("Received by the agent"), "ok", CheckCheck),
  UNSUPPORTED: M(tx("Not supported"), "muted", CircleSlash),
  PROCESSING: M(tx("Processing"), "run", LoaderCircle, undefined, true),
  AVAILABLE: M(tx("Available"), "ok", CircleCheck),
  INFO: M(DONE, "idle", CircleDot),
  TIMED_OUT: M(ERROR, "err", TimerOff, tx("Timed out")),
  PENDING: M(NEEDS_YOU, "warn", ShieldQuestionMark, tx("Pending")),
  APPROVED: M(tx("Approved"), "ok", ShieldCheck),
  EXPIRED: M(tx("Expired"), "muted", TimerOff),
  RESOLVED_EXTERNALLY: M(tx("Answered in client"), "idle", ExternalLink),
  // The permission mode changed while the request waited; the agent asks again if it still needs to.
  WITHDRAWN: M(tx("Taken back"), "muted", Undo2),
};

export function statusMeta(status: string): StatusMeta {
  return STATUS[status.toUpperCase()] ?? M(status || UNCLEAR, "muted", status ? CircleAlert : CircleDashed);
}

export const TONE_TEXT: Record<Tone, string> = {
  run: "text-run", ok: "text-ok", err: "text-err", warn: "text-warn", idle: "text-ink-2", muted: "text-ink-3",
};
export const TONE_VAR: Record<Tone, string> = {
  run: "var(--run)", ok: "var(--ok)", err: "var(--err)", warn: "var(--warn)", idle: "var(--ink-2)", muted: "var(--ink-3)",
};

/** A tint of the tone with the text in the tone, for pills and marked rows. */
export const TONE_SOFT: Record<Tone, string> = {
  run: "bg-run-soft text-run", ok: "bg-ok-soft text-ok", err: "bg-err-soft text-err", warn: "bg-warn-soft text-warn", idle: "bg-hover text-ink-2", muted: "bg-hover text-ink-3",
};

export const BASIS: Record<Basis, { label: string; help: string }> = {
  reported: { label: tx("reported"), help: tx("The provider reported this status.") },
  measured: { label: tx("measured"), help: tx("Mission Control observed this directly, for example a process exit.") },
  inferred: { label: tx("inferred"), help: tx("Mission Control derived this from activity. The provider did not say it.") },
  user: { label: tx("set by user"), help: tx("A person set this status.") },
};

export const TASK_STATUSES: TaskStatus[] = [
  "DRAFT", "QUEUED", "READY", "PLANNING", "RUNNING", "WAITING_FOR_AGENT", "WAITING_FOR_USER", "WAITING_FOR_APPROVAL",
  "BLOCKED", "RETRYING", "COMPLETED", "FAILED", "CANCELLED", "INTERRUPTED", "UNKNOWN",
];

/** The same words as the status itself. The first four are always on the board. */
const LAST_COLUMN = { id: "unknown", label: UNCLEAR, statuses: ["UNKNOWN"] };
export const TASK_COLUMNS: { id: string; label: string; statuses: string[] }[] = [
  { id: "waiting", label: NEEDS_YOU, statuses: ["WAITING_FOR_USER", "WAITING_FOR_APPROVAL", "NEEDS_ANSWER", "NEEDS_DECISION"] },
  { id: "running", label: RUNNING, statuses: ["QUEUED", "PLANNING", "RUNNING", "WAITING_FOR_AGENT", "RETRYING"] },
  { id: "error", label: ERROR, statuses: ["FAILED", "INTERRUPTED"] },
  { id: "done", label: DONE, statuses: ["COMPLETED"] },
  { id: "backlog", label: NOT_STARTED, statuses: ["DRAFT", "READY", "BLOCKED"] },
  { id: "aside", label: tx("Aside"), statuses: ["PUT_ASIDE", "OPEN_SESSION"] },
  { id: "cancelled", label: tx("Cancelled"), statuses: ["CANCELLED"] },
  LAST_COLUMN,
];
export const MAIN_COLUMNS = ["waiting", "running", "error", "done"];
export const columnOf = (status: string) => TASK_COLUMNS.find((c) => c.statuses.includes(status)) ?? LAST_COLUMN;

export const isLive = (status: string) =>
  ["RUNNING", "ACTIVE", "PLANNING", "WAITING_FOR_AGENT", "RETRYING", "DISPATCHED"].includes(status);

export const ORIGINS: Record<string, { label: string; help: string }> = {
  created: { label: tx("Created"), help: tx("Made in Mission Control.") },
  discovered: { label: tx("Discovered"), help: tx("From the provider's own task list.") },
  mcp: { label: "MCP", help: tx("Reported by an MCP client.") },
  inferred: { label: tx("Inferred"), help: tx("Mission Control made this task to represent an external session. Nobody declared it.") },
};

/** Plain names for the event types; an unknown type is shown as it is. */
const EVENTS: Record<string, string> = {
  "agent.completed": tx("Agent finished"),
  "agent.failed": tx("Agent failed"),
  "agent.started": tx("Agent started"),
  "agent.updated": tx("Agent updated"),
  "approval.requested": tx("Permission asked"),
  "approval.resolved": tx("Permission answered"),
  "artifact.created": tx("Result created"),
  "command.completed": tx("Command finished"),
  "command.started": tx("Command started"),
  "execution.updated": tx("Run updated"),
  "file.modified": tx("File changed"),
  "file.read": tx("File read"),
  "message.assistant": tx("Agent message"),
  "message.user": tx("Your message"),
  "notification.raised": tx("Notification"),
  "permission.changed": tx("Permission mode changed"),
  "session.ended": tx("Session ended"),
  "session.started": tx("Session started"),
  "session.updated": tx("Session updated"),
  "task.completed": tx("Task completed"),
  "task.created": tx("Task created"),
  "task.failed": tx("Task failed"),
  "task.started": tx("Task started"),
  "task.updated": tx("Task updated"),
  "tool.completed": tx("Step finished"),
  "tool.failed": tx("Step failed"),
  "tool.started": tx("Step started"),
  "usage.updated": tx("Usage updated"),
};
export const eventLabel = (type: string) => EVENTS[type] ?? type;
export const EVENT_GROUPS = [
  { value: "session.*", label: tx("Session") },
  { value: "message.*", label: tx("Message") },
  { value: "task.*", label: tx("Task") },
  { value: "agent.*", label: tx("Agent") },
  { value: "tool.*", label: tx("Tool call") },
  { value: "command.*", label: tx("Command") },
  { value: "file.*", label: tx("File") },
  { value: "approval.*", label: tx("Approval") },
  { value: "permission.*", label: tx("Permission mode") },
  { value: "artifact.*", label: tx("Artifact") },
  { value: "usage.*", label: tx("Usage") },
  { value: "execution.*", label: tx("Execution") },
  { value: "notification.*", label: tx("Notification") },
];
