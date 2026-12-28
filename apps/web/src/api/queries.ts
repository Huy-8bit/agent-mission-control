import { keepPreviousData, QueryClient, useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useMemo } from "react";
import { toast } from "sonner";
import { api, ApiError } from "./client";
import type { AgentRoleInput, Channel, ExecConfig, MessageScope, Page, PowerAction, ProjectInput, Settings, TaskCreate, TaskPatch, TaskStatus, TaskViewId, WorkflowInput, WorkspaceInput } from "./types";
import { useConnection } from "@/stores/ui";
import { lang, tr, tx } from "@/lib/i18n";

export function makeQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 30_000,
        gcTime: 5 * 60_000,
        refetchOnWindowFocus: false,
        retry: (n, e) => n < 2 && !(e instanceof ApiError && e.status >= 400 && e.status < 500),
        retryDelay: (n) => Math.min(4000, 500 * 2 ** n),
      },
    },
  });
}

/** The stream drives refetches. Only while it is down do active queries poll, slowly. */
export function useFallbackInterval(): number | false {
  return useConnection((s) => (s.state === "live" || s.state === "connecting" ? false : 30_000));
}

type Q = Record<string, string | number | boolean | undefined>;
const clean = <T extends Q>(p: T): T => Object.fromEntries(Object.entries(p).filter(([, v]) => v !== undefined && v !== "")) as T;

export type Range = "1h" | "6h" | "24h" | "7d" | "30d" | "all";
export const RANGES: { id: Range; label: string }[] = [
  { id: "1h", label: tx("Last hour") }, { id: "6h", label: tx("Last 6 hours") }, { id: "24h", label: tx("Last 24 hours") },
  { id: "7d", label: tx("Last 7 days") }, { id: "30d", label: tx("Last 30 days") }, { id: "all", label: tx("All time") },
];
const HOURS: Record<Range, number | null> = { "1h": 1, "6h": 6, "24h": 24, "7d": 168, "30d": 720, all: null };
/** The key holds the relative range; the absolute time is worked out when the request is made. */
export function rangeFrom(range: string | undefined): string | undefined {
  const h = HOURS[(range ?? "all") as Range];
  return h ? new Date(Date.now() - h * 3_600_000).toISOString() : undefined;
}

// ---- single reads

export const useMe = () => useQuery({ queryKey: ["me"], queryFn: ({ signal }) => api.get("/auth/me", { signal }), staleTime: Infinity });
/** Viewers can look at everything and change nothing. */
export function useIsAdmin() {
  return useMe().data?.role === "admin";
}

export type OverviewFilters = { workspace_id?: string; provider?: string; machine_id?: string; repository_id?: string; project_id?: string; range?: string };
export function useOverview(f: OverviewFilters) {
  const p = clean(f);
  return useQuery({
    queryKey: ["overview", p],
    queryFn: ({ signal }) => {
      const { range, ...rest } = p;
      return api.get("/overview", { query: { ...rest, from: rangeFrom(range) }, signal });
    },
    placeholderData: keepPreviousData,
    refetchInterval: useFallbackInterval(),
  });
}
export function useAnalytics(f: OverviewFilters) {
  const p = clean(f);
  return useQuery({
    queryKey: ["analytics", p],
    queryFn: ({ signal }) => {
      const { range, ...rest } = p;
      return api.get("/analytics", { query: { ...rest, from: rangeFrom(range) }, signal });
    },
    placeholderData: keepPreviousData,
    staleTime: 60_000,
  });
}

const items = <T,>(r: { items: T[] }) => r.items;

export const useWorkspaces = () =>
  useQuery({ queryKey: ["workspaces"], queryFn: ({ signal }) => api.get("/workspaces", { signal }).then(items), refetchInterval: useFallbackInterval() });
export const useProjects = (workspace_id?: string) =>
  useQuery({ queryKey: ["projects", clean({ workspace_id })], queryFn: ({ signal }) => api.get("/projects", { query: { workspace_id }, signal }).then(items) });
export const useRepositories = (workspace_id?: string, project_id?: string) =>
  useQuery({ queryKey: ["repositories", clean({ workspace_id, project_id })], queryFn: ({ signal }) => api.get("/repositories", { query: clean({ workspace_id, project_id }), signal }).then(items) });
