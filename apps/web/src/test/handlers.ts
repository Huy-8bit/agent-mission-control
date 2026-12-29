/** Mock API over the synthetic fixtures. Used by the tests and by `npm run dev:mock`; never bundled. */
import { http, HttpResponse } from "msw";
import type { AmcEvent, Attachment, Execution, ExecConfig, PermissionChange, PowerAction, PowerRequest, Project, Task, TaskCreate, TaskPatch, TaskStatus, WorkspaceInput } from "@/api/types";
import { filterEvents } from "@/lib/event-filter";
import { makeApproval, makeAttachment, makeEvent, makeMessage, makeProject, makeSession, makeTask, transitions, uid, type Db } from "./fixtures";

const B = "*/api/v1";
const err = (status: number, code: string, message: string, fields?: Record<string, string>) => HttpResponse.json({ error: { code, message, fields } }, { status });
const none = () => new HttpResponse(null, { status: 204 });

export function makeHandlers(db: Db) {
  let n = 5000;
  const params = (req: Request) => {
    const q = new URL(req.url).searchParams;
    return (k: string) => q.get(k) ?? undefined;
  };
  const page = <T,>(req: Request, rows: T[], fallback = 100) => {
    const q = params(req);
    const at = Number(q("cursor") ?? 0);
    const limit = Number(q("limit") ?? fallback);
    return HttpResponse.json({ items: rows.slice(at, at + limit), next_cursor: at + limit < rows.length ? String(at + limit) : null });
  };
  const known = (t: Task) => t.confirmed || !["inferred", "discovered"].includes(t.origin);
  const running = (t: Task) => ["QUEUED", "PLANNING", "RUNNING", "WAITING_FOR_AGENT", "RETRYING"].includes(t.status);
  const waits = (t: Task) => db.inbox.some((i) => i.work_id === t.id && !i.dismissed && i.kind !== "result");
  const inView = (t: Task, view: string | undefined): boolean => {
    if (view === "archived") return t.archived;
    if (t.archived) return false;
    switch (view) {
      case "running": return running(t) && !waits(t);
      case "attention": return waits(t);
      case "recent": return known(t) && !waits(t) && ["COMPLETED", "FAILED", "INTERRUPTED", "CANCELLED"].includes(t.status);
      case "focus": return running(t) || waits(t) || (known(t) && ["COMPLETED", "DRAFT", "READY"].includes(t.status));
      case "tracked": return known(t) || running(t) || waits(t);
      case "discovered": case "inferred": return t.origin === view && !t.confirmed;
      case "history": return known(t) && ["COMPLETED", "FAILED", "CANCELLED", "INTERRUPTED"].includes(t.status);
      case "unknown": return t.status === "UNKNOWN";
      default: return true;
    }
  };
  const inList = (list: string | undefined, v: string) => !list || list.split(",").includes(v);
  const has = (q: string | undefined, ...texts: (string | null | undefined)[]) => !q || texts.some((t) => t?.toLowerCase().includes(q.toLowerCase()));
  const setStatus = (id: string, status: TaskStatus, basis: "user" | "reported" = "user", reason: string | null = null) => {
    const t = db.tasks.find((x) => x.id === id);
    if (t) Object.assign(t, { status, status_basis: basis, status_reason: reason, allowed_transitions: transitions(status), last_activity_at: new Date().toISOString(), completed_at: status === "COMPLETED" ? new Date().toISOString() : null });
  };
  const queue = (task_id: string, config: ExecConfig, resume = false): Execution => {
    const x: Execution = { id: uid(7, ++n), task_id, attempt: db.executions.filter((e) => e.task_id === task_id).length + 1, machine_id: config.machine_id ?? uid(3, 1), provider: config.provider ?? "claude-code", session_id: null, status: "QUEUED", status_reason: null, config, resume, requested_at: new Date().toISOString(), started_at: null, ended_at: null, exit_code: null, provider_outcome: null, result: null, error: null, estimated_cost_usd: null, cancel_requested_at: null, can_cancel: true, context: [], deliveries: [] };
    db.executions.push(x);
    setStatus(task_id, "QUEUED", "reported");
    const t = db.tasks.find((y) => y.id === task_id);
    if (t) Object.assign(t, { active_execution_id: x.id, attempt_count: x.attempt });
    return x;
  };
  const sessionTask = (session: string | undefined, task: string | undefined) => (s: { session_id: string | null }) => (!session || s.session_id === session) && (!task || db.sessions.some((x) => x.id === s.session_id && x.task_ids.includes(task)));

  const powerTasks = (machine: string) => db.executions.filter((e) => e.machine_id === machine && ["DISPATCHED", "RUNNING"].includes(e.status))
    .map((e) => ({ execution_id: e.id, task_id: e.task_id, title: db.tasks.find((t) => t.id === e.task_id)?.title ?? "", status: e.status }));
  const isOpen = (r: PowerRequest) => ["REQUESTED", "COUNTDOWN", "RUNNING"].includes(r.status);
  const powerOf = (id: string) => {
    const m = db.machines.find((x) => x.id === id);
    if (!m) return null;
    const h = m.health.power;
    const reason = !m.connected ? "offline" as const : !h ? "collector_outdated" as const : h.reason || null;
    const recent = db.powerRequests.filter((r) => r.machine_id === id).reverse();
    return { machine_id: id, machine_name: m.display_name || m.hostname, connected: m.connected, actions: reason ? [] : (h?.actions ?? []), reason, delay_sec: 30, tasks: powerTasks(id), sessions: db.powerSessions, active: recent.find(isOpen) ?? null, recent: recent.slice(0, 10) };
  };

  return [
    http.get(`${B}/machines/:id/power`, ({ params: p }) => { const x = powerOf(String(p.id)); return x ? HttpResponse.json(x) : err(404, "not_found", "No such machine"); }),
    http.post(`${B}/machines/:id/power`, async ({ request, params: p }) => {
      const b = (await request.json()) as { action: PowerAction; execution_ids: string[] };
      const now = powerOf(String(p.id));
      const m = db.machines.find((x) => x.id === p.id);
      if (!now || !m) return err(404, "not_found", "No such machine");
      if (!now.actions.includes(b.action)) return err(409, "conflict", "This machine cannot do that.");
      if (now.tasks.some((t) => !b.execution_ids.includes(t.execution_id))) return err(409, "power_runs_changed", "Other tasks run on this machine now. Look again and confirm once more.");
      const at = Date.now();
      const r: PowerRequest = { id: uid(18, ++n), machine_id: m.id, machine_name: now.machine_name, action: b.action, status: "COUNTDOWN", requested_by: db.role, via: "web", requested_at: new Date(at).toISOString(), execute_at: new Date(at + 30_000).toISOString(), resolved_at: null, error: null, tasks: now.tasks };
      db.powerRequests.push(r);
      m.power = r;
      return HttpResponse.json(r, { status: 202 });
    }),
    http.post(`${B}/machines/:id/power/:request/cancel`, ({ params: p }) => {
      const r = db.powerRequests.find((x) => x.id === p.request);
      if (!r || !isOpen(r) || r.status === "RUNNING") return err(409, "conflict", "It is too late to cancel.");
      Object.assign(r, { status: "CANCELLED", resolved_at: new Date().toISOString() });
      const m = db.machines.find((x) => x.id === p.id);
      if (m) m.power = null;
      return HttpResponse.json(r);
    }),
    http.get(`${B}/auth/me`, () => HttpResponse.json({ role: db.role, name: db.role, login_required: db.loginRequired, max_upload_bytes: 25 << 20 })),
    http.post(`${B}/auth/login`, async ({ request }) => {
      const { secret } = (await request.json()) as { secret: string };
      return secret === "wrong" ? err(401, "unauthorized", "Unknown code") : HttpResponse.json({ role: db.role, name: db.role, login_required: db.loginRequired, max_upload_bytes: 25 << 20 });
    }),
    http.post(`${B}/auth/logout`, none),
    http.get(`${B}/overview`, () => HttpResponse.json(db.overview)),
    http.get(`${B}/usage`, () => HttpResponse.json({ items: db.accountUsage })),
    http.get(`${B}/analytics`, () => HttpResponse.json(db.analytics)),
    http.get(`${B}/workspaces`, () => HttpResponse.json({ items: db.workspaces })),
    http.post(`${B}/workspaces`, async ({ request }) => {
      const b = (await request.json()) as WorkspaceInput;
      const base = db.workspaces[2];
      if (!base) return err(500, "x", "x");
      const w = { ...base, id: uid(1, ++n), name: b.name ?? "", description: b.description ?? "", is_inbox: false, created_at: new Date().toISOString() };
      db.workspaces.push(w);
      return HttpResponse.json(w, { status: 201 });
    }),
    http.patch(`${B}/workspaces/:id`, async ({ request, params: p }) => {
      const w = db.workspaces.find((x) => x.id === p.id);
      return w ? HttpResponse.json(Object.assign(w, await request.json())) : err(404, "not_found", "No such workspace");
    }),
    http.delete(`${B}/workspaces/:id`, ({ params: p }) => { db.workspaces = db.workspaces.filter((x) => x.id !== p.id); return none(); }),
    http.get(`${B}/projects`, ({ request }) => { const q = params(request); return HttpResponse.json({ items: db.projects.filter((x) => !q("workspace_id") || x.workspace_id === q("workspace_id")) }); }),
    http.put(`${B}/projects/:id`, async ({ request, params: p }) => {
      const old = db.projects.find((x) => x.id === p.id);
      const x = makeProject({ ...old, ...((await request.json()) as Partial<Project>), id: String(p.id) });
      if (old) Object.assign(old, x); else db.projects.push(x);
      return HttpResponse.json(x);
    }),
    http.delete(`${B}/projects/:id`, ({ params: p }) => { db.projects.splice(db.projects.findIndex((x) => x.id === p.id), 1); return none(); }),
    http.get(`${B}/repositories`, ({ request }) => { const q = params(request); return HttpResponse.json({ items: db.repositories.filter((x) => !q("workspace_id") || x.workspace_id === q("workspace_id")) }); }),
    http.patch(`${B}/repositories/:id`, async ({ request, params: p }) => { const x = db.repositories.find((y) => y.id === p.id); return x ? HttpResponse.json(Object.assign(x, await request.json())) : err(404, "not_found", "No such repository"); }),
    http.get(`${B}/plugins`, () => HttpResponse.json({ items: db.plugins })),
    http.get(`${B}/plugins/:id/docs`, ({ params: p }) => HttpResponse.json({ items: db.plugins.find((x) => x.id === p.id)?.key === "tidy-sql"
      ? [{ path: "SKILL.md", text: "---\nname: tidy-sql\ndescription: d\n---\n# Tidy a query\n\nOne clause on each line.\n" }]
      : [{ path: "README.md", text: "# How to use it\n\nAsk for one issue.\n" }, { path: "docs/limits.md", text: "At most 50 rows.\n" }] })),
    http.get(`${B}/machines`, () => HttpResponse.json({ items: db.machines })),
    http.post(`${B}/machines/:id/choose-directory`, ({ params: p }) => {
      const directory = "/chosen/project";
      for (const t of db.targets) if (t.machine_id === p.id) Object.assign(t, { allowed_roots: [...t.allowed_roots, directory], available: true, reason: "" });
      return HttpResponse.json({ directory });
    }),
    http.patch(`${B}/machines/:id`, async ({ request, params: p }) => { const x = db.machines.find((y) => y.id === p.id); return x ? HttpResponse.json(Object.assign(x, await request.json())) : err(404, "not_found", "No such machine"); }),

    http.get(`${B}/sessions`, ({ request }) => {
      const q = params(request);
      const from = q("from");
      return page(request, db.sessions.filter((s) => (!q("workspace_id") || s.workspace.id === q("workspace_id")) && (!q("repository_id") || s.repository?.id === q("repository_id")) && (!q("provider") || s.provider === q("provider")) && (!q("machine_id") || s.machine.id === q("machine_id")) && inList(q("status"), s.status) && (!from || s.last_activity_at >= from) && has(q("q"), s.title, s.cwd, s.id, s.external_id)));
    }),
    http.get(`${B}/sessions/:id`, ({ params: p }) => { const s = db.sessions.find((x) => x.id === p.id); return s ? HttpResponse.json(s) : err(404, "not_found", "No such session"); }),
    http.post(`${B}/sessions/:id/resume`, ({ params: p }) => { const s = db.sessions.find((x) => x.id === p.id); const t = s?.task_ids[0]; return t ? HttpResponse.json(queue(t, { provider: s.provider, machine_id: s.machine.id }, true), { status: 202 }) : err(409, "conflict", "This session has no task"); }),
    http.get(`${B}/graph`, ({ request }) => {
      const q = params(request);
      const sessions = db.sessions.filter((s) => (!q("session_id") || s.id === q("session_id")) && (!q("task_id") || s.task_ids.includes(q("task_id") ?? "")) && (!q("workspace_id") || s.workspace.id === q("workspace_id")) && (q("active") !== "true" || s.active_agent_count > 0));
      const agents = db.agents.filter((a) => sessions.some((s) => s.id === a.session_id));
      const shown = sessions.filter((s) => agents.some((a) => a.session_id === s.id));
      return HttpResponse.json({ agents, sessions: shown, tasks: db.tasks.filter((t) => shown.some((s) => s.task_ids.includes(t.id))), truncated: false });
    }),
    http.get(`${B}/agents/:id`, ({ params: p }) => { const a = db.agents.find((x) => x.id === p.id); return a ? HttpResponse.json(a) : err(404, "not_found", "No such agent"); }),
    http.get(`${B}/tool-calls`, ({ request }) => { const q = params(request); return page(request, db.toolCalls.filter((c) => sessionTask(q("session_id"), q("task_id"))(c) && (!q("agent_id") || c.agent_id === q("agent_id")) && (!q("kind") || c.kind === q("kind")) && (!q("status") || c.status === q("status")))); }),
    http.get(`${B}/timeline`, ({ request }) => {
      const q = params(request);
      const mine = q("session_id") === uid(4, 1) || q("task_id") === uid(5, 1);
      const s = db.sessions.find((x) => x.id === q("session_id") || x.task_ids.includes(q("task_id") ?? "-"));
      const spans = mine ? db.spans : db.agents.filter((a) => a.session_id === s?.id && a.started_at).map((a) => ({ id: a.id, parent_id: a.parent_agent_id, kind: "agent", ref_id: a.id, name: a.name ?? "Agent", detail: null, status: a.status, started_at: a.started_at, ended_at: a.ended_at, estimated_end: false }));
      return HttpResponse.json({ from: spans[0]?.started_at ?? null, to: null, spans, truncated: false });
    }),

    http.get(`${B}/tasks`, ({ request }) => {
      const q = params(request);
      return page(request, db.tasks.filter((t) => !t.tags.includes("assistant") && inView(t, q("view")) && (!q("project_id") || t.project_id === q("project_id")) && (!q("workspace_id") || t.workspace_id === q("workspace_id")) && (!q("repository_id") || t.repository_id === q("repository_id")) && (!q("provider") || t.provider === q("provider")) && inList(q("status"), t.status) && inList(q("origin"), t.origin) && (!q("parent_id") || t.parent_task_id === q("parent_id")) && (!q("tag") || t.tags.includes(q("tag") ?? "")) && has(q("q"), t.title, t.id)));
    }),
    http.post(`${B}/tasks`, async ({ request }) => {
      const b = (await request.json()) as TaskCreate;
      if (b.title === "refuse me") return err(400, "invalid", "The task is not valid", { title: "This title is refused by the server" });
      const t = makeTask({ id: uid(5, ++n), title: b.title, workspace_id: b.workspace_id ?? uid(1, 3), project_id: b.project_id ?? null, repository_id: b.repository_id ?? null, parent_task_id: b.parent_task_id ?? null, priority: b.priority ?? 1, tags: b.tags ?? [], status: b.draft ? "DRAFT" : "READY", conversation_id: b.conversation_id ?? null, attachment_count: b.attachment_ids?.length ?? 0 });
      db.tasks.unshift(t);
      for (const a of db.attachments) if (b.attachment_ids?.includes(a.id)) a.task_ids.push(t.id);
      db.detail[t.id] = { description: b.description ?? "", acceptance_criteria: b.acceptance_criteria ?? [], exec_config: b.exec_config ?? null };
      for (const d of b.depends_on ?? []) db.deps.push({ task_id: t.id, depends_on_id: d });
      const flow = db.factory.workflows.find((w) => w.id === b.workflow_id);
      if (flow) {
        t.workflow = flow.name;
        flow.stages.forEach((s, i) => {
          const c = makeTask({ id: uid(5, ++n), title: `${t.title} · ${s.name}`, parent_task_id: t.id, workspace_id: t.workspace_id, status: b.run ? (i ? "BLOCKED" : "QUEUED") : "READY", stage: { key: s.key, name: s.name, role: s.role, index: i + 1, total: flow.stages.length, gate: s.gate, verdict: s.verdict, model: b.stage_models?.[s.key] || s.model } });
          db.tasks.push(c);
          db.detail[c.id] = { exec_config: b.exec_config ?? null };
        });
        if (b.run) setStatus(t.id, "QUEUED", "reported");
      } else if (b.run) queue(t.id, b.exec_config ?? {});
      return HttpResponse.json(db.taskDetail(t.id), { status: 201 });
    }),
    http.get(`${B}/tasks/:id`, ({ params: p }) => { const t = db.taskDetail(String(p.id)); return t ? HttpResponse.json(t) : err(404, "not_found", "No such task"); }),
    http.patch(`${B}/tasks/:id`, async ({ request, params: p }) => {
      const id = String(p.id);
      const { plan, description, acceptance_criteria, exec_config, ...rest } = (await request.json()) as TaskPatch;
      const t = db.tasks.find((x) => x.id === id);
      if (!t) return err(404, "not_found", "No such task");
      const { tell_agent: _tell, ...fields } = rest;
      const before = db.taskDetail(id);
      if (before && ((fields.title && fields.title !== t.title) || (description !== undefined && description !== before.description))) (db.revisions[id] ??= []).unshift({ revision: (db.revisions[id]?.length ?? 0) + 1, title: t.title, description: before.description, acceptance_criteria: before.acceptance_criteria, replaced_at: new Date().toISOString(), replaced_by: "admin", execution_id: null, message_id: null });
      Object.assign(t, fields);
      db.detail[id] = { ...db.detail[id], ...(plan === undefined ? {} : { plan }), ...(description === undefined ? {} : { description }), ...(acceptance_criteria ? { acceptance_criteria } : {}), ...(exec_config ? { exec_config } : {}) };
      return HttpResponse.json(db.taskDetail(id));
    }),
    http.post(`${B}/tasks/:id/status`, async ({ request, params: p }) => { const b = (await request.json()) as { status: TaskStatus; reason?: string }; setStatus(String(p.id), b.status, "user", b.reason ?? null); return HttpResponse.json(db.taskDetail(String(p.id))); }),
    http.post(`${B}/tasks/:id/dependencies`, async ({ request, params: p }) => {
      const b = (await request.json()) as { depends_on_id: string };
      if (db.deps.some((d) => d.task_id === b.depends_on_id && d.depends_on_id === p.id)) return err(409, "cycle", "This would make a cycle");
      db.deps.push({ task_id: String(p.id), depends_on_id: b.depends_on_id });
      return none();
    }),
    http.delete(`${B}/tasks/:id/dependencies/:dep`, ({ params: p }) => { db.deps = db.deps.filter((d) => !(d.task_id === p.id && d.depends_on_id === p.dep)); return none(); }),
    http.post(`${B}/tasks/:id/sessions`, async ({ request, params: p }) => { const b = (await request.json()) as { session_id: string }; db.sessions.find((s) => s.id === b.session_id)?.task_ids.push(String(p.id)); return none(); }),
    http.post(`${B}/tasks/:id/merge`, async ({ request, params: p }) => { const b = (await request.json()) as { into_task_id: string }; db.tasks = db.tasks.filter((t) => t.id !== p.id); return HttpResponse.json(db.taskDetail(b.into_task_id)); }),
    http.post(`${B}/tasks/:id/run`, ({ params: p }) => HttpResponse.json(queue(String(p.id), db.taskDetail(String(p.id))?.exec_config ?? {}), { status: 202 })),
    http.post(`${B}/tasks/:id/messages`, async ({ request, params: p }) => {
      const b = (await request.json()) as { id?: string; text: string; session_id?: string; agent_id?: string; model?: string; attachment_ids?: string[]; mechanism?: string };
      const id = String(p.id);
      const c = db.channel({ task_id: id, session_id: b.session_id, agent_id: b.agent_id });
      if (c.mechanism === "none") return err(409, "conflict", c.reason);
      if (b.mechanism && b.mechanism !== c.mechanism) return err(409, "channel_changed", `The agent changed its state meanwhile. ${c.reason} Send again if you want this.`);
      const files = db.attachments.filter((a) => b.attachment_ids?.includes(a.id));
      for (const a of files) { a.message_count++; if (!a.task_ids.includes(id)) a.task_ids.push(id); }
      const now = new Date().toISOString();
      const live = c.mechanism === "direct" || c.mechanism === "parent_agent";
      const m = makeMessage({ id: b.id ?? uid(23, ++n), text: b.text || "See the attached files.", session_id: c.session_id ?? uid(4, 1), agent_id: c.agent_id, agent_name: c.agent_name, target: c.agent_id ? "sub_agent" : "main_agent", model: b.model ?? "", status: live ? "ACKNOWLEDGED" : "DELIVERED", mechanism: c.mechanism === "queued" ? null : c.mechanism, created_at: now, delivered_at: now, acknowledged_at: live ? now : null, attachments: files });
      m.execution_id = live ? c.execution_id : queue(id, db.taskDetail(id)?.exec_config ?? {}, true).id;
      db.messages.push({ ...m, task_id: id });
      db.events.push(makeEvent({ seq: 9000 + ++n, event_type: "message.user", session_id: m.session_id, task_id: id, summary: m.text, payload: { text: m.text }, timestamp: now }));
      return HttpResponse.json(m, { status: 202 });
    }),
    http.delete(`${B}/tasks/:id/messages/:message`, ({ params: p }) => { db.messages.splice(0, db.messages.length, ...db.messages.filter((m) => m.id !== p.message)); return none(); }),
    http.post(`${B}/tasks/:id/send-back`, async ({ request }) => { const b = (await request.json()) as { to_task_id: string }; return HttpResponse.json(queue(b.to_task_id, {}, true), { status: 202 }); }),
    http.get(`${B}/assistant/conversations`, () => HttpResponse.json({ items: db.tasks.filter((t) => t.tags.includes("assistant")) })),
    http.post(`${B}/assistant/conversations`, async ({ request }) => {
      const { text, attachment_ids } = (await request.json()) as { text: string; attachment_ids?: string[] };
      const t = makeTask({ id: uid(5, ++n), title: text.split("\n")[0] ?? "", tags: ["assistant"], status: "READY", attachment_count: attachment_ids?.length ?? 0 });
      db.tasks.push(t);
      for (const a of db.attachments) if (attachment_ids?.includes(a.id)) a.task_ids.push(t.id);
      db.detail[t.id] = { description: text };
      const x = queue(t.id, {});
      const s = makeSession({ id: uid(4, n), managed: true, can_resume: true, status: "ENDED", task_ids: [t.id] });
      db.sessions.push(s);
      x.session_id = s.id;
      const at = (sec: number) => new Date(Date.now() + sec * 1000).toISOString();
      const say = (type: string, words: string, sec: number) => db.events.push(makeEvent({ seq: 9000 + ++n, event_type: type, session_id: s.id, task_id: t.id, summary: words, payload: { text: words }, timestamp: at(sec) }));
      const [call] = db.toolCalls;
      say("message.user", text, 0);
      if (call) db.toolCalls.push({ ...call, id: uid(8, ++n), session_id: s.id, name: "mcp__mission-control__get_overview", kind: "mcp", status: "COMPLETED", error: null, started_at: at(1), ended_at: at(1.2) });
      if (/^(create|tạo)/i.test(text)) {
        x.status = "RUNNING"; x.can_cancel = true; s.status = "WAITING_FOR_APPROVAL";
        db.approvals.push(makeApproval({ id: uid(10, ++n), session_id: s.id, task_id: t.id, tool_name: "mcp__mission-control__create_task", action: "create_task", input: { title: "Check the links", description: "Open each document and check its links.", folder: "/work/storefront-web", run: true, acceptance_criteria: ["No broken link"] }, risk: null, requested_at: at(0), expires_at: at(600) }));
      } else {
        say("message.assistant", `One task runs: [Fix rounding of tax](/tasks/${uid(5, 1)}). It waits for your permission. More at [a page](/etc/passwd).`, 2);
        Object.assign(x, { status: "COMPLETED", ended_at: at(2) });
        Object.assign(t, { status: "COMPLETED", active_execution_id: null });
      }
      return HttpResponse.json(db.taskDetail(t.id), { status: 201 });
    }),
    http.get(`${B}/channel`, ({ request }) => { const q = params(request); return HttpResponse.json(db.channel({ task_id: q("task_id"), session_id: q("session_id"), agent_id: q("agent_id") })); }),
    // As the server: PENDING while a run is active (a test or the real program confirms it), else it counts from the next run.
    http.post(`${B}/tasks/:id/permission-mode`, async ({ request, params: p }) => {
      const b = (await request.json()) as { permission_mode: string };
      const t = db.taskDetail(String(p.id));
      if (!t?.permission) return err(404, "not_found", "No such task");
      if (t.permission.pending) return err(409, "conflict", "A change of the permission mode already waits for confirmation.");
      if (!t.permission.modes.some((m) => m.id === b.permission_mode)) return err(422, "invalid", "Unknown permission mode", { permission_mode: "Unknown permission mode" });
      const now = new Date().toISOString();
      const live = t.permission.effect === "now";
      const change: PermissionChange = { id: uid(13, ++n), task_id: t.id, execution_id: t.active_execution_id, from_mode: t.permission.mode, to_mode: b.permission_mode, requested_by: "admin", via: "web", status: live ? "PENDING" : "NEXT_RUN", one_run: false, error: null, withdrawn: 0, requested_at: now, resolved_at: live ? null : now };
      db.permissionChanges.unshift(change);
      return HttpResponse.json(change, { status: 202 });
    }),
    http.get(`${B}/tasks/:id/revisions`, ({ params: p }) => HttpResponse.json({ items: db.revisions[String(p.id)] ?? [] })),
    http.get(`${B}/task-views`, ({ request }) => HttpResponse.json(Object.fromEntries(["focus", "running", "attention", "recent", "tracked", "discovered", "inferred", "history", "unknown", "archived"].map((v) => [v, db.tasks.filter((t) => !t.tags.includes("assistant") && (!params(request)("workspace_id") || t.workspace_id === params(request)("workspace_id")) && inView(t, v)).length])))),
    http.post(`${B}/tasks/bulk`, async ({ request }) => {
      const b = (await request.json()) as { ids: string[]; action: string };
      const hit = db.tasks.filter((t) => b.ids.includes(t.id));
      for (const t of hit) if (b.action === "confirm") t.confirmed = true; else t.archived = b.action === "archive";
      return HttpResponse.json({ changed: hit.length });
    }),
    http.get(`${B}/inbox`, ({ request }) => { const q = params(request); return HttpResponse.json({ items: db.inbox.filter((x) => !!x.dismissed === (q("dismissed") === "true") && (!q("workspace_id") || !x.workspace_id || x.workspace_id === q("workspace_id")) && !(x.approval_id && db.approvals.find((a) => a.id === x.approval_id)?.status !== "PENDING")).map(({ dismissed: _, ...x }) => x) }); }),
    http.post(`${B}/inbox/dismiss`, async ({ request }) => { const b = (await request.json()) as { keys: string[]; restore?: boolean }; for (const x of db.inbox) if (b.keys.includes(x.key)) x.dismissed = !b.restore; return none(); }),
    http.get(`${B}/activity`, ({ request }) => { const q = params(request); return HttpResponse.json({ items: db.activity.filter((a) => (!q("task_id") || a.task_id === q("task_id")) && (!q("session_id") || a.session_id === q("session_id")) && (!q("agent_id") || a.agent_id === q("agent_id")) && (!q("workspace_id") || a.workspace_id === q("workspace_id"))), next_before: null }); }),
    http.get(`${B}/attachments`, ({ request }) => { const q = params(request); return page(request, db.attachments.filter((a) => (!q("workspace_id") || a.workspace_id === q("workspace_id")) && (!q("task_id") || a.task_ids.includes(q("task_id") ?? "")) && (!q("project_id") || a.project_ids.includes(q("project_id") ?? "")) && has(q("q"), a.name))); }),
    http.post(`${B}/attachments`, async ({ request }) => {
      const q = params(request);
      const name = q("name") ?? "file";
      const size = (await request.arrayBuffer()).byteLength;
      if (/\.(zip|exe)$/i.test(name)) return err(415, "unsupported_type", "Archives are not accepted. Unpack it and attach the files that matter.");
      const kind: Attachment["kind"] = /\.(png|jpe?g|gif|webp)$/i.test(name) ? "image" : /\.pdf$/i.test(name) ? "pdf" : /\.(docx|xlsx|pptx)$/i.test(name) ? "office" : "text";
      const a = makeAttachment({ id: uid(24, ++n), name, size, kind, mime: { image: "image/png", pdf: "application/pdf", office: "application/octet-stream", text: "text/plain" }[kind], has_text: kind === "text" || kind === "office", workspace_id: q("workspace_id") ?? uid(1, 3) });
      db.attachments.unshift(a);
      return HttpResponse.json(a, { status: 201 });
    }),
    http.get(`${B}/attachments/:id/text`, () => HttpResponse.json({ text: "Round the tax once, at the end.", truncated: false })),
    http.get(`${B}/attachments/:id/content`, () => new HttpResponse(Uint8Array.from(atob("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="), (c) => c.charCodeAt(0)), { headers: { "Content-Type": "image/png" } })),
    http.post(`${B}/attachments/:id/links`, async ({ request, params: p }) => {
      const b = (await request.json()) as { task_id?: string; project_id?: string };
      const a = db.attachments.find((x) => x.id === p.id);
      if (!a) return err(404, "not_found", "No such file");
      if (b.task_id) a.task_ids.push(b.task_id);
      if (b.project_id) a.project_ids.push(b.project_id);
      return HttpResponse.json(a);
    }),
    http.delete(`${B}/attachments/:id/links`, ({ request, params: p }) => { const q = params(request); const a = db.attachments.find((x) => x.id === p.id); if (a) Object.assign(a, { task_ids: a.task_ids.filter((x) => x !== q("task_id")), project_ids: a.project_ids.filter((x) => x !== q("project_id")) }); return none(); }),
    http.delete(`${B}/attachments/:id`, ({ params: p }) => { db.attachments.splice(db.attachments.findIndex((x) => x.id === p.id), 1); return none(); }),
    http.get(`${B}/factory`, () => HttpResponse.json(db.factory)),
    http.put(`${B}/factory/:kind/:id`, async ({ request, params: p }) => {
      const list = db.factory[p.kind as "roles"] as { id: string }[];
      const old = list.find((x) => x.id === p.id);
      const x = { builtin: false, updated_at: new Date().toISOString(), ...old, ...((await request.json()) as object), id: String(p.id) };
      if (old) Object.assign(old, x); else list.push(x);
      return HttpResponse.json(x);
    }),
    http.delete(`${B}/factory/:kind/:id`, ({ params: p }) => { const list = db.factory[p.kind as "roles"]; list.splice(list.findIndex((x) => x.id === p.id), 1); return none(); }),
    http.post(`${B}/machines/:id/scan-directory`, async ({ request }) => HttpResponse.json({ directory: ((await request.json()) as { directory: string }).directory, scan: { sources: [{ path: "docs", kind: "directory", documents: 12, suggested: true }, { path: "notes", kind: "directory", documents: 3, suggested: false }], agents: [{ name: "shop-reviewer", description: "Knows the shop" }], instructions: ["AGENTS.md"], truncated: false } })),
    http.get(`${B}/task-graph`, ({ request }) => {
      const q = params(request);
      const tasks = db.tasks.filter((t) => !q("workspace_id") || t.workspace_id === q("workspace_id"));
      const near = q("task_id");
      const keep = near ? new Set([near, ...db.deps.filter((d) => d.task_id === near || d.depends_on_id === near).flatMap((d) => [d.task_id, d.depends_on_id]), ...tasks.filter((t) => t.parent_task_id === near).map((t) => t.id)]) : null;
      return HttpResponse.json({ tasks: keep ? tasks.filter((t) => keep.has(t.id)) : tasks, dependencies: db.deps, truncated: false });
    }),
    http.get(`${B}/executions/:id`, ({ params: p }) => { const x = db.executions.find((e) => e.id === p.id); return x ? HttpResponse.json(x) : err(404, "not_found", "No such execution"); }),
    http.post(`${B}/executions/:id/cancel`, ({ params: p }) => {
      const x = db.executions.find((e) => e.id === p.id);
      if (!x) return err(404, "not_found", "No such execution");
      x.cancel_requested_at = new Date().toISOString();
      if (x.status === "QUEUED") { Object.assign(x, { status: "CANCELLED", can_cancel: false }); setStatus(x.task_id, "CANCELLED"); const t = db.tasks.find((y) => y.id === x.task_id); if (t) t.active_execution_id = null; }
      return HttpResponse.json(x, { status: 202 });
    }),
    http.get(`${B}/execution-targets`, () => HttpResponse.json({ items: db.targets })),

    http.get(`${B}/events`, ({ request }) => {
      const q = params(request);
      const rows: AmcEvent[] = filterEvents(db.events, { workspace_id: q("workspace_id"), session_id: q("session_id"), task_id: q("task_id"), agent_id: q("agent_id"), correlation_id: q("correlation_id"), type: q("type"), severity: q("severity"), q: q("q") });
      return page(request, q("order") === "asc" ? rows : rows.reverse());
    }),
    http.get(`${B}/events/:id`, ({ params: p }) => { const e = db.events.find((x) => x.event_id === p.id); return e ? HttpResponse.json(e) : err(404, "not_found", "No such event"); }),
    http.get(`${B}/changes`, ({ request }) => { const q = params(request); return page(request, db.changes.filter((c) => (!q("session_id") || c.session_id === q("session_id")) && (!q("task_id") || c.task_id === q("task_id")) && (!q("agent_id") || c.agent_id === q("agent_id")) && (q("include_reads") === "true" || c.change !== "read") && has(q("q"), c.path))); }),
    http.get(`${B}/artifacts`, ({ request }) => { const q = params(request); return page(request, db.artifacts.filter((a) => (!q("session_id") || a.session_id === q("session_id")) && (!q("task_id") || a.task_id === q("task_id")) && (!q("kind") || a.kind === q("kind"))).map(({ content: _, ...a }) => a)); }),
    http.get(`${B}/artifacts/:id`, ({ params: p }) => { const a = db.artifacts.find((x) => x.id === p.id); return a ? HttpResponse.json(a) : err(404, "not_found", "No such artifact"); }),
    http.get(`${B}/approvals`, ({ request }) => { const q = params(request); return page(request, db.approvals.filter((a) => inList(q("status"), a.status) && sessionTask(q("session_id"), q("task_id"))(a))); }),
    http.get(`${B}/approvals/:id/change`, ({ params: p }) => { const c = db.previews[String(p.id)]; return c ? HttpResponse.json(c) : err(404, "not_found", "No preview"); }),
    http.post(`${B}/approvals/:id/decision`, async ({ request, params: p }) => {
      const b = (await request.json()) as { decision: string; reason?: string };
      const a = db.approvals.find((x) => x.id === p.id);
      if (!a?.decidable || a.status !== "PENDING") return err(409, "not_decidable", "This request can no longer be answered here");
      return HttpResponse.json(Object.assign(a, { status: b.decision === "approve" ? "APPROVED" : "REJECTED", resolved_at: new Date().toISOString(), resolved_by: "admin", resolution_reason: b.reason ?? null }));
    }),

    http.get(`${B}/providers`, () => HttpResponse.json({ items: db.providers })),
    http.get(`${B}/notifications`, () => HttpResponse.json({ items: db.notifications, unread: db.notifications.filter((x) => !x.read_at).length })),
    http.post(`${B}/notifications/read`, async ({ request }) => { const { ids = [] } = (await request.json()) as { ids?: string[] }; for (const x of db.notifications) if (!ids.length || ids.includes(x.id)) x.read_at ??= new Date().toISOString(); return none(); }),
    http.get(`${B}/settings`, () => HttpResponse.json(db.settings)),
    http.put(`${B}/settings`, async ({ request }) => HttpResponse.json(Object.assign(db.settings, await request.json()))),
    http.get(`${B}/tokens`, () => HttpResponse.json({ items: db.tokens })),
    http.post(`${B}/tokens`, async ({ request }) => { const b = (await request.json()) as { name: string; role: string; workspace_id?: string }; const token = { id: uid(15, ++n), name: b.name, role: b.role, machine_id: null, workspace_id: b.workspace_id ?? null, created_at: new Date().toISOString(), last_used_at: null, revoked_at: null }; db.tokens.push(token); return HttpResponse.json({ token, secret: "example-not-a-real-token" }, { status: 201 }); }),
    http.delete(`${B}/tokens/:id`, ({ params: p }) => { const t = db.tokens.find((x) => x.id === p.id); if (t) t.revoked_at = new Date().toISOString(); return none(); }),
    http.get(`${B}/audit`, ({ request }) => page(request, db.audit)),
    http.get(`${B}/app`, () => HttpResponse.json(db.app)),
    http.post(`${B}/app/update`, () => new HttpResponse(null, { status: 202 })),
    http.get(`${B}/system`, () => HttpResponse.json(db.system)),
    http.get(`${B}/dead-letters`, ({ request }) => page(request, db.deadLetters)),
    http.post(`${B}/dead-letters/:id/retry`, () => HttpResponse.json({ accepted: false, reason: "timestamp is still in the future" })),
  ];
}
