import type { QueryClient } from "@tanstack/react-query";
import type { AmcEvent } from "./types";

/** Query keys are [root, params?]. params may carry the ids below, which narrow what an event can touch. */
export type Scope = Partial<Record<"id" | "session_id" | "task_id" | "agent_id" | "workspace_id", string>>;
type Topic = { roots: readonly string[]; scope: { session_id?: string; task_id?: string; agent_id?: string; workspace_id?: string } };

/** What a waiting yes would change is read from the present state, so it is read again with it. */
const PREVIEW = "approval-change";

const BY_GROUP: Record<string, readonly string[]> = {
  session: ["sessions", "session", "graph", "timeline", "overview", "workspaces", "projects", "repositories", "inbox", "channel", PREVIEW],
  message: ["sessions", "session", "graph", "task", "activity", PREVIEW],
  task: ["tasks", "task", "task-graph", "overview", "graph", "workspaces", "projects", "inbox", PREVIEW],
  agent: ["graph", "agent", "session", "sessions", "timeline", "overview", "activity", "channel"],
  tool: ["tool-calls", "timeline", "graph", "agent", "session", "sessions", "overview", "activity"],
  command: ["tool-calls", "timeline", "graph", "agent", "session", "sessions", "overview", "activity"],
  file: ["changes", "agent"],
  approval: ["approvals", "sessions", "session", "tasks", "task", "timeline", "overview", "notifications", "inbox", "activity", PREVIEW],
  delivery: ["task", "tasks", "inbox"],
  artifact: ["artifacts", "activity"],
  usage: ["session", "sessions", "agent"],
  execution: ["task", "tasks", "execution", "execution-targets", "timeline", "overview", "session", "inbox", "channel", "activity", PREVIEW],
  notification: ["notifications"],
  permission: ["task", "tasks", "approvals", "timeline", "activity", "inbox", PREVIEW],
};

const BY_KIND: Record<string, readonly string[]> = {
  machines: ["machines", "power", "providers", "execution-targets", "overview", "inbox", "channel", "app", "usage", PREVIEW],
  providers: ["providers", "usage", "execution-targets", "overview", "inbox"],
  settings: ["settings", PREVIEW],
  notifications: ["notifications"],
  workspaces: ["workspaces", "projects", "repositories", "overview", "sessions", "tasks", PREVIEW],
  projects: ["projects", "workspaces", PREVIEW],
  repositories: ["repositories", "workspaces", "sessions", "session", "tasks", PREVIEW],
  tasks: ["tasks", "task", "task-graph", "graph", "overview", "workspaces", "projects", "inbox", "channel", PREVIEW],
  sessions: ["sessions", "session", "graph", "overview", "workspaces", "projects", "inbox", "channel", PREVIEW],
  agents: ["graph", "agent", "overview", "channel"],
  approvals: ["approvals", "overview", "tasks", "task", "sessions", "session", "inbox", PREVIEW],
  executions: ["task", "tasks", "execution", "execution-targets", "overview", "inbox", "channel", PREVIEW],
  tool_calls: ["tool-calls", "timeline", "graph", "session", "sessions", "overview"],
  attachments: ["attachments", "attachment", "task", "inbox", PREVIEW],
  inbox: ["inbox", PREVIEW],
  changes: ["changes"],
  artifacts: ["artifacts"],
  tokens: ["tokens"],
  factory: ["factory", PREVIEW],
  knowledge: ["knowledge", "workspaces", "projects", PREVIEW],
  audit: ["audit"],
  plugins: ["plugins", PREVIEW],
};

export function topicOfEvent(e: Pick<AmcEvent, "event_type" | "session_id" | "task_id" | "agent_id" | "workspace_id">): Topic {
  const group = e.event_type.split(".")[0] ?? "";
  return {
    roots: ["events", ...(BY_GROUP[group] ?? [])],
    // The page of a workflow shows the changes of its stages too, and the event names only the stage.
    scope: { session_id: e.session_id, task_id: group === "permission" ? undefined : e.task_id, agent_id: e.agent_id, workspace_id: e.workspace_id ?? undefined },
  };
}

function touches(topic: Topic, key: readonly unknown[]): boolean {
  const root = key[0];
  if (typeof root !== "string" || !topic.roots.includes(root)) return false;
  const p = (key[1] ?? {}) as Scope;
  const own = root === "session" ? topic.scope.session_id : root === "task" ? topic.scope.task_id : root === "agent" ? topic.scope.agent_id : undefined;
  const differs = (a: string | undefined, b: string | undefined) => a !== undefined && b !== undefined && a !== b;
  return !(
    differs(p.id, own) ||
    differs(p.session_id, topic.scope.session_id) ||
    differs(p.task_id, topic.scope.task_id) ||
    differs(p.agent_id, topic.scope.agent_id) ||
    differs(p.workspace_id, topic.scope.workspace_id)
  );
}

/**
 * Turns a stream of changes into refetches: collected for `delay` ms, then at most one refetch
 * per query per `minInterval` ms. A query that is still fetching is retried afterwards, because
 * the response on its way may have been read before the change.
 */
export class InvalidationBatcher {
  private topics: Topic[] = [];
  private pending = new Set<string>();
  private last = new Map<string, number>();
  private timer: ReturnType<typeof setTimeout> | null = null;

  constructor(
    private client: QueryClient,
    private delay = 300,
    private minInterval = 1000,
  ) {}

  events(items: readonly AmcEvent[]) {
    const seen = new Set<string>();
    for (const e of items) {
      const t = topicOfEvent(e);
      const id = `${t.roots[1] ?? ""}|${Object.values(t.scope).join("|")}`;
      if (seen.has(id)) continue;
      seen.add(id);
      this.topics.push(t);
    }
    this.arm(this.delay);
  }

  kinds(kinds: readonly string[]) {
    for (const k of kinds) {
      const roots = BY_KIND[k];
      if (!roots) return this.everything(); // a kind this version does not know
      this.topics.push({ roots, scope: {} });
    }
    this.arm(this.delay);
  }

  everything() {
    this.topics = [];
    this.pending.clear();
    this.last.clear();
    void this.client.invalidateQueries();
  }

  dispose() {
    if (this.timer) clearTimeout(this.timer);
    this.timer = null;
  }

  private arm(ms: number) {
    this.timer ??= setTimeout(() => {
      this.timer = null;
      this.flush();
    }, ms);
  }

  private flush() {
    const now = Date.now();
    const queries = this.client.getQueryCache().getAll();
    const topics = this.topics;
    this.topics = [];
    if (topics.length) {
      for (const q of queries) if (topics.some((t) => touches(t, q.queryKey))) this.pending.add(q.queryHash);
    }
    const byHash = new Map(queries.map((q) => [q.queryHash, q]));
    let wait = Infinity;
    for (const hash of [...this.pending]) {
      const q = byHash.get(hash);
      if (!q) {
        this.pending.delete(hash);
        this.last.delete(hash);
        continue;
      }
      const left = (this.last.get(hash) ?? 0) + this.minInterval - now;
      if (q.isActive() && (left > 0 || q.state.fetchStatus === "fetching")) {
        wait = Math.min(wait, Math.max(left, 100));
        continue;
      }
      this.pending.delete(hash);
      this.last.set(hash, now);
      void this.client.invalidateQueries({ predicate: (x) => x.queryHash === hash });
    }
    if (wait !== Infinity) this.arm(wait);
  }
}