export const useMachines = () =>
  useQuery({ queryKey: ["machines"], queryFn: ({ signal }) => api.get("/machines", { signal }).then(items), refetchInterval: useFallbackInterval() });
/** What can be switched off or put to sleep on a machine. The stream says "machines" after each change. */
export const useMachinePower = (id: string | undefined, opts: { fresh?: boolean } = {}) =>
  useQuery({ queryKey: ["power", { id }], queryFn: ({ signal }) => api.get("/machines/{id}/power", { path: { id: id ?? "" }, signal }), enabled: !!id, refetchInterval: useFallbackInterval(), ...(opts.fresh ? { refetchOnMount: "always" as const } : {}) });
export const useProviders = () =>
  useQuery({ queryKey: ["providers"], queryFn: ({ signal }) => api.get("/providers", { signal }).then(items), refetchInterval: useFallbackInterval() });
/** The collector reads the limits every few minutes and no event tells about it. */
export const useAccountUsage = () =>
  useQuery({ queryKey: ["usage"], queryFn: ({ signal }) => api.get("/usage", { signal }).then(items), refetchInterval: 60_000 });
export const useExecutionTargets = (enabled = true) =>
  useQuery({ queryKey: ["execution-targets"], queryFn: ({ signal }) => api.get("/execution-targets", { signal }).then(items), enabled });

export const useSession = (id: string | undefined) =>
  useQuery({ queryKey: ["session", { id }], queryFn: ({ signal }) => api.get("/sessions/{id}", { path: { id: id ?? "" }, signal }), enabled: !!id, refetchInterval: useFallbackInterval() });
export const useAgent = (id: string | undefined) =>
  useQuery({ queryKey: ["agent", { id }], queryFn: ({ signal }) => api.get("/agents/{id}", { path: { id: id ?? "" }, signal }), enabled: !!id });
export const useTask = (id: string | undefined) =>
  useQuery({ queryKey: ["task", { id }], queryFn: ({ signal }) => api.get("/tasks/{id}", { path: { id: id ?? "" }, signal }), enabled: !!id, refetchInterval: useFallbackInterval() });
export const useArtifact = (id: string | undefined) =>
  useQuery({ queryKey: ["artifact", { id }], queryFn: ({ signal }) => api.get("/artifacts/{id}", { path: { id: id ?? "" }, signal }), enabled: !!id });
export const useEvent = (event_id: string | undefined) =>
  useQuery({ queryKey: ["event", { event_id }], queryFn: ({ signal }) => api.get("/events/{event_id}", { path: { event_id: event_id ?? "" }, signal }), enabled: !!event_id, staleTime: Infinity });

export type ScopeIds = { session_id?: string; task_id?: string; agent_id?: string };
export const useGraph = (p: Where & { session_id?: string; task_id?: string; active?: boolean; limit?: number }, enabled = true) =>
  useQuery({
    queryKey: ["graph", clean(p)],
    queryFn: ({ signal }) => api.get("/graph", { query: clean(p), signal }),
    placeholderData: keepPreviousData,
    enabled,
    refetchInterval: useFallbackInterval(),
  });
export const useTimeline = (p: { session_id?: string; task_id?: string }) =>
  useQuery({
    queryKey: ["timeline", clean(p)],
    queryFn: ({ signal }) => api.get("/timeline", { query: { ...clean(p), limit: 500 }, signal }),
    enabled: !!(p.session_id || p.task_id),
    refetchInterval: useFallbackInterval(),
  });
export const useTaskGraph = (p: Where & { task_id?: string }) =>
  useQuery({ queryKey: ["task-graph", clean(p)], queryFn: ({ signal }) => api.get("/task-graph", { query: clean(p), signal }), placeholderData: keepPreviousData });

/** Everything that waits for the person, most urgent first. */
export type Where = { workspace_id?: string; project_id?: string };
export const useInbox = (w: Where = {}, dismissed = false) =>
  useQuery({ queryKey: ["inbox", clean({ ...w, dismissed: dismissed || undefined })], queryFn: ({ signal }) => api.get("/inbox", { query: clean({ ...w, dismissed: dismissed || undefined }), signal }).then(items), refetchInterval: useFallbackInterval() });
