import type { ActivityItem, AmcEvent, Attachment, AttachmentDelivery, Execution, TaskDetail, TaskMessage, ToolCall } from "@/api/types";
import { eventText, ownWords } from "./text";

export type Entry = { at: string; key: string } & (
  /** Words of the person. `m` is the message as Mission Control sent it, `e` as the session recorded it. */
  | { kind: "mine"; text: string; m?: TaskMessage; files?: Attachment[]; deliveries?: AttachmentDelivery[] }
  | { kind: "agent"; text: string }
  | { kind: "steps"; items: ActivityItem[] }
  | { kind: "call"; call: ToolCall }
  | { kind: "run"; x: Execution; end: boolean }
);

const WINDOW = 10 * 60_000; // a recorded message can be a little later than its delivery
const plain = (t: string) => ownWords(t).replace(/\s+/g, " ").trim();
const time = (iso: string) => Date.parse(iso);

/**
 * Which messages a recorded one holds. Several that waited go out as one, joined. The session may keep
 * only the beginning of a long text.
 */
function heldIn(e: AmcEvent, open: TaskMessage[], executions: readonly Execution[]): TaskMessage[] {
  const at = time(e.timestamp);
  const near = open.filter((m) => {
    if (m.status === "CANCELLED" || m.status === "QUEUED" || time(m.created_at) > at + 60_000) return false;
    // A message that opens a run counts as delivered at once, but its run can wait for the machine.
    const begun = executions.find((x) => x.id === m.execution_id)?.started_at;
    return !m.delivered_at || [m.delivered_at, begun].some((t) => t && Math.abs(time(t) - at) < WINDOW);
  });
  const words = plain(eventText(e));
  const same = near.find((m) => plain(m.text) === words) ?? (words.length >= 200 ? near.find((m) => plain(m.text).startsWith(words.replace(/…$/, ""))) : undefined);
  if (same) return [same];
  const found: TaskMessage[] = [];
  let rest = words;
  for (const m of near) {
    const t = plain(m.text);
    if (t && rest.startsWith(t)) { found.push(m); rest = rest.slice(t.length).trim(); }
  }
  return rest ? [] : found;
}

export type ThreadInput = {
  events: readonly AmcEvent[]; messages: readonly TaskMessage[]; activity?: readonly ActivityItem[]; calls?: readonly ToolCall[]; task?: TaskDetail; executions?: readonly Execution[];
  /** Main agents. Empty: not known, so everybody counts as one. */
  mains: ReadonlySet<string>;
  /** The conversation of one agent only. */
  agentId?: string;
  /** Nothing older is shown, because one of the lists does not reach further back yet. */
  from?: string;
  /** The recorded messages are complete to the beginning. */
  whole: boolean;
};

/** Puts what was sent, said and done into one order, each thing once. */
export function buildThread({ events, messages, activity = [], calls = [], task, executions = [], mains, agentId, from = "", whole }: ThreadInput): Entry[] {
  const byTime = [...events].sort((a, b) => a.timestamp.localeCompare(b.timestamp) || (a.seq ?? 0) - (b.seq ?? 0));
  const deliveries = (m: TaskMessage) => executions.find((x) => x.id === m.execution_id)?.deliveries;
  const mine = (m: TaskMessage, at = m.created_at): Entry => ({ kind: "mine", key: m.id, at, text: m.text, m, files: m.attachments, deliveries: deliveries(m) });
  const toSub = !!agentId && !mains.has(agentId);
  let open = messages.filter((m) => !agentId || (toSub ? m.agent_id === agentId : !m.agent_id || m.agent_id === agentId)).sort((a, b) => a.created_at.localeCompare(b.created_at));
  const isMain = (id: string | undefined | null) => !id || !mains.size || mains.has(id);
  const out: Entry[] = [];

  const [firstRun] = [...executions].sort((a, b) => a.attempt - b.attempt);
  const given = firstRun?.deliveries;
  const sent = new Set(messages.flatMap((m) => m.attachments.map((a) => a.id)));
  const own = task?.attachments.filter((a) => !sent.has(a.id) && (!given?.length || given.some((d) => d.attachment_id === a.id))) ?? [];

  let begun = false;
  for (const e of byTime) {
    if (e.event_type === "message.user") {
      // What agents and the client write to each other is recorded in the same way. It is not the person's.
      if (toSub || !isMain(e.agent_id) || (e.payload as { synthetic?: unknown } | undefined)?.synthetic === true) continue;
      const held = heldIn(e, open, executions);
      if (held.length) {
        open = open.filter((m) => !held.includes(m));
        // The time of sending keeps the order in which the person wrote.
        out.push(...held.map((m) => mine(m)));
      } else if (ownWords(eventText(e))) {
        const first = !begun && whole && !agentId;
        out.push({ kind: "mine", key: e.event_id, at: e.timestamp, text: eventText(e), ...(first && own.length ? { files: own, deliveries: given } : {}) });
      }
      begun = true;
    } else if (e.event_type === "message.assistant" && (toSub || isMain(e.agent_id)) && eventText(e).trim()) {
      out.push({ kind: "agent", key: e.event_id, at: e.timestamp, text: eventText(e) });
    }
  }
  if (!begun && whole && task && !toSub && (task.description.trim() || own.length)) out.push({ kind: "mine", key: "request", at: "", text: task.description, files: own, deliveries: given });
  out.push(...open.map((m) => mine(m)));

  if (!toSub) for (const x of executions) {
    if (x.started_at) out.push({ kind: "run", key: `${x.id}-start`, at: x.started_at, x, end: false });
    if (x.ended_at) out.push({ kind: "run", key: `${x.id}-end`, at: x.ended_at, x, end: true });
  }
  for (const call of calls) if (call.started_at) out.push({ kind: "call", key: call.id, at: call.started_at, call });
  for (const a of activity) {
    if (a.kind === "asked" || a.kind === "run_started" || a.kind === "run_ended") continue;
    // Words of the main agent are bubbles. Those of a sub-agent are a step of the work.
    if (a.kind === "said" && (agentId || a.agent_is_main)) continue;
    out.push({ kind: "steps", key: a.id, at: a.at, items: [a] });
  }

  // A message that no session recorded yet stays, however far back the lists reach.
  const waiting = (x: Entry) => x.kind === "mine" && !!x.m;
  const list = out.filter((x) => x.at >= from || waiting(x)).sort((a, b) => a.at.localeCompare(b.at));
  const joined: Entry[] = [];
  for (const x of list) {
    const last = joined.at(-1);
    if (x.kind === "steps" && last?.kind === "steps") joined[joined.length - 1] = { ...last, items: [...last.items, ...x.items] };
    else joined.push(x);
  }
  return joined;
}

/** Where the shorter of several lists begins. Lists that are complete do not count. */
export const reachOf = (lists: { more: boolean; oldest: string | undefined }[]) => lists.filter((l) => l.more).map((l) => l.oldest ?? "9").sort().at(-1) ?? "";
