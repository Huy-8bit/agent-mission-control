/**
 * Synthetic data for tests and for `npm run dev:mock`. Nothing here comes from a real session,
 * and nothing here is part of a production build.
 */
import type { ApprovalChange } from "@/api/approval-change";
import { makePlugins } from "./plugin-fixtures";
import type { AccountUsage, AppInfo, ActivityItem, AgentRole, Attachment, Channel, Factory, InboxItem, TaskMessage, TaskRevision, Agent, AmcEvent, Analytics, Approval, Artifact, AuditEntry, DeadLetter, Execution, ExecutionTarget, FileChange, Machine, Notification, Overview, PermissionChange, PowerRequest, Project, ProviderStatus, Repository, Session, Settings, Span, System, Task, TaskDependency, TaskDetail, TaskStatus, Token, ToolCall, Workspace } from "@/api/types";

export const uid = (kind: number, n: number) => `${String(kind).padStart(8, "0")}-0000-4000-8000-${String(n).padStart(12, "0")}`;
const rng = (seed: number) => () => {
  seed = (seed * 1664525 + 1013904223) >>> 0;
  return seed / 2 ** 32;
};

const TRANSITIONS: Partial<Record<TaskStatus, TaskStatus[]>> = {
  DRAFT: ["QUEUED", "READY", "PLANNING", "RUNNING", "BLOCKED", "COMPLETED", "CANCELLED"],
  READY: ["QUEUED", "PLANNING", "RUNNING", "BLOCKED", "COMPLETED", "CANCELLED", "DRAFT"],
  QUEUED: ["READY", "RUNNING", "BLOCKED", "FAILED", "CANCELLED", "DRAFT"],
  RUNNING: ["WAITING_FOR_USER", "BLOCKED", "COMPLETED", "FAILED", "CANCELLED", "INTERRUPTED"],
  WAITING_FOR_USER: ["RUNNING", "QUEUED", "BLOCKED", "COMPLETED", "FAILED", "CANCELLED"],
  WAITING_FOR_APPROVAL: ["RUNNING", "BLOCKED", "COMPLETED", "FAILED", "CANCELLED"],
  BLOCKED: ["READY", "QUEUED", "RUNNING", "COMPLETED", "FAILED", "CANCELLED"],
  FAILED: ["QUEUED", "RETRYING", "RUNNING", "DRAFT", "COMPLETED"],
  INTERRUPTED: ["QUEUED", "RETRYING", "RUNNING", "DRAFT", "COMPLETED"],
  CANCELLED: ["QUEUED", "RUNNING", "DRAFT"],
  COMPLETED: ["RUNNING", "QUEUED"],
  UNKNOWN: ["READY", "RUNNING", "COMPLETED", "FAILED", "CANCELLED"],
};
export const transitions = (s: TaskStatus) => TRANSITIONS[s] ?? [];

export const makeProject = (p: Partial<Project> & { id: string }): Project => ({
  workspace_id: uid(1, 3), name: "", description: "", machine_id: null, machine_name: null, root: null, rules: "", knowledge: [], role_agents: {}, workflow_id: null, model: "", subagent_model: "",
  scan: null, scanned_at: null, created_at: "2026-01-05T08:00:00Z", updated_at: "2026-01-05T08:00:00Z", stats: { tasks_active: 0, sessions_active: 0 }, ...p,
});

export function makeTask(p: Partial<Task> & { id: string; title: string }): Task {
  const status = p.status ?? "READY";
  const at = p.last_activity_at ?? new Date().toISOString();
  return {
    workspace_id: uid(1, 1), project_id: null, repository_id: null, parent_task_id: null, status, status_basis: "user", status_reason: null, origin: "created", provider: null, simulated: false, priority: 1, tags: [], progress: null,
    created_at: at, started_at: null, completed_at: null, last_activity_at: at, source_session_id: null, child_count: 0, child_done_count: 0, blocked_by_count: 0, attempt_count: 0, active_execution_id: null, agent_count: 0, allowed_transitions: transitions(status), workflow: null, stage: null, archived: false, confirmed: false, conversation_id: null, attachment_count: 0, execution_status: null, active_agent_count: 0, ...p,
  };
}
export function makeAttachment(p: Partial<Attachment> & { id: string; name: string }): Attachment {
  return { workspace_id: uid(1, 1), mime: "image/png", kind: "image", size: 1000, sha256: "00", message_count: 0, status: "AVAILABLE", error: null, meta: {}, has_text: false, created_by: "admin", created_at: new Date().toISOString(), task_ids: [], project_ids: [], ...p };
}
export function makeMessage(p: Partial<TaskMessage> & { id: string; text: string }): TaskMessage {
  return { conversation_id: null, session_id: uid(4, 1), agent_id: null, agent_name: null, target: "main_agent", sender_type: "user", sender: "admin", model: "", effort: "", permission_mode: "", status: "QUEUED", mechanism: null, error: null, execution_id: null, created_at: new Date().toISOString(), delivered_at: null, acknowledged_at: null, attachments: [], ...p };
}
export function makeAgent(p: Partial<Agent> & { id: string }): Agent {
  return {
    external_id: null, session_id: uid(4, 1), parent_agent_id: null, parent_known: true, is_main: false, name: null, agent_type: null, role: null, description: null, task_id: null, provider: "claude-code", simulated: false, model: null, status: "RUNNING", status_basis: "reported", activity: null,
    started_at: "2026-01-01T10:00:00.000Z", ended_at: null, last_activity_at: "2026-01-01T10:00:00.000Z", tool_call_count: 0, error_count: 0, files_read: 0, files_modified: 0, result: null, error: null, usage: null, ...p,
  };
}
export function makeSession(p: Partial<Session> & { id: string }): Session {
  return {
    external_id: `ext-${p.id.slice(-4)}`, provider: "claude-code", simulated: false, managed: false, machine: { id: uid(3, 1), name: "workstation" }, workspace: { id: uid(1, 1), name: "Storefront" }, repository: { id: uid(2, 1), name: "storefront-web" }, title: null, cwd: "/work/storefront-web", branch: "main", commit: "9f1c2ab77d03", is_worktree: false, model: null, permission_mode: null, entrypoint: "cli",
    status: "ACTIVE", status_basis: "reported", waiting_for: null, end_reason: null, started_at: "2026-01-01T10:00:00.000Z", ended_at: null, last_activity_at: "2026-01-01T10:00:00.000Z", agent_count: 1, active_agent_count: 1, tool_call_count: 0, error_count: 0, usage: null, task_ids: [], can_resume: false, ...p,
  };
}
export function makeEvent(p: Partial<AmcEvent> & { seq: number }): AmcEvent {
  return {
    event_id: uid(9, p.seq), schema_version: 1, event_type: "tool.completed", timestamp: "2026-01-01T10:00:00.000Z", received_at: "2026-01-01T10:00:00.200Z", provider: "claude-code", machine_id: uid(3, 1), workspace_id: uid(1, 1), session_id: uid(4, 1), source: "hook", basis: "reported", severity: "info", summary: `Event ${p.seq}`, ...p,
  };
}
export function makeApproval(p: Partial<Approval> & { id: string }): Approval {
  return {
    session_id: uid(4, 1), agent_id: null, agent_name: "Main agent", task_id: null, task_title: null, execution_id: null, provider: "claude-code", tool_name: "Bash", action: "Run a command", input: { command: "npm run build" }, reason: null, risk: { level: "medium", reasons: ["Runs a shell command"] }, decidable: true, status: "PENDING",
    requested_at: new Date().toISOString(), expires_at: new Date(Date.now() + 240_000).toISOString(), resolved_at: null, resolved_by: null, resolution_reason: null, simulated: false, ...p,
  };
}

export const MODES = [
  { id: "default", name: "Ask", description: "Reads freely. Asks before edits and commands; the questions arrive under Approvals." },
  { id: "acceptEdits", name: "Accept edits", description: "Changes files in the directory without asking. Still asks before commands." },
  { id: "plan", name: "Plan only", description: "Reads and writes a plan. Changes nothing." },
];
const PATCH = `@@ -12,7 +12,9 @@ export function total(items: Item[]) {
   let sum = 0;
   for (const item of items) {
-    sum += item.price * item.qty;
+    if (item.qty <= 0) continue;
+    sum += Math.round(item.price * 100) * item.qty;
   }
-  return sum;
+  // Money is kept in cents until it is shown.
+  return sum / 100;
 }
`;