export const useTaskViews = (w: Where = {}) =>
  useQuery({ queryKey: ["tasks", clean({ ...w, views: true })], queryFn: ({ signal }) => api.get("/task-views", { query: clean(w), signal }), placeholderData: keepPreviousData, refetchInterval: useFallbackInterval() });
/** How a message to this task, agent or session would travel now. Ask again right before sending: `mechanism` goes along with the message. */
export const useChannel = (p: ScopeIds, enabled = true) =>
  useQuery({ queryKey: ["channel", clean(p)], queryFn: ({ signal }) => api.get("/channel", { query: clean(p), signal }), enabled: enabled && !!(p.task_id || p.agent_id || p.session_id), staleTime: 5_000, refetchInterval: useFallbackInterval() });
/** What the task asked for before each change, newest first. */
export const useRevisions = (id: string | undefined, enabled = true) =>
  useQuery({ queryKey: ["task", { id, revisions: true }], queryFn: ({ signal }) => api.get("/tasks/{id}/revisions", { path: { id: id ?? "" }, signal }).then(items), enabled: enabled && !!id });
export const useAttachmentText = (id: string | undefined, enabled = true) =>
  useQuery({ queryKey: ["attachment", { id, text: true }], queryFn: ({ signal }) => api.get("/attachments/{id}/text", { path: { id: id ?? "" }, signal }), enabled: enabled && !!id, staleTime: Infinity });

export const useNotifications = () =>
  useQuery({ queryKey: ["notifications"], queryFn: ({ signal }) => api.get("/notifications", { query: { limit: 50 }, signal }), refetchInterval: useFallbackInterval() });
export const useSettings = () => useQuery({ queryKey: ["settings"], queryFn: ({ signal }) => api.get("/settings", { signal }) });
export const useTokens = () => useQuery({ queryKey: ["tokens"], queryFn: ({ signal }) => api.get("/tokens", { signal }).then(items) });
export const useSystem = () =>
  useQuery({ queryKey: ["system"], queryFn: ({ signal }) => api.get("/system", { signal }), staleTime: 5_000, refetchOnMount: "always" });

export const useAppInfo = () =>
  useQuery({ queryKey: ["app"], queryFn: ({ signal }) => api.get("/app", { signal }), refetchInterval: (q) => (q.state.data?.update?.state === "running" ? 3_000 : false) });

// ---- paged lists

/** Pages are walked with the opaque cursor; `rows` is everything loaded so far. */
function usePaged<T>(root: string, params: Q, load: (cursor: string | undefined, signal: AbortSignal) => Promise<Page<T>>, enabled = true) {
  const q = useInfiniteQuery({
    queryKey: [root, clean(params)],
    queryFn: ({ pageParam, signal }) => load(pageParam, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    placeholderData: keepPreviousData,
    enabled,
    refetchInterval: useFallbackInterval(),
  });
  const rows = useMemo(() => q.data?.pages.flatMap((p) => p.items) ?? [], [q.data]);
  return { ...q, rows };
}
export type Paged<T> = ReturnType<typeof usePaged<T>>;

export type SessionFilters = Where & { repository_id?: string; provider?: string; machine_id?: string; status?: string; q?: string; range?: string };
export const useSessions = (f: SessionFilters, limit = 100, enabled = true) =>
  usePaged("sessions", { ...f, limit }, (cursor, signal) => {
    const { range, ...rest } = clean(f);
    return api.get("/sessions", { query: { ...rest, from: rangeFrom(range), cursor, limit }, signal });
  }, enabled);

export type TaskFilters = { view?: TaskViewId; workspace_id?: string; project_id?: string; repository_id?: string; provider?: string; status?: string; origin?: string; parent_id?: string; session_id?: string; tag?: string; q?: string; range?: string };
export const useTasks = (f: TaskFilters, limit = 200, enabled = true) =>
  usePaged("tasks", { ...f, limit }, (cursor, signal) => {
    const { range, ...rest } = clean(f);
    return api.get("/tasks", { query: { ...rest, from: rangeFrom(range), cursor, limit }, signal });
  }, enabled);

export const useToolCalls = (f: ScopeIds & { kind?: string; status?: string }, enabled = true) =>
  usePaged("tool-calls", f, (cursor, signal) => api.get("/tool-calls", { query: { ...clean(f), cursor, limit: 100 }, signal }), enabled);
export const useChanges = (f: ScopeIds & Where & { include_reads?: boolean; q?: string }) =>
  usePaged("changes", f, (cursor, signal) => api.get("/changes", { query: { ...clean(f), cursor, limit: 200 }, signal }));
export const useArtifacts = (f: Where & { session_id?: string; task_id?: string; kind?: string }) =>
  usePaged("artifacts", f, (cursor, signal) => api.get("/artifacts", { query: { ...clean(f), cursor, limit: 100 }, signal }));
export const useApprovals = (f: Where & { session_id?: string; task_id?: string; status?: string }, limit = 100, enabled = true) =>
  usePaged("approvals", { ...f, limit }, (cursor, signal) => api.get("/approvals", { query: { ...clean(f), cursor, limit }, signal }), enabled);
export type EventFilters = ScopeIds & {
  workspace_id?: string; provider?: string; machine_id?: string; execution_id?: string; correlation_id?: string; type?: string; severity?: string; q?: string; order?: "asc" | "desc"; range?: string;
};
/** `live: false` keeps the list still while new events arrive; used for history and replay. */
export const useEvents = (f: EventFilters, opts: { live?: boolean; enabled?: boolean; limit?: number } = {}) =>
  usePaged(opts.live === false ? "event-history" : "events", { ...f, limit: opts.limit ?? 100 }, (cursor, signal) => {
    const { range, ...rest } = clean(f);
    return api.get("/events", { query: { ...rest, from: rangeFrom(range), cursor, limit: opts.limit ?? 100 }, signal });
  }, opts.enabled ?? true);
/** What agents did, already put together by the server into steps that a person can follow. */
export function useActivity(f: ScopeIds & Where, opts: { limit?: number; enabled?: boolean } = {}) {
  const limit = opts.limit ?? 50;
  const q = useInfiniteQuery({
    queryKey: ["activity", clean({ ...f, limit })],
    queryFn: ({ pageParam, signal }) => api.get("/activity", { query: { ...clean(f), limit, before: pageParam }, signal }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next_before ?? undefined,
    placeholderData: keepPreviousData,
    enabled: opts.enabled ?? true,
    refetchInterval: useFallbackInterval(),
  });
  // A step that goes on while pages are read can be in two of them.
  const rows = useMemo(() => [...new Map((q.data?.pages.flatMap((p) => p.items) ?? []).map((x) => [x.id, x])).values()], [q.data]);
  return { ...q, rows };
}
export const useAttachments = (f: { workspace_id?: string; task_id?: string; project_id?: string; q?: string }, enabled = true) =>
  usePaged("attachments", f, (cursor, signal) => api.get("/attachments", { query: { ...clean(f), cursor, limit: 100 }, signal }), enabled);
export const useAudit = () => usePaged("audit", {}, (cursor, signal) => api.get("/audit", { query: { cursor, limit: 100 }, signal }));
export const useDeadLetters = () => usePaged("dead-letters", {}, (cursor, signal) => api.get("/dead-letters", { query: { cursor, limit: 50 }, signal }));

// ---- writes

export function errorText(e: unknown): string {
  return e instanceof Error ? tr(e.message) : tx("Something went wrong.");
}

/** A mutation that refetches what it touched and reports the outcome. */
function useWrite<V, R>(fn: (v: V) => Promise<R>, roots: string[], done?: string | ((r: R, v: V) => string | undefined), quiet = false) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: (r, v) => {
      const text = typeof done === "function" ? done(r, v) : done;
      if (text) toast.success(text);
    },
    onError: (e) => {
      if (!quiet) toast.error(errorText(e));
    },
    onSettled: () => Promise.all(roots.map((root) => qc.invalidateQueries({ queryKey: [root] }))).then(() => undefined),
  });
}