export function makeDb() {
  const r = rng(7);
  const T0 = Date.now();
  const ago = (min: number) => new Date(T0 - min * 60_000).toISOString();
  const pick = <T,>(a: readonly T[]): T => a[Math.floor(r() * a.length)] as T;

  const machines: Machine[] = [
    { id: uid(3, 1), hostname: "workstation.local", display_name: "workstation", os: "darwin", arch: "arm64", collector_version: "0.1.0", connected: true, last_seen_at: ago(0.1), created_at: ago(60 * 24 * 20), health: { queued_events: 0, queued_bytes: 0, dropped_events: 0, sent_events: 48213, rss_bytes: 31_400_000, uptime_sec: 188_400, running_executions: 1, max_executions: 2, execution_enabled: true, allowed_roots: ["/work"], capture: "standard", plugin_folder: { path: "/opt/amc/plugins", scanned_at: ago(3), found: [], problems: [{ folder: "broken", issues: [{ code: "manifest_missing", path: ".mcp.json", message: "The plugin has no .mcp.json. Add it with exactly one server below mcpServers." }] }], skipped: ["tests"] }, power: { actions: ["sleep", "shutdown", "restart"], reason: "" } }, power: null },
    { id: uid(3, 2), hostname: "build-02", display_name: "", os: "linux", arch: "amd64", collector_version: "0.1.0", connected: false, last_seen_at: ago(47), created_at: ago(60 * 24 * 6), health: { queued_events: 128, queued_bytes: 88_000, dropped_events: 3, sent_events: 9120, uptime_sec: 40_000, execution_enabled: false, allowed_roots: [], capture: "metadata", last_error: "dial tcp: connection refused" }, power: null },
  ];
  const wsStats = { projects: 0, repositories: 0, machines: 1, sessions_active: 0, sessions_total: 0, tasks_active: 0, agents_active: 0, tool_errors_24h: 0, last_activity_at: null as string | null };
  const workspaces: Workspace[] = [
    { id: uid(1, 1), name: "Storefront", description: "Web shop, checkout and its API.", knowledge: [], rules: "", is_inbox: false, settings: { max_concurrent_executions: 2, default_permission_mode: "default", execution_enabled: true }, created_at: ago(28_000), stats: { ...wsStats, projects: 2, repositories: 2, sessions_active: 3, sessions_total: 41, tasks_active: 6, agents_active: 9, tool_errors_24h: 12, last_activity_at: ago(0.2) } },
    { id: uid(1, 2), name: "Data platform", description: "Pipelines and warehouse models.", knowledge: [], rules: "", is_inbox: false, settings: { max_concurrent_executions: null, default_permission_mode: null, execution_enabled: true }, created_at: ago(20_000), stats: { ...wsStats, projects: 1, repositories: 1, machines: 2, sessions_active: 1, sessions_total: 17, tasks_active: 2, agents_active: 1, tool_errors_24h: 1, last_activity_at: ago(14) } },
    { id: uid(1, 3), name: "Inbox", description: "", knowledge: [], rules: "", is_inbox: true, settings: {}, created_at: ago(30_000), stats: { ...wsStats, repositories: 2, sessions_total: 5, last_activity_at: ago(380) } },
  ];
  const projects: Project[] = [
    makeProject({ id: uid(12, 1), workspace_id: uid(1, 1), name: "Checkout", description: "Cart, payment and receipts", machine_id: uid(3, 1), machine_name: "workstation", root: "/work/storefront-web", knowledge: [{ path: "docs", about: "How the shop works" }] }),
    makeProject({ id: uid(12, 2), workspace_id: uid(1, 1), name: "Catalogue", machine_id: uid(3, 1), machine_name: "workstation", root: "/work/storefront-web", knowledge: [{ path: "catalogue/README.md", about: "Products and prices" }] }),
    makeProject({ id: uid(12, 3), workspace_id: uid(1, 2), name: "Ingest" }),
  ];
  const loc = (m: number, root: string, branch: string | null, is_worktree = false) => ({ machine_id: uid(3, m), machine_name: m === 1 ? "workstation" : "build-02", root, branch, commit: branch ? "9f1c2ab77d03" : null, is_worktree, last_seen_at: ago(3) });
  const repositories: Repository[] = [
    { id: uid(2, 1), workspace_id: uid(1, 1), project_id: uid(12, 1), name: "storefront-web", kind: "git", remote: "git.example.com/shop/storefront-web", sessions_active: 2, sessions_total: 30, last_activity_at: ago(0.2), locations: [loc(1, "/work/storefront-web", "main"), loc(1, "/work/.worktrees/storefront-web-tax", "feat/tax-rounding", true)] },
    { id: uid(2, 2), workspace_id: uid(1, 1), project_id: null, name: "storefront-api", kind: "git", remote: "git.example.com/shop/storefront-api", sessions_active: 1, sessions_total: 11, last_activity_at: ago(6), locations: [loc(1, "/work/storefront-api", "main")] },
    { id: uid(2, 3), workspace_id: uid(1, 2), project_id: uid(12, 3), name: "warehouse", kind: "git", remote: "git.example.com/data/warehouse", sessions_active: 1, sessions_total: 17, last_activity_at: ago(14), locations: [loc(1, "/work/warehouse", "main"), loc(2, "/srv/build/warehouse", "nightly")] },
    { id: uid(2, 4), workspace_id: uid(1, 3), project_id: null, name: "notes", kind: "directory", remote: null, sessions_active: 0, sessions_total: 4, last_activity_at: ago(380), locations: [loc(1, "/home/dev/notes", null)] },
    { id: uid(2, 5), workspace_id: uid(1, 3), project_id: null, name: "dotfiles", kind: "git", remote: null, sessions_active: 0, sessions_total: 1, last_activity_at: null, locations: [loc(1, "/home/dev/dotfiles", "main")] },
  ];

  const cap = (level: "full" | "partial" | "experimental" | "unsupported", note?: string) => ({ level, ...(note ? { note } : {}) });
  const claude: ProviderStatus["descriptor"] = {
    id: "claude-code", name: "Claude Code", execution_modes: MODES, capabilities: {
      session_discovery: cap("full"), task_discovery: cap("partial", "Not every session uses the provider's task list"), agent_lifecycle: cap("full"), subagent_observation: cap("full"), tool_observation: cap("full"), command_observation: cap("partial", "The exit code is only in the error text of a failure"), file_observation: cap("partial", "Files changed by shell commands are not seen"),
      usage_reporting: cap("experimental", "Read from the session log"), cost_reporting: cap("partial", "A client-side estimate, not a bill"), approval_observation: cap("full"), worktrees: cap("full"), agent_definitions: cap("full"), run_callbacks: cap("full"), history_import: cap("experimental"), task_execution: cap("full"), session_cancel: cap("partial", "Managed runs only"), session_resume: cap("partial"), session_pause: cap("unsupported"), approval_handling: cap("partial", "Managed runs only"), live_permission_mode: cap("partial", "Managed runs only"),
    },
  };
  const mock: ProviderStatus["descriptor"] = { id: "mock", name: "Mock", simulated: true, execution_modes: MODES.slice(0, 1), capabilities: Object.fromEntries(Object.keys(claude.capabilities).filter((k) => k !== "session_pause").map((k) => [k, cap(k === "worktrees" || k === "agent_definitions" ? "unsupported" : "full")])) };
  const providers: ProviderStatus[] = [
    { machine_id: uid(3, 1), machine_name: "workstation", machine_connected: true, descriptor: claude, installed: true, version: "2.1.358", logged_in: true, detail: "Subscription login", updated_at: ago(0.2), last_event_at: ago(0.1) },
    { machine_id: uid(3, 1), machine_name: "workstation", machine_connected: true, descriptor: mock, installed: true, version: null, logged_in: null, detail: "", updated_at: ago(0.2), last_event_at: ago(90) },
    { machine_id: uid(3, 2), machine_name: "build-02", machine_connected: false, descriptor: claude, installed: true, version: "2.1.351", logged_in: null, detail: "", updated_at: ago(47), last_event_at: ago(49) },
  ];
  const targets: ExecutionTarget[] = [
    { machine_id: uid(3, 1), machine_name: "workstation", provider: "claude-code", provider_name: "Claude Code", simulated: false, available: true, reason: "", allowed_roots: ["/work"], execution_modes: MODES, models: [{ id: "opus", name: "Opus", tier: "strong" }, { id: "sonnet", name: "Sonnet", tier: "balanced" }, { id: "haiku", name: "Haiku", tier: "fast" }], efforts: ["low", "high"], approvals: true, assistant: true, worktrees: true, agent_definitions: true },
    { machine_id: uid(3, 1), machine_name: "workstation", provider: "mock", provider_name: "Mock", simulated: true, available: true, reason: "", allowed_roots: ["/work"], execution_modes: MODES.slice(0, 1), models: [], efforts: [], approvals: true, assistant: true, worktrees: false, agent_definitions: false },
    { machine_id: uid(3, 2), machine_name: "build-02", provider: "claude-code", provider_name: "Claude Code", simulated: false, available: false, reason: "The machine is offline", allowed_roots: [], execution_modes: MODES, models: [], efforts: [], approvals: true, assistant: true, worktrees: true, agent_definitions: true },
  ];

  const usage = (k: number, cost: number | null = null) => ({ input_tokens: 41_000 * k, output_tokens: 6200 * k, cache_read_tokens: 910_000 * k, cache_creation_tokens: 52_000 * k, estimated_cost_usd: cost });
  const web = { workspace: { id: uid(1, 1), name: "Storefront" }, repository: { id: uid(2, 1), name: "storefront-web" } };
  const apiRepo = { workspace: { id: uid(1, 1), name: "Storefront" }, repository: { id: uid(2, 2), name: "storefront-api" } };
  const wh = { workspace: { id: uid(1, 2), name: "Data platform" }, repository: { id: uid(2, 3), name: "warehouse" }, cwd: "/work/warehouse" };
  const sessions: Session[] = [
    makeSession({ id: uid(4, 1), ...web, title: "Fix rounding of tax in the cart total", managed: true, status: "WAITING_FOR_APPROVAL", waiting_for: "Permission to run a command", started_at: ago(24), last_activity_at: ago(0.4), model: "claude-opus-5-6", permission_mode: "default", agent_count: 8, active_agent_count: 4, tool_call_count: 61, error_count: 3, usage: usage(1, 1.84), task_ids: [uid(5, 1)] }),
    makeSession({ id: uid(4, 2), ...web, title: "Move product images to the new CDN path", status: "ACTIVE", started_at: ago(51), last_activity_at: ago(0.2), branch: "feat/image-paths", model: "claude-sonnet-5-6", agent_count: 5, active_agent_count: 3, tool_call_count: 112, error_count: 7, usage: usage(2), task_ids: [uid(5, 7)] }),
    makeSession({ id: uid(4, 3), ...apiRepo, cwd: "/work/storefront-api", title: null, status: "IDLE", status_basis: "inferred", started_at: null, last_activity_at: ago(33), branch: null, commit: null, agent_count: 1, active_agent_count: 0, tool_call_count: 14, task_ids: [uid(5, 8)] }),
    makeSession({ id: uid(4, 4), ...wh, title: "Audit every dbt model for unused columns", status: "ACTIVE", started_at: ago(95), last_activity_at: ago(1), agent_count: 214, active_agent_count: 23, tool_call_count: 3180, error_count: 41, usage: usage(19), task_ids: [uid(5, 9)] }),
    makeSession({ id: uid(4, 5), ...web, title: "Demo run", provider: "mock", simulated: true, status: "ENDED", started_at: ago(130), ended_at: ago(118), last_activity_at: ago(118), end_reason: "completed", agent_count: 4, active_agent_count: 0, tool_call_count: 25, error_count: 1, can_resume: true, managed: true, task_ids: [uid(5, 10)] }),
    makeSession({ id: uid(4, 6), ...wh, machine: { id: uid(3, 2), name: "build-02" }, title: "Backfill orders for March", status: "STALE", status_basis: "inferred", started_at: ago(300), last_activity_at: ago(49), agent_count: 2, active_agent_count: 0, tool_call_count: 40 }),
    makeSession({ id: uid(4, 7), ...web, title: "Add a CSV export to the order list", managed: true, started_at: ago(18), last_activity_at: ago(0.3), model: "claude-opus-5-6", agent_count: 5, active_agent_count: 3, tool_call_count: 65, task_ids: [uid(5, 15)] }),
    ...Array.from({ length: 60 }, (_, i): Session => {
      const start = 200 + i * 47;
      const len = 4 + Math.floor(r() * 60);
      return makeSession({ id: uid(4, 100 + i), ...pick([web, apiRepo, wh]), title: pick(["Add tests for the price formatter", "Explain the retry logic", "Upgrade the router", "Refactor checkout form state", "Investigate a slow query", "Write release notes", "Remove dead feature flags"]), status: pick(["ENDED", "ENDED", "ENDED", "UNKNOWN"] as const), status_basis: pick(["reported", "reported", "inferred"] as const), started_at: ago(start), ended_at: r() > 0.2 ? ago(start - len) : null, last_activity_at: ago(start - len), agent_count: 1 + Math.floor(r() * 6), active_agent_count: 0, tool_call_count: Math.floor(r() * 160), error_count: Math.floor(r() * 5), usage: r() > 0.4 ? usage(r() * 2) : null, can_resume: r() > 0.5 });
    }),
  ];

  const S1 = uid(4, 1);
  const ag = (n: number, p: Partial<Agent>) => makeAgent({ id: uid(6, n), session_id: S1, started_at: ago(20), last_activity_at: ago(0.5), tool_call_count: Math.floor(r() * 30), files_read: Math.floor(r() * 20), ...p });
  const agents: Agent[] = [
    ag(1, { is_main: true, name: "Main agent", started_at: ago(24), task_id: uid(5, 1), activity: "Waiting for permission to run the build", model: "claude-opus-5-6", usage: usage(0.6), files_modified: 4 }),
    ag(2, { parent_agent_id: uid(6, 1), agent_type: "explore", name: "Find every price calculation", description: "Search the repository for code that adds up prices and list the files.", status: "COMPLETED", ended_at: ago(17), result: "Found 6 places. Two of them round per line, four round the total." }),
    ag(3, { parent_agent_id: uid(6, 1), agent_type: "general-purpose", name: "Write tests for tax rounding", activity: "Edit src/cart/total.test.ts", files_modified: 2 }),
    ag(4, { parent_agent_id: uid(6, 1), agent_type: "general-purpose", name: "Check the receipt template", status: "FAILED", ended_at: ago(9), error_count: 3, error: "Template compiler exited with code 1: unknown helper 'currency'" }),
    ag(5, { parent_agent_id: uid(6, 3), agent_type: "explore", name: "Collect tax rules by country", activity: "Read docs/tax.md", started_at: ago(6) }),
    ag(6, { parent_agent_id: uid(6, 3), agent_type: "explore", name: "Look for existing fixtures", status: "COMPLETED", started_at: ago(7), ended_at: ago(5) }),
    ag(7, { parent_known: false, agent_type: "code-review", name: null, activity: "Grep \"toFixed\"", started_at: ago(3) }),
    ag(8, { parent_agent_id: uid(6, 5), agent_type: null, name: null, status: "UNKNOWN", status_basis: "inferred", started_at: null, tool_call_count: 0 }),
  ];
  const S2 = uid(4, 2);
  const s2 = ["Main agent", "Rewrite image component", "Update snapshot tests", "Scan stylesheets for old paths", "Check redirects"];
  s2.forEach((name, i) => agents.push(ag(20 + i, { session_id: S2, name, is_main: i === 0, parent_agent_id: i ? uid(6, 20) : null, agent_type: i ? "general-purpose" : null, status: i === 2 || i === 4 ? "COMPLETED" : "RUNNING", ended_at: i === 2 || i === 4 ? ago(12) : null, started_at: ago(50 - i * 6) })));
  agents.push(ag(30, { session_id: uid(4, 3), is_main: true, name: null, status: "IDLE", status_basis: "inferred", started_at: null }));
  // A main agent with workers in different states. Made without ag(), so that the random numbers of the rest stay the same.
  const S7 = uid(4, 7);
  const w = (n: number, p: Partial<Agent>) => makeAgent({ id: uid(6, n), session_id: S7, task_id: uid(5, 15), parent_agent_id: uid(6, 50), agent_type: "general-purpose", started_at: ago(14), last_activity_at: ago(0.3), ...p });
  agents.push(
    w(50, { is_main: true, name: "Main agent", parent_agent_id: null, agent_type: null, started_at: ago(18), activity: "Task Check the exported columns", model: "claude-opus-5-6", tool_call_count: 23 }),
    w(51, { name: "Build the export endpoint", description: "Add the endpoint that returns the orders as CSV.", role: "implementer", model: "claude-sonnet-5-6", activity: "Edit src/orders/export.ts", tool_call_count: 17, files_modified: 2 }),
    w(52, { name: "Add the download button", description: "Put a download button on the order list.", role: "implementer", activity: "Bash npm test -- src/orders", started_at: ago(9), tool_call_count: 9, files_modified: 1 }),
    w(53, { name: "Find where orders are listed", description: "List the files that show or load orders.", agent_type: "explore", model: "claude-haiku-5-5", status: "COMPLETED", ended_at: ago(11), result: "The list is built in src/orders/list.tsx.\n\nTwo queries load it.", tool_call_count: 12 }),
    w(54, { name: "Check the column names with finance", description: "Compare the columns with the finance report.", role: "reviewer", model: "claude-opus-5-6", status: "FAILED", ended_at: ago(6), error: "The finance report template was not found", error_count: 1, tool_call_count: 4 }),
  );
  const S4 = uid(4, 4);
  agents.push(ag(1000, { session_id: S4, is_main: true, name: "Main agent", started_at: ago(95) }));
  for (let i = 1; i < 214; i++) {
    const parent = i <= 12 ? 1000 : 1000 + 1 + ((i * 7) % 12);
    const st = i % 9 === 0 ? "RUNNING" : i % 31 === 0 ? "FAILED" : "COMPLETED";
    agents.push(ag(1000 + i, { session_id: S4, parent_agent_id: uid(6, parent), agent_type: i <= 12 ? "general-purpose" : "explore", name: i <= 12 ? `Schema ${["orders", "customers", "stock", "billing", "web", "ads", "email", "returns", "tax", "staff", "suppliers", "forecast"][i - 1] ?? ""}` : `Model ${i}`, status: st, started_at: ago(90 - i / 3), ended_at: st === "RUNNING" ? null : ago(85 - i / 3) }));
  }
  agents.push(ag(40, { session_id: uid(4, 5), is_main: true, name: "Main agent", provider: "mock", simulated: true, status: "COMPLETED", started_at: ago(130), ended_at: ago(118) }));

  const tk = (n: number, title: string, p: Partial<Task> = {}) => makeTask({ id: uid(5, n), title, repository_id: uid(2, 1), created_at: ago(400), last_activity_at: ago(n * 9), ...p });
  const tasks: Task[] = [
    tk(1, "Fix rounding of tax in the cart total", { status: "WAITING_FOR_APPROVAL", status_basis: "reported", status_reason: "The agent asks to run a command", provider: "claude-code", priority: 2, tags: ["checkout", "bug"], progress: { value: 0.5, source: "acceptance_criteria", confidence: "medium", note: "2 of 4 criteria checked" }, started_at: ago(24), last_activity_at: ago(0.4), attempt_count: 2, active_execution_id: uid(7, 2), agent_count: 8, source_session_id: S1, child_count: 3, child_done_count: 1, project_id: uid(12, 1) }),
    tk(2, "Cover tax rounding with table tests", { status: "RUNNING", status_basis: "reported", parent_task_id: uid(5, 1), origin: "discovered", provider: "claude-code", started_at: ago(12), last_activity_at: ago(1) }),
    tk(3, "List all places that round prices", { status: "COMPLETED", status_basis: "reported", parent_task_id: uid(5, 1), origin: "discovered", provider: "claude-code", started_at: ago(22), completed_at: ago(17), last_activity_at: ago(17) }),
    tk(4, "Update the receipt template", { status: "BLOCKED", status_basis: "reported", status_reason: "The template helper is missing", parent_task_id: uid(5, 1), started_at: ago(15), last_activity_at: ago(9), blocked_by_count: 1 }),
    tk(5, "Release the checkout fix", { status: "READY", priority: 3, tags: ["release"], blocked_by_count: 2 }),
    tk(6, "Write the change note for support", { status: "DRAFT", priority: 0, blocked_by_count: 1 }),
    tk(7, "Move product images to the new CDN path", { status: "RUNNING", status_basis: "inferred", origin: "inferred", provider: "claude-code", started_at: ago(51), last_activity_at: ago(0.2), agent_count: 5, source_session_id: S2 }),
    tk(8, "Session in storefront-api", { status: "UNKNOWN", status_basis: "inferred", status_reason: "The session has been quiet for 33 minutes", origin: "inferred", provider: "claude-code", repository_id: uid(2, 2), last_activity_at: ago(33), agent_count: 1 }),
    tk(9, "Audit every dbt model for unused columns", { workspace_id: uid(1, 2), repository_id: uid(2, 3), status: "RUNNING", status_basis: "inferred", origin: "inferred", provider: "claude-code", started_at: ago(95), last_activity_at: ago(1), agent_count: 214 }),
    tk(10, "Demo run", { status: "WAITING_FOR_USER", status_basis: "measured", status_reason: "The run finished. Check the result.", provider: "mock", simulated: true, started_at: ago(130), last_activity_at: ago(118), attempt_count: 1, progress: { value: 0.9, source: "reported", confidence: "high" } }),
    tk(11, "Backfill orders for March", { workspace_id: uid(1, 2), repository_id: uid(2, 3), status: "FAILED", status_basis: "measured", status_reason: "Process exited with code 1", provider: "claude-code", started_at: ago(320), completed_at: ago(290), attempt_count: 1 }),
    tk(12, "Remove the old coupon endpoint", { status: "COMPLETED", status_basis: "user", repository_id: uid(2, 2), started_at: ago(900), completed_at: ago(820), last_activity_at: ago(820) }),
    tk(13, "Describe the pricing rules", { status: "CANCELLED", status_basis: "user", origin: "mcp", last_activity_at: ago(1300) }),
    tk(14, "Try the new bundler", { status: "INTERRUPTED", status_basis: "inferred", origin: "inferred", provider: "claude-code", started_at: ago(700), last_activity_at: ago(650), status_reason: "The session ended while a turn was running" }),
    tk(15, "Add a CSV export to the order list", { status: "RUNNING", status_basis: "reported", provider: "claude-code", started_at: ago(18), last_activity_at: ago(0.3), attempt_count: 1, active_execution_id: uid(7, 5), agent_count: 5, source_session_id: uid(4, 7), project_id: uid(12, 1) }),
  ];
  const deps: TaskDependency[] = [
    { task_id: uid(5, 4), depends_on_id: uid(5, 3) }, { task_id: uid(5, 5), depends_on_id: uid(5, 1) }, { task_id: uid(5, 5), depends_on_id: uid(5, 4) }, { task_id: uid(5, 6), depends_on_id: uid(5, 5) }, { task_id: uid(5, 5), depends_on_id: uid(5, 12) },
  ];

  const exec = (p: Partial<Execution> & { id: string; task_id: string }): Execution => ({ attempt: 1, machine_id: uid(3, 1), provider: "claude-code", session_id: null, status: "COMPLETED", status_reason: null, config: { provider: "claude-code", machine_id: uid(3, 1), cwd: "/work/storefront-web", use_worktree: true, permission_mode: "default", max_duration_sec: 3600, accept_provider_result: false }, resume: false, requested_at: ago(60), started_at: ago(60), ended_at: null, exit_code: null, provider_outcome: null, result: null, error: null, estimated_cost_usd: null, cancel_requested_at: null, can_cancel: false, context: [], deliveries: [], ...p });
  const executions: Execution[] = [
    exec({ id: uid(7, 1), task_id: uid(5, 1), status: "FAILED", requested_at: ago(80), started_at: ago(79), ended_at: ago(74), exit_code: 1, provider_outcome: "error", error: "The directory has uncommitted changes, so no worktree was made.", estimated_cost_usd: 0.12 }),
    exec({ id: uid(7, 2), task_id: uid(5, 1), attempt: 2, status: "RUNNING", requested_at: ago(25), started_at: ago(24), session_id: S1, can_cancel: true }),
    exec({ id: uid(7, 3), task_id: uid(5, 10), provider: "mock", requested_at: ago(131), started_at: ago(130), ended_at: ago(118), exit_code: 0, provider_outcome: "success", result: "All steps of the demo finished.", session_id: uid(4, 5) }),
    exec({ id: uid(7, 4), task_id: uid(5, 11), status: "FAILED", requested_at: ago(321), started_at: ago(320), ended_at: ago(290), exit_code: 1, provider_outcome: "error", error: "Process exited with code 1" }),
  ];
  // Who does the runs that are going on: decided by the server for one, chosen by a person for the other.
  Object.assign(executions[1]?.config ?? {}, { team: "lead", team_auto: true });
  executions.push(exec({ id: uid(7, 5), task_id: uid(5, 15), status: "RUNNING", requested_at: ago(19), started_at: ago(18), session_id: uid(4, 7), can_cancel: true, config: { provider: "claude-code", machine_id: uid(3, 1), cwd: "/work/storefront-web", permission_mode: "acceptEdits", team: "lead", workers: [{ key: "architect", name: "Architect", model: "opus", effort: "", read_only: true }, { key: "implementer", name: "Implementer", model: "", effort: "", read_only: false }, { key: "reviewer", name: "Reviewer", model: "opus", effort: "", read_only: true }] } }));
  const detail: Record<string, Partial<TaskDetail>> = {
    [uid(5, 15)]: { description: "Let a person download the order list as a CSV file." },
    [uid(5, 1)]: {
      description: "The cart total is one cent off for some carts with several tax rates. Find out why, fix it, and cover it with tests.\n\nDo not change how prices are stored.",
      plan: "1. Find every place that adds up prices\n2. Decide where rounding belongs\n3. Fix the total and the receipt\n4. Add table tests",
      acceptance_criteria: [{ text: "Totals match the sum of the rounded lines", done: true }, { text: "A table test covers at least five tax rates", done: true }, { text: "The receipt shows the same total as the cart", done: false }, { text: "No change to stored prices", done: false }],
    },
    [uid(5, 11)]: { error: "Process exited with code 1\npsycopg.errors.UndefinedColumn: column \"order_ts\" does not exist", description: "Load the missing orders." },
    [uid(5, 10)]: { result: "All steps of the demo finished.", description: "Shows what a finished run looks like." },
  };

  const cmds = ["npm test -- src/cart", "git status --short", "npx tsc --noEmit", "rg -n 'toFixed' src", "npm run build", "cat package.json"];
  const files = ["src/cart/total.ts", "src/cart/total.test.ts", "src/receipt/template.ts", "src/lib/money.ts", "docs/tax.md", "src/cart/line-item.tsx"];
  const toolCalls: ToolCall[] = [];
  const perAgent: [number, number, number][] = [[1, 18, 24], [2, 9, 20], [3, 12, 14], [4, 6, 13], [5, 5, 6], [6, 3, 7], [7, 5, 3]];
  let tn = 0;
  for (const [a, count, from] of perAgent) {
    const agent = agents.find((x) => x.id === uid(6, a));
    const until = agent?.ended_at ? (T0 - Date.parse(agent.ended_at)) / 60_000 : 0.6;
    for (let i = 0; i < count; i++) {
      tn++;
      const kind = pick(["command", "file_read", "file_read", "search", "file_write"] as const);
      const start = from - ((from - until) * (i + 0.15 + r() * 0.3)) / count;
      const dur = Math.min(((from - until) / count) * 60_000 * 0.6, kind === "command" ? 1500 + r() * 45_000 : 20 + r() * 400);
      const failed = r() < 0.09;
      const command = kind === "command" ? pick(cmds) : null;
      const file = pick(files);
      const last = i === count - 1 && (a === 3 || a === 5);
      toolCalls.push({
        id: uid(8, tn), session_id: S1, agent_id: uid(6, a), name: { command: "Bash", file_read: "Read", search: "Grep", file_write: "Edit" }[kind], kind, status: last ? "RUNNING" : failed ? "FAILED" : "COMPLETED", input_summary: command ?? (kind === "search" ? "toFixed|Math.round" : file), input: command ? { command, description: "Synthetic example" } : { file_path: `/work/storefront-web/${file}` },
        output_excerpt: last ? null : command ? "PASS src/cart/total.test.ts\n  12 passed, 0 failed\n" : null, truncated: r() > 0.8, error: failed && !last ? "Exit code 1\nsrc/receipt/template.ts:14 unknown helper 'currency'" : null, command, exit_code: command && !last ? (failed ? 1 : i % 3 ? 0 : null) : null,
        started_at: ago(start), ended_at: last ? null : new Date(T0 - start * 60_000 + dur).toISOString(), duration_ms: last ? null : Math.round(dur),
      });
    }
  }
  toolCalls.sort((a, b) => (b.started_at ?? "").localeCompare(a.started_at ?? ""));

  const spans: Span[] = [
    { id: "s1", parent_id: null, kind: "session", ref_id: S1, name: "Fix rounding of tax in the cart total", detail: null, status: "WAITING_FOR_APPROVAL", started_at: ago(24), ended_at: null, estimated_end: false },
    ...agents.filter((a) => a.session_id === S1 && a.started_at).map((a): Span => ({ id: a.id, parent_id: a.parent_agent_id ?? "s1", kind: "agent", ref_id: a.id, name: a.name ?? a.agent_type ?? "Agent", detail: a.description, status: a.status, started_at: a.started_at ?? "", ended_at: a.ended_at, estimated_end: false })),
    ...toolCalls.map((c, i): Span => ({ id: c.id, parent_id: c.agent_id, kind: c.kind === "command" ? "command" : "tool", ref_id: c.id, name: c.command ?? `${c.name} ${c.input_summary ?? ""}`, detail: c.input_summary, status: c.status, started_at: c.started_at ?? "", ended_at: c.ended_at, estimated_end: i % 17 === 5 })),
    { id: "ap1", parent_id: uid(6, 1), kind: "approval", ref_id: uid(10, 1), name: "Permission: rm -rf dist && npm run build", detail: null, status: "PENDING", started_at: ago(0.4), ended_at: null, estimated_end: false },
    { id: "ap0", parent_id: uid(6, 1), kind: "approval", ref_id: uid(10, 5), name: "Permission: npm install decimal.js", detail: null, status: "REJECTED", started_at: ago(12), ended_at: ago(10.4), estimated_end: false },
    { id: "id1", parent_id: uid(6, 1), kind: "idle", name: "Idle", detail: null, status: "IDLE", started_at: ago(10.2), ended_at: ago(8.6), estimated_end: false },
  ];

  const change = (n: number, path: string, c: FileChange["change"], added: number | null, removed: number | null, patch: string | null, min: number): FileChange => ({ id: uid(11, n), session_id: S1, agent_id: uid(6, 1), tool_call_id: null, task_id: uid(5, 1), path: `/work/storefront-web/${path}`, relative_path: path, change: c, added, removed, patch, at: ago(min) });
  const changes: FileChange[] = [
    change(1, "src/cart/total.ts", "modified", 4, 2, PATCH, 8),
    change(2, "src/cart/total.ts", "modified", 1, 1, "@@ -1,3 +1,3 @@\n-import { Item } from './item';\n+import type { Item } from './item';\n \n export function total(items: Item[]) {\n", 6),
    change(3, "src/cart/total.test.ts", "created", 6, 0, "--- /dev/null\n+++ b/src/cart/total.test.ts\n@@ -0,0 +1,6 @@\n+import { total } from './total';\n+\n+test.each([[0.07, 107], [0.19, 119]])('rate %s', (rate, expected) => {\n+  expect(total([{ price: 1, qty: 1, rate }])).toBe(expected / 100);\n+});\n+\n", 5),
    change(4, "src/receipt/legacy.ts", "deleted", null, null, null, 4),
    change(5, "docs/tax.md", "read", null, null, null, 6),
  ];
  const artifacts: Artifact[] = [
    { id: uid(13, 1), kind: "diff", title: "Git diff of attempt 2", mime: "text/x-diff", size: 812, uri: null, truncated: false, task_id: uid(5, 1), session_id: S1, agent_id: null, execution_id: uid(7, 2), created_at: ago(3), content: `diff --git a/src/cart/total.ts b/src/cart/total.ts\nindex 1a2b3c..4d5e6f 100644\n--- a/src/cart/total.ts\n+++ b/src/cart/total.ts\n${PATCH}` },
    { id: uid(13, 2), kind: "test_result", title: "Unit tests", mime: "text/plain", size: 96, uri: null, truncated: false, task_id: uid(5, 1), session_id: S1, agent_id: uid(6, 3), execution_id: null, created_at: ago(4), content: "Test files  14 passed\nTests       112 passed\nDuration    3.10 s" },
    { id: uid(13, 3), kind: "summary", title: "Where prices are rounded", mime: "text/markdown", size: 240, uri: null, truncated: true, task_id: uid(5, 1), session_id: S1, agent_id: uid(6, 2), execution_id: null, created_at: ago(17), content: "# Findings\n\nTwo places round per line, four round the total. <script>alert(1)</script> stays text." },
    { id: uid(13, 4), kind: "link", title: "Design note", mime: "text/uri-list", size: 0, uri: "https://example.com/design/tax", truncated: false, task_id: null, session_id: null, agent_id: null, execution_id: null, created_at: ago(400) },
  ];
  const approvals: Approval[] = [
    makeApproval({ id: uid(10, 1), agent_id: uid(6, 1), task_id: uid(5, 1), task_title: "Fix rounding of tax in the cart total", execution_id: uid(7, 2), action: "Remove the old build and build again", input: { command: "rm -rf dist && npm run build", description: "Clean build" }, risk: { level: "high", reasons: ["Deletes files recursively or by force"] }, requested_at: ago(0.4) }),
    makeApproval({ id: uid(10, 2), session_id: S1, agent_name: "Write tests for tax rounding", action: "Run the cart tests", input: { command: "npm test -- src/cart" }, requested_at: ago(0.2), task_id: uid(5, 1), task_title: "Fix rounding of tax in the cart total" }),
    makeApproval({ id: uid(10, 3), session_id: S2, tool_name: "WebFetch", action: "Fetch a page", input: { url: "https://example.com/cdn/migration" }, decidable: false, expires_at: null, agent_name: null, risk: { level: "medium", reasons: ["Uses the network"] }, requested_at: ago(2) }),
    makeApproval({ id: uid(10, 4), status: "APPROVED", resolved_at: ago(20), resolved_by: "admin", requested_at: ago(20.5), action: "Type check", input: { command: "npx tsc --noEmit" } }),
    makeApproval({ id: uid(10, 5), status: "REJECTED", resolved_at: ago(10.4), resolved_by: "admin", resolution_reason: "No new dependency for this", requested_at: ago(12), action: "Install a package", input: { command: "npm install decimal.js" }, risk: { level: "medium", reasons: ["Installs software"] } }),
    makeApproval({ id: uid(10, 6), session_id: S2, status: "RESOLVED_EXTERNALLY", decidable: false, resolved_at: ago(31), requested_at: ago(32), action: "Edit a file", tool_name: "Edit", input: { file_path: "/work/storefront-web/src/image.tsx" }, risk: { level: "low", reasons: ["Changes a file in the working directory"] } }),
    makeApproval({ id: uid(10, 8), status: "WITHDRAWN", decidable: false, resolved_at: ago(20), requested_at: ago(21), action: "Run a command", input: { command: "npm run lint" }, resolution_reason: "The permission mode changed to acceptEdits while this waited" }),
    makeApproval({ id: uid(10, 7), status: "EXPIRED", resolved_at: ago(900), requested_at: ago(905), action: "Push the branch", input: { command: "git push origin feat/tax" }, risk: { level: "medium", reasons: ["Pushes to a remote repository"] } }),
  ];

  const events: AmcEvent[] = [];
  const types: [string, string][] = [["tool.started", "Bash npm test"], ["tool.completed", "Read src/cart/total.ts"], ["message.assistant", "The rounding happens twice. I will move it to one place."], ["agent.started", "explore: Collect tax rules by country"], ["file.modified", "src/cart/total.ts +4 -2"], ["usage.updated", "claude-opus-5-6, 1.2k output tokens"], ["agent.completed", "Find every price calculation"], ["session.updated", "Session is active"]];
  for (let i = 1; i <= 900; i++) {
    const s = pick([S1, S1, S2, S4]);
    const [type, summary] = i % 37 === 0 ? ["tool.failed", "Bash npm run build: exit code 1"] : i % 53 === 0 ? ["approval.requested", "Bash: rm -rf dist && npm run build"] : pick(types);
    const a = s === S1 ? pick(agents.slice(0, 7)) : undefined;
    events.push(makeEvent({ seq: i, event_type: type ?? "", summary: summary ?? "", session_id: s, session_title: sessions.find((x) => x.id === s)?.title ?? null, workspace_id: s === S4 ? uid(1, 2) : uid(1, 1), agent_id: a?.id, agent_name: a ? (a.name ?? a.agent_type) : null, task_id: s === S1 ? uid(5, 1) : undefined, correlation_id: type?.startsWith("tool") ? `toolu_${Math.floor(i / 3)}` : undefined, severity: type === "tool.failed" ? "error" : type === "approval.requested" ? "warn" : "info", basis: type === "session.updated" ? "inferred" : "reported", timestamp: ago((900 - i) * 0.03 + 0.1), received_at: ago((900 - i) * 0.03), payload: { name: "Bash", note: "Synthetic payload", index: i } }));
  }

  const trend = Array.from({ length: 24 }, (_, i) => { const c = Math.round((i > 7 ? 60 : 8) * (0.5 + r())); return { at: new Date(Math.floor(T0 / 3_600_000 - 23 + i) * 3_600_000).toISOString(), sessions: Math.round(c / 14), tool_calls: c * 3, tool_errors: Math.round(c * 0.12 * r() * 2) }; });
  for (const t of tasks) t.active_agent_count = agents.filter((a) => a.task_id === t.id && a.status === "RUNNING").length;
  const overview: Overview = {
    counts: { workspaces: 3, projects: 3, machines_connected: 1, machines_total: 2, sessions_active: 4, sessions_total: 38, tasks_running: 3, tasks_waiting: 2, tasks_blocked: 1, tasks_completed: 9, tasks_failed: 1, approvals_pending: 3, agents_active: 30, subagents_active: 26 },
    active_tasks: tasks.filter((t) => ["RUNNING", "WAITING_FOR_APPROVAL", "WAITING_FOR_USER", "BLOCKED", "QUEUED"].includes(t.status)).map((t) => ({
      ...t, agents_active: agents.filter((a) => a.task_id === t.id && a.status === "RUNNING").length, approvals_pending: t.id === uid(5, 1) ? 2 : 0, branch: t.repository_id ? "feat/tax" : null, current_stage: null,
      activity: t.id === uid(5, 1) ? { name: "Bash", summary: "npm test -- src/cart", status: "RUNNING", agent_name: "Write tests for tax rounding", at: ago(0.3) } : null,
    })),
    active_agents: agents.filter((a) => a.status === "RUNNING").slice(0, 50), recent_tasks: tasks.filter((t) => ["COMPLETED", "FAILED"].includes(t.status)),
    trend, trend_bucket: "hour",
    workspaces: workspaces.map((w, i) => ({ id: w.id, name: w.name, sessions_active: w.stats.sessions_active, agents_active: w.stats.agents_active, tasks_active: w.stats.tasks_active, tool_calls: [1840, 3220, 12][i] ?? 0, tool_errors: [31, 41, 0][i] ?? 0, approvals_pending: i ? 0 : 3, last_activity_at: w.stats.last_activity_at })),
    providers,
    attention: [
      { kind: "approval", id: uid(10, 1), title: "rm -rf dist && npm run build", detail: "Fix rounding of tax in the cart total", at: ago(0.4) }, { kind: "approval", id: uid(10, 2), title: "npm test -- src/cart", detail: "Fix rounding of tax in the cart total", at: ago(0.2) },
      { kind: "task_waiting", id: uid(5, 10), title: "Demo run", detail: "The run finished. Check the result.", at: ago(118) }, { kind: "task_failed", id: uid(5, 11), title: "Backfill orders for March", detail: "Process exited with code 1", at: ago(290) }, { kind: "task_blocked", id: uid(5, 4), title: "Update the receipt template", detail: "The template helper is missing", at: ago(9) }, { kind: "machine_offline", id: uid(3, 2), title: "build-02", at: ago(47) },
    ],
  };
  const m = (value: number | null, basis: "measured" | "estimated" | "inferred" | "unavailable" = value === null ? "unavailable" : "measured", note?: string) => ({ value, basis, ...(note ? { note } : {}) });
  const analytics: Analytics = {
    summary: { task_completion_rate: m(0.71), task_failure_rate: m(0.08), avg_execution_ms: m(1_284_000), avg_session_ms: m(2_360_000, "inferred", "Sessions without a seen end count until their last activity"), avg_task_wait_ms: m(412_000), avg_approval_wait_ms: m(74_000), retry_rate: m(0.12), tool_error_rate: m(0.023), max_concurrent_agents: m(27), agent_utilization: m(null, "unavailable", "Needs agents with a known start and end"), estimated_cost_usd: m(18.42, "estimated", "Reported by the provider's client for managed runs only") },
    tasks_by_status: [{ status: "COMPLETED", count: 34 }, { status: "RUNNING", count: 3 }, { status: "WAITING_FOR_USER", count: 2 }, { status: "FAILED", count: 4 }, { status: "CANCELLED", count: 5 }, { status: "BLOCKED", count: 1 }],
    tools: [["Read", 2210, 4, 38, 120], ["Bash", 1480, 71, 6400, 48_000], ["Grep", 902, 2, 95, 410], ["Edit", 611, 19, 60, 180], ["Agent", 96, 3, 210_000, 640_000], ["WebFetch", 41, 6, 1900, 6100], ["mcp__tracker__search", 12, 0, null, null]].map(([name, calls, errors, avg_ms, p95_ms]) => ({ name, calls, errors, avg_ms, p95_ms }) as Analytics["tools"][number]),
    errors: [{ message: "Exit code 1", tool: "Bash", count: 44 }, { message: "File has not been read yet. Read it first before writing to it.", tool: "Edit", count: 12 }, { message: "Request failed with status 403", tool: "WebFetch", count: 6 }],
    daily: Array.from({ length: 7 }, (_, i) => ({ at: ago((6 - i) * 1440), sessions: 4 + Math.round(r() * 9), agents: 12 + Math.round(r() * 60), tool_calls: 300 + Math.round(r() * 900), tool_errors: Math.round(r() * 40), input_tokens: Math.round(r() * 900_000), output_tokens: Math.round(r() * 160_000) })),
    providers: [{ provider: "claude-code", sessions: 52, agents: 398, tool_calls: 5290, tool_errors: 104, avg_session_ms: 2_410_000 }, { provider: "mock", sessions: 2, agents: 8, tool_calls: 50, tool_errors: 1, avg_session_ms: null }],
    tokens: [{ model: "claude-opus-5-6", input_tokens: 1_240_000, output_tokens: 310_000, cache_read_tokens: 48_100_000, cache_creation_tokens: 2_100_000 }, { model: "claude-sonnet-5-6", input_tokens: 610_000, output_tokens: 120_000, cache_read_tokens: 12_400_000, cache_creation_tokens: 800_000 }],
  };

  const notifications: Notification[] = [
    { id: uid(14, 1), kind: "approval", severity: "warn", title: "Approval requested", body: "rm -rf dist && npm run build", link: `/approvals?id=${uid(10, 1)}`, created_at: ago(0.4), read_at: null },
    { id: uid(14, 2), kind: "machine_offline", severity: "error", title: "build-02 is offline", body: "", link: "/settings/machines", created_at: ago(47), read_at: null },
    { id: uid(14, 3), kind: "task_waiting", severity: "info", title: "Demo run waits for your review", body: "The run finished.", link: `/tasks/${uid(5, 10)}`, created_at: ago(118), read_at: ago(100) },
  ];
  const settings: Settings = { retention_days: 90, raw_retention_days: 7, max_concurrent_executions: 4, approval_timeout_sec: 300, stale_after_min: 30, attachment_days: 30, data_through_plugins: true, notify: { approval: true, task_failed: true, task_waiting: true, machine_offline: true } };
  const tokens: Token[] = [
    { id: uid(15, 1), name: "workstation", role: "collector", machine_id: uid(3, 1), workspace_id: null, created_at: ago(28_000), last_used_at: ago(0.1), revoked_at: null },
    { id: uid(15, 2), name: "chat client", role: "mcp", machine_id: null, workspace_id: uid(1, 1), created_at: ago(9000), last_used_at: null, revoked_at: null },
    { id: uid(15, 3), name: "old laptop", role: "collector", machine_id: null, workspace_id: null, created_at: ago(40_000), last_used_at: ago(30_000), revoked_at: ago(20_000) },
  ];
  const audit: AuditEntry[] = [
    { id: uid(16, 1), at: ago(10.4), actor: "admin", action: "approval.reject", target_type: "approval", target_id: uid(10, 5), detail: { reason: "No new dependency for this" } },
    { id: uid(16, 2), at: ago(25), actor: "admin", action: "task.run", target_type: "task", target_id: uid(5, 1), detail: null },
    { id: uid(16, 3), at: ago(28_000), actor: "admin", action: "token.create", target_type: "token", target_id: uid(15, 1), detail: { role: "collector" } },
  ];
  const deadLetters: DeadLetter[] = [{ id: uid(17, 1), received_at: ago(600), machine_id: uid(3, 2), reason: "timestamp: must not be more than 24 hours in the future", body: { event_type: "tool.started", timestamp: "2099-01-01T00:00:00Z" }, retried_at: null }];
  const system: System = { version: "0.1.0", started_at: ago(3100), database: { ok: true, size_bytes: 214_000_000, events: 57_340, oldest_event_at: ago(28_000), schema_version: 1 }, ingest: { queue_length: 0, queue_capacity: 256, accepted: 57_340, duplicates: 1204, dead_letters: 1, last_batch_ms: 4.2, last_seq: 900 }, stream_clients: 1, workers: [{ name: "retention", last_run_at: ago(40), last_error: null }, { name: "stale-sessions", last_run_at: ago(0.5), last_error: null }, { name: "dispatcher", last_run_at: null, last_error: null }] };

  const accountUsage: AccountUsage[] = [{
    provider: "claude-code", provider_name: "Claude Code", machine_id: uid(3, 1), machine_name: "desk", machine_connected: true, supported: true, read_at: ago(2), stale: false, reason: null,
    limits: [
      { kind: "session", scope: null, used_percent: 26, remaining_percent: 74, resets_at: ago(-95), was_reset: false },
      { kind: "weekly", scope: null, used_percent: 58, remaining_percent: 42, resets_at: ago(-4600), was_reset: false },
    ],
    local_tokens: [{ window: "session", basis: "estimated", from: ago(205), input_tokens: 1200, output_tokens: 3400, cache_read_tokens: 0, cache_creation_tokens: 0 }],
  }];
  const app: AppInfo = { machine_id: uid(3, 1), machine_name: "desk", directory: "/work/mission-control", connected: true, update: null, telegram: false };

  const role = (n: number, key: string, name: string, model: string, read_only: boolean, description = `${name} work`): AgentRole => ({ id: uid(20, n), key, name, description, instructions: "Work with care", model, effort: "", read_only, subagent: true, tools: [], skills: [], builtin: true, updated_at: ago(100) });
  const factory: Factory = {
    // The builtin roles with their tiers, in the order of the server.
    roles: [
      role(4, "explorer", "Explorer", "@fast", true, "Searches many files or documents and reports what matters, with paths. Use it for wide searches."),
      role(5, "analyst", "Analyst", "@balanced", true, "Clarifies the request and measures the present state before anyone plans."),
      role(1, "architect", "Architect", "@strong", true),
      role(2, "implementer", "Implementer", "@balanced", false),
      role(8, "senior-implementer", "Senior implementer", "@strong", false, "Carries out difficult or risky changes: concurrency, security, data, or many modules at once."),
      role(9, "designer", "Designer", "@balanced", false, "Does interface work: layout, wording, accessibility and states."),
      role(10, "quick-editor", "Quick editor", "@fast", false, "Makes small mechanical edits from an exact instruction, such as renames or one repeated change."),
      role(3, "reviewer", "Reviewer", "@strong", true),
      role(6, "tester", "Tester", "@balanced", false, "Runs the checks and compares the results with what was expected."),
      role(7, "documenter", "Documenter", "@fast", false, "Updates the documents so that they match what was done."),
    ],
    workflows: [{ id: uid(21, 1), name: "Software factory", description: "Plan, build and review.", builtin: true, updated_at: ago(100), stages: [
      { key: "plan", name: "Plan", role: "architect", instructions: "Write the plan", gate: true }, { key: "build", name: "Build", role: "implementer", instructions: "Build it" }, { key: "review", name: "Review", role: "reviewer", instructions: "Review it", verdict: true, gate: true }] }],
  };
  const messages: (TaskMessage & { task_id: string })[] = [];
  const attachments: Attachment[] = [
    makeAttachment({ id: uid(24, 1), name: "receipt.png", task_ids: [uid(5, 1)], meta: { width: 640, height: 480 }, size: 48_200, created_at: ago(26) }),
    makeAttachment({ id: uid(24, 2), name: "rounding-rules.docx", kind: "office", mime: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", has_text: true, meta: { chars: 5400 }, size: 31_000, task_ids: [uid(5, 1)], created_at: ago(26) }),
  ];
  const item = (kind: InboxItem["kind"], p: Partial<InboxItem> & { key: string; title: string }): InboxItem => ({
    kind, severity: "warn", workspace_id: uid(1, 1), task_id: null, task_title: null, session_id: null, agent_id: null, agent_name: null, approval_id: null, message_id: null, machine_id: null, detail: null, state: "", at: ago(5), can_dismiss: true, work_id: p.task_id ?? null, ...p,
  });
  const inbox: (InboxItem & { dismissed?: boolean })[] = [
    item("approval", { key: `approval:${uid(10, 1)}`, approval_id: uid(10, 1), task_id: uid(5, 1), task_title: "Fix rounding of tax in the cart total", session_id: S1, title: "Bash", detail: "rm -rf dist && npm run build", state: "PENDING", at: ago(0.4), can_dismiss: false }),
    item("question", { key: "question:1", task_id: uid(5, 9), task_title: "Audit every dbt model for unused columns", workspace_id: uid(1, 2), session_id: S4, title: "The agent asks something", detail: "Which schema should I start with?", state: "OUTSIDE", at: ago(3) }),
    item("review", { key: "review:10", task_id: uid(5, 10), task_title: "Demo run", session_id: uid(4, 5), title: "Demo run", detail: "All steps of the demo finished.", state: "WAITING_FOR_USER", at: ago(118) }),
    item("failed", { key: "failed:11", severity: "error", workspace_id: uid(1, 2), task_id: uid(5, 11), task_title: "Backfill orders for March", title: "Backfill orders for March", detail: "Process exited with code 1", state: "FAILED", at: ago(290) }),
    item("blocked", { key: "blocked:4", task_id: uid(5, 4), task_title: "Update the receipt template", title: "Update the receipt template", detail: "The template helper is missing", state: "BLOCKED", at: ago(9) }),
    item("machine_offline", { key: "machine:2", workspace_id: null, machine_id: uid(3, 2), title: "build-02", detail: "The collector is not connected", state: "OFFLINE", at: ago(47) }),
    item("result", { key: "result:12", severity: "info", task_id: uid(5, 12), task_title: "Remove the old coupon endpoint", title: "Remove the old coupon endpoint", detail: "The endpoint and its tests are gone.", state: "COMPLETED", at: ago(820) }),
  ];
  const act = (kind: ActivityItem["kind"], min: number, p: Partial<ActivityItem> = {}): ActivityItem => ({
    id: `${kind}-${min}`, kind, status: "COMPLETED", at: ago(min), until: ago(min - 0.05), session_id: S1, agent_id: uid(6, 1), agent_name: "main", agent_is_main: true, task_id: uid(5, 1), task_title: "Fix rounding of tax in the cart total", workspace_id: uid(1, 1), count: 1, failed: 0, names: [], text: null, error: null, tool_call_ids: [], ...p,
  });
  const activity: ActivityItem[] = [
    act("tested", 0.3, { status: "RUNNING", until: null, names: ["npm test -- src/cart"], agent_is_main: false, agent_id: uid(6, 3), agent_name: "Write tests for tax rounding" }),
    act("edited", 2, { count: 7, names: ["src/cart/total.ts", "src/lib/money.ts", "src/cart/total.test.ts"] }),
    act("said", 4, { count: 0, text: "The rounding happens twice. I will move it to one place." }),
    act("ran", 6, { count: 3, failed: 1, names: ["npm run build", "npm run lint"], status: "FAILED", error: "exit code 1" }),
    act("read", 9, { count: 14, names: ["src/cart/total.ts", "src/lib/money.ts"] }),
    act("delegated", 12, { count: 2, names: ["Find every price calculation", "Write tests for tax rounding"] }),
    act("asked", 24, { count: 0, text: "Fix the rounding of tax.\n\n<mission-control-context>\nadded\n</mission-control-context>" }),
    act("run_started", 24, { count: 0 }),
    act("delegated", 14, { count: 3, names: ["Build the export endpoint", "Find where orders are listed", "Check the column names with finance"], session_id: uid(4, 7), agent_id: uid(6, 50), task_id: uid(5, 15), task_title: "Add a CSV export to the order list" }),
  ];
  const revisions: Record<string, TaskRevision[]> = {
    [uid(5, 1)]: [{ revision: 1, title: "Fix tax rounding", description: "The tax is wrong.", acceptance_criteria: [], replaced_at: ago(40), replaced_by: "admin", execution_id: null, message_id: null }],
  };
  /** How a message to a task travels, by the same rules as the server. */
  const channel = (p: { task_id?: string; session_id?: string; agent_id?: string }): Channel => {
    const agent = agents.find((a) => a.id === p.agent_id);
    const s = sessions.find((x) => x.id === (agent?.session_id ?? p.session_id) || (!!p.task_id && x.task_ids.includes(p.task_id)));
    const task = p.task_id ?? s?.task_ids[0] ?? null;
    const run = executions.find((x) => x.task_id === task && ["QUEUED", "DISPATCHED", "RUNNING"].includes(x.status));
    const sub = agent && !agent.is_main ? agent : undefined;
    const base = { task_id: task, session_id: s?.id ?? null, agent_id: sub?.id ?? null, agent_name: sub?.name ?? null, execution_id: run?.id ?? null, attachments: { image: "native_image", pdf: "native_document", text: "file_reference", office: "extracted_text" } };
    const give = (mechanism: Channel["mechanism"], reason: string, starts_run = false): Channel => ({ ...base, mechanism, reason, starts_run });
    if (!s) return give("none", "This task has no conversation yet. Run it first.");
    if (run) return sub ? give("parent_agent", "The provider takes messages only for the main agent. The main agent gets this at its next step, with the request to pass it on.") : give("direct", "The agent works. It gets the message at its next step.");
    if (s.can_resume) return give("resume", "No run is active. The message starts a new run in the same conversation.", true);
    return give("none", "This conversation is open outside Mission Control. Write there, or close it and continue here.");
  };

  const permissionChanges: PermissionChange[] = [
    { id: uid(13, 2), task_id: uid(5, 1), execution_id: uid(7, 2), from_mode: "default", to_mode: "acceptEdits", requested_by: "admin", via: "telegram", status: "APPLIED", one_run: false, error: null, withdrawn: 2, requested_at: ago(20), resolved_at: ago(20) },
    { id: uid(13, 1), task_id: uid(5, 1), execution_id: uid(7, 2), from_mode: "acceptEdits", to_mode: "default", requested_by: "admin", via: "web", status: "FAILED", one_run: false, error: "The provider did not confirm the new mode within 20s. It is not known whether it took effect.", withdrawn: 0, requested_at: ago(22), resolved_at: ago(22) },
  ];
  const permissionOf = (t: Task, config: TaskDetail["exec_config"]): TaskDetail["permission"] => {
    if (!config?.provider || t.tags.includes("assistant")) return null;
    const run = executions.find((x) => x.id === t.active_execution_id);
    return {
      mode: run?.config.permission_mode ?? config.permission_mode ?? null, next_mode: null, modes: config.provider === "mock" ? MODES.slice(0, 1) : MODES,
      effect: run ? "now" : "next_run", reason: run ? "" : "No agent runs now, so a change counts from the next run.",
      pending: permissionChanges.find((c) => c.task_id === t.id && c.status === "PENDING") ?? null,
    };
  };

  const taskDetail = (id: string): TaskDetail | null => {
    const t = tasks.find((x) => x.id === id);
    if (!t) return null;
    const byId = (x: string) => tasks.find((y) => y.id === x);
    const detailed: TaskDetail = {
      permission: null, permission_changes: permissionChanges.filter((c) => c.task_id === id || tasks.some((x) => x.id === c.task_id && x.parent_task_id === id && x.stage)),
      ...t, description: "", plan: null, acceptance_criteria: [], exec_config: executions.find((x) => x.task_id === id)?.config ?? null, result: null, error: null, attachments: attachments.filter((a) => a.task_ids.includes(id)), revision_count: revisions[id]?.length ?? 0, messages: messages.filter((m) => m.task_id === id).map(({ task_id: _, ...m }) => m),
      stages: tasks.filter((x) => x.parent_task_id === id && x.stage).map((x) => ({ ...x, result: detail[x.id]?.result ?? null, error: null, instructions: "Do this stage" })),
      depends_on: deps.filter((d) => d.task_id === id).flatMap((d) => byId(d.depends_on_id) ?? []), dependents: deps.filter((d) => d.depends_on_id === id).flatMap((d) => byId(d.task_id) ?? []),
      children: tasks.filter((x) => x.parent_task_id === id && !x.stage), sessions: sessions.filter((s) => s.task_ids.includes(id)), executions: executions.filter((x) => x.task_id === id), ...detail[id],
    };
    return { ...detailed, permission: detail[id]?.permission !== undefined ? detail[id].permission : permissionOf(t, detailed.exec_config) };
  };
  return { machines, workspaces, projects, repositories, providers, targets, sessions, agents, tasks, deps, executions, detail, toolCalls, spans, changes, artifacts, approvals, events, overview, analytics, notifications, settings, tokens, audit, deadLetters, system, app, accountUsage, factory, messages, attachments, inbox, activity, revisions, channel, permissionChanges, taskDetail, powerRequests: [] as PowerRequest[], previews: {} as Record<string, ApprovalChange>, powerSessions: [{ id: uid(4, 2), title: "A chat in the terminal" }], role: "admin" as "admin" | "viewer", loginRequired: true, plugins: makePlugins(uid(3, 1)) };
}
export type Db = ReturnType<typeof makeDb>;