const TASK_ROOTS = ["projects", "tasks", "task", "task-graph", "overview", "inbox", "channel"];
export const useCreateTask = () => useWrite((body: TaskCreate) => api.post("/tasks", { body }), TASK_ROOTS, undefined, true);
export const usePatchTask = () => useWrite((v: { id: string; body: TaskPatch }) => api.patch("/tasks/{id}", { path: { id: v.id }, body: v.body }), TASK_ROOTS);
export const useSetTaskStatus = () =>
  useWrite((v: { id: string; status: TaskStatus; reason?: string }) => api.post("/tasks/{id}/status", { path: { id: v.id }, body: { status: v.status, reason: v.reason || undefined } }), TASK_ROOTS);
export const useAddDependency = () =>
  useWrite((v: { id: string; depends_on_id: string }) => api.post("/tasks/{id}/dependencies", { path: { id: v.id }, body: { depends_on_id: v.depends_on_id } }), TASK_ROOTS, tx("Dependency added"));
export const useRemoveDependency = () =>
  useWrite((v: { id: string; dep_id: string }) => api.delete("/tasks/{id}/dependencies/{dep_id}", { path: v }), TASK_ROOTS, tx("Dependency removed"));
export const useLinkSession = () =>
  useWrite((v: { id: string; session_id: string }) => api.post("/tasks/{id}/sessions", { path: { id: v.id }, body: { session_id: v.session_id } }), [...TASK_ROOTS, "session", "sessions"], tx("Session linked"));
export const useMergeTask = () =>
  useWrite((v: { id: string; into_task_id: string }) => api.post("/tasks/{id}/merge", { path: { id: v.id }, body: { into_task_id: v.into_task_id } }), [...TASK_ROOTS, "sessions", "session"], tx("Tasks merged"));
export const useRunTask = () =>
  useWrite((id: string) => api.post("/tasks/{id}/run", { path: { id } }), [...TASK_ROOTS, "execution-targets"], (r) => tx("Attempt {0} queued", r.attempt));
export const useCancelExecution = () =>
  useWrite((id: string) => api.post("/executions/{id}/cancel", { path: { id } }), [...TASK_ROOTS, "session", "sessions"], (r) =>
    r.status === "CANCELLED" ? tx("Attempt cancelled") : tx("Stop requested. The provider process is ending"));
/** 409 when a change waits already, or the task has this mode. The dialog shows the error. Offline it fails at once: it is never sent later by itself. */
export function useChangePermission() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { id: string; permission_mode: string }) => api.post("/tasks/{id}/permission-mode", { path: { id: v.id }, body: { permission_mode: v.permission_mode } }),
    onSettled: () => Promise.all(["task", "tasks", "approvals", "activity", "inbox"].map((root) => qc.invalidateQueries({ queryKey: [root] }))).then(() => undefined),
    networkMode: "always",
  });
}
/** Offline it fails at once: a shutdown is never sent later by itself. The dialog shows the error. */
export function useRequestPower() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { id: string; action: PowerAction; execution_ids: string[] }) => api.post("/machines/{id}/power", { path: { id: v.id }, body: { action: v.action, execution_ids: v.execution_ids } }),
    onSettled: () => Promise.all(["machines", "power"].map((root) => qc.invalidateQueries({ queryKey: [root] }))).then(() => undefined),
    networkMode: "always",
  });
}
export function useCancelPower() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { id: string; request_id: string }) => api.post("/machines/{id}/power/{request_id}/cancel", { path: v }),
    onError: (e) => toast.error(errorText(e)),
    onSettled: () => Promise.all(["machines", "power"].map((root) => qc.invalidateQueries({ queryKey: [root] }))).then(() => undefined),
    networkMode: "always",
  });
}
/** Writes to an agent of a task, the way that `useChannel` describes. The caller shows errors: 409 `channel_changed` means that nothing was sent. */
export const useSendMessage = () =>
  useWrite((v: MessageInput) => {
    const { task_id, message_id, ...body } = v;
    return api.post("/tasks/{id}/messages", { path: { id: task_id }, body: { ...body, id: message_id } });
  }, [...TASK_ROOTS, "session", "sessions", "events", "attachments"], undefined, true);
/** `message_id` is made once per message, so sending again after a lost answer cannot send it twice. */
export type MessageInput = {
  task_id: string; message_id: string; text: string; session_id?: string; agent_id?: string; model?: string; effort?: string; permission_mode?: string;
  attachment_ids?: string[]; mechanism?: Exclude<Channel["mechanism"], "none">; scope?: MessageScope;
};
/** Conversations with the assistant. They are tasks, but no list of tasks shows them. */
export const useConversations = (enabled = true) => useQuery({ queryKey: ["tasks", { assistant: true }], queryFn: ({ signal }) => api.get("/assistant/conversations", { signal }).then(items), enabled });
export const useStartConversation = () => useWrite((body: { text: string; attachment_ids?: string[]; scope?: MessageScope; model?: string; effort?: string }) => api.post("/assistant/conversations", { body }), ["tasks", "attachments"], undefined, true);
export const useDeleteMessage = () => useWrite((v: { id: string; message_id: string }) => api.delete("/tasks/{id}/messages/{message_id}", { path: v }), ["task"]);
export const useDismiss = () =>
  useWrite((v: { keys: string[]; restore?: boolean }) => api.post("/inbox/dismiss", { body: v }), ["inbox"]);
/** Nothing is deleted: archive hides, confirm says that a found task is real work. */
export const useBulkTasks = () =>
  useWrite((v: { ids: string[]; action: "archive" | "unarchive" | "confirm" | "project"; project_id?: string | null }) => api.post("/tasks/bulk", { body: v }), TASK_ROOTS, (r, v) =>
    v.action === "archive" ? tx("{0} archived", r.changed) : v.action === "unarchive" ? tx("{0} brought back", r.changed) : v.action === "project" ? tx("{0} moved", r.changed) : tx("{0} confirmed as real work", r.changed));
export const useDeleteAttachment = () => useWrite((id: string) => api.delete("/attachments/{id}", { path: { id } }), ["attachments", "task", "tasks"], tx("File deleted"));
export const useLinkAttachment = () =>
  useWrite((v: { id: string; task_id?: string; project_id?: string }) => { const { id, ...body } = v; return api.post("/attachments/{id}/links", { path: { id }, body }); }, ["attachments", "task", "tasks"], tx("File linked"));
export const useUnlinkAttachment = () =>
  useWrite((v: { id: string; task_id?: string; project_id?: string }) => { const { id, ...query } = v; return api.delete("/attachments/{id}/links", { path: { id }, query }); }, ["attachments", "task", "tasks"], tx("Link removed. The file stays"));
export const useSendBack = () =>
  useWrite((v: { id: string; to_task_id: string; text: string }) => api.post("/tasks/{id}/send-back", { path: { id: v.id }, body: { to_task_id: v.to_task_id, text: v.text || undefined } }), [...TASK_ROOTS, "sessions"], tx("Sent back. The later stages run again after it"));

export const useFactory = () => useQuery({ queryKey: ["factory"], queryFn: ({ signal }) => api.get("/factory", { signal }) });
export const useSaveRole = () => useWrite((v: { id: string; body: AgentRoleInput }) => api.put("/factory/roles/{id}", { path: { id: v.id }, body: v.body }), ["factory"], tx("Role saved"));
export const useSaveWorkflow = () => useWrite((v: { id: string; body: WorkflowInput }) => api.put("/factory/workflows/{id}", { path: { id: v.id }, body: v.body }), ["factory"], tx("Workflow saved"));
export const useDeleteRole = () => useWrite((id: string) => api.delete("/factory/roles/{id}", { path: { id } }), ["factory"], tx("Role deleted"));
export const useDeleteWorkflow = () => useWrite((id: string) => api.delete("/factory/workflows/{id}", { path: { id } }), ["factory"], tx("Workflow deleted"));
/** Asks the machine for the names of documents and agents in a folder. */
export const useScanDirectory = () => useWrite((v: { machine_id: string; directory: string }) => api.post("/machines/{id}/scan-directory", { path: { id: v.machine_id }, body: { directory: v.directory } }), []);
/** Opens the folder window on that machine and waits for the person there. */
export const useChooseDirectory = () =>
  useWrite((machine_id: string) => api.post("/machines/{id}/choose-directory", { path: { id: machine_id }, body: { language: lang } }), ["execution-targets", "machines"], (r) => (r.directory ? tx("Folder allowed: {0}", r.directory) : undefined));
/** Offline it fails at once: an answer is never held back and sent later, when a yes may start something late. */
export function useDecideApproval() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { id: string; decision: "approve" | "reject"; reason?: string }) => api.post("/approvals/{id}/decision", { path: { id: v.id }, body: { decision: v.decision, reason: v.reason || undefined } }),
    onSuccess: (r) => { const text = r.status === "APPROVED" ? tx("Approved") : r.status === "REJECTED" ? tx("Rejected") : undefined; if (text) toast.success(text); },
    onError: (e) => { toast.error(errorText(e)); },
    onSettled: () => Promise.all(["approvals", "inbox", "overview", "tasks", "task", "sessions", "session"].map((root) => qc.invalidateQueries({ queryKey: [root] }))).then(() => undefined),
    networkMode: "always",
    retry: false,
  });
}

export const useSaveWorkspace = () =>
  useWrite((v: { id?: string; body: WorkspaceInput }) => (v.id ? api.patch("/workspaces/{id}", { path: { id: v.id }, body: v.body }) : api.post("/workspaces", { body: v.body })), ["workspaces", "overview"], (r, v) => (v.id ? tx("Workspace saved") : tx("Workspace “{0}” created", r.name)));
export const useArchiveWorkspace = () =>
  useWrite((id: string) => api.delete("/workspaces/{id}", { path: { id } }), ["workspaces", "repositories", "overview", "sessions"], tx("Workspace archived. Its repositories are in Inbox"));
/** What waits in Inbox and lies in the folder moves along, so much can change. */
export const useSaveProject = () =>
  useWrite((v: { id: string; body: ProjectInput }) => api.put("/projects/{id}", { path: { id: v.id }, body: v.body }), ["projects", "workspaces", "repositories", "sessions", "tasks", "task", "overview"], tx("Project saved"));
export const useDeleteProject = () => useWrite((id: string) => api.delete("/projects/{id}", { path: { id } }), ["projects", "workspaces", "repositories", "tasks", "task"], tx("Project deleted. Its files, tasks and sessions stay"));
export const usePatchRepository = () =>
  useWrite((v: { id: string; body: { workspace_id?: string; project_id?: string | null; name?: string } }) => api.patch("/repositories/{id}", { path: { id: v.id }, body: v.body }),
    ["repositories", "workspaces", "projects", "sessions", "tasks", "overview"], tx("Repository updated"));
export const useRenameMachine = () =>
  useWrite((v: { id: string; display_name: string }) => api.patch("/machines/{id}", { path: { id: v.id }, body: { display_name: v.display_name } }), ["machines", "providers"], tx("Machine renamed"));
export const useMarkRead = () => useWrite((ids: string[]) => api.post("/notifications/read", { body: { ids } }), ["notifications"]);
export const useSaveSettings = () => useWrite((body: Settings) => api.put("/settings", { body }), ["settings"], tx("Settings saved"));
export const useCreateToken = () =>
  useWrite((body: { name: string; role: "admin" | "viewer" | "collector" | "mcp"; workspace_id?: string }) => api.post("/tokens", { body }), ["tokens"], undefined, true);
export const useRevokeToken = () => useWrite((id: string) => api.delete("/tokens/{id}", { path: { id } }), ["tokens"], tx("Token revoked"));
export const useRetryDeadLetter = () =>
  useWrite((id: string) => api.post("/dead-letters/{id}/retry", { path: { id } }), ["dead-letters", "system"], (r) => (r.accepted ? tx("Event accepted") : tx("Still rejected: {0}", tr(r.reason) ?? tx("no reason given"))));

export const useUpdateApp = () => useWrite((task?: string) => api.post("/app/update", { body: { task_id: task ?? null } }), ["app"], tx("The update has started"));
export const useImproveApp = () => useWrite((text: string) => api.post("/app/improve", { body: { text } }), ["tasks", "inbox", "overview"], tx("The task has started"));

export type { ExecConfig };
