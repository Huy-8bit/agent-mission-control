import type { ExecConfig, ExecutionTarget, Repository, TaskCreate, Workspace } from "@/api/types";
import { tr, tx } from "@/lib/i18n";

export type ExecForm = {
  target: string; // "<machine_id>|<provider>", empty: not configured
  cwd: string;
  use_worktree: boolean;
  permission_mode: string;
  model: string;
  effort: string;
  subagent_model: string;
  /** For this task, the model of single roles by role key: a model ID or "@tier". */
  role_models: Record<string, string>;
  max_minutes: string;
  accept_provider_result: boolean;
  /** Projects whose knowledge the run is told about. Null: as usual, the project and what its workspace shares. */
  knowledge_projects: string[] | null;
  /** Who does a task without a workflow. Empty: the server decides by the size of the request. */
  team: "" | "lead" | "solo";
};
export type TaskForm = {
  title: string;
  description: string;
  workspace_id: string;
  project_id: string;
  repository_id: string;
  priority: string;
  tags: string;
  parent_task_id: string;
  depends_on: string[];
  criteria: string[];
  workflow_id: string; // empty: one agent does it
  stage_models: Record<string, string>;
  exec: ExecForm;
};
export type SubmitMode = "draft" | "create" | "run";
export type Errors = Partial<Record<"title" | "tags" | "target" | "cwd" | "permission_mode" | "model" | "max_minutes", string>>;

export const emptyExec: ExecForm = { target: "", cwd: "", use_worktree: false, permission_mode: "", model: "", effort: "", subagent_model: "", role_models: {}, max_minutes: "", accept_provider_result: false, knowledge_projects: null, team: "" };
export const emptyTask: TaskForm = { title: "", description: "", workspace_id: "", project_id: "", repository_id: "", priority: "1", tags: "", parent_task_id: "", depends_on: [], criteria: [], workflow_id: "", stage_models: {}, exec: emptyExec };

export const targetKey = (t: Pick<ExecutionTarget, "machine_id" | "provider">) => `${t.machine_id}|${t.provider}`;
export const findTarget = (targets: readonly ExecutionTarget[], key: string) => targets.find((t) => targetKey(t) === key);

const isAbsolute = (p: string) => p.startsWith("/") || /^[A-Za-z]:[\\/]/.test(p);
/** A hint only. The collector resolves symlinks and has the last word. */
export function underRoot(cwd: string, roots: readonly string[]): boolean {
  if (/(^|[\\/])\.\.([\\/]|$)/.test(cwd)) return false;
  const p = cwd.replace(/[\\/]+$/, "");
  return roots.some((r) => {
    const root = r.replace(/[\\/]+$/, "");
    return p === root || p.startsWith(`${root}/`) || p.startsWith(`${root}\\`);
  });
}

export const parseTags = (s: string) => [...new Set(s.split(",").map((t) => t.trim()).filter(Boolean))];

/**
 * What a new task starts with: the one place that can run it, the repository's directory and the most careful mode.
 * Of several, those that can ask the person during a run come first.
 */
export function defaultExec(targets: readonly ExecutionTarget[], repositories: readonly Repository[], repositoryId?: string, defaultMode?: string | null): ExecForm {
  const usable = targets.filter((t) => t.available && !t.simulated);
  const asking = usable.filter((t) => t.approvals);
  const first = asking.length ? asking : usable;
  const target = first.length === 1 ? first[0] : undefined;
  return target ? { ...emptyExec, target: targetKey(target), cwd: defaultCwd(target, repositories, repositoryId), permission_mode: defaultModeOf(target, defaultMode) } : emptyExec;
}
export function defaultCwd(target: ExecutionTarget, repositories: readonly Repository[], repositoryId?: string): string {
  const known = repositories.find((r) => r.id === repositoryId)?.locations.find((l) => l.machine_id === target.machine_id && (!target.allowed_roots.length || underRoot(l.root, target.allowed_roots)));
  return known?.root ?? (repositoryId ? "" : (target.allowed_roots[0] ?? ""));
}
/** The provider lists its modes with the most careful one first. */
export function defaultModeOf(target: ExecutionTarget, wanted?: string | null): string {
  return (target.execution_modes.find((m) => m.id === wanted) ?? target.execution_modes[0])?.id ?? "";
}

/** The form moved to another target. What it cannot do, or what was chosen for another provider, does not go with it. */
export function onTarget(x: ExecForm, t: ExecutionTarget, defaultMode?: string | null): ExecForm {
  const next = { ...x, target: targetKey(t), permission_mode: defaultModeOf(t, x.permission_mode || defaultMode) };
  if (!t.worktrees) next.use_worktree = false;
  if (!t.agent_definitions) next.subagent_model = "";
  const from = x.target.split("|")[1];
  if (!from || from === t.provider) return next;
  const kept = (model: string) => (model.startsWith("@") || t.models.some((m) => m.id === model) ? model : "");
  return {
    ...next,
    model: kept(x.model),
    subagent_model: kept(next.subagent_model),
    role_models: Object.fromEntries(Object.entries(x.role_models).filter(([, m]) => kept(m))),
    effort: t.efforts.includes(x.effort) ? x.effort : "",
  };
}

/**
 * A model that another provider lists and this target does not. The server would quietly run its own
 * model of that tier instead. Tiers ("@fast") and names that nobody lists are not foreign.
 */
export const isForeignModel = (model: string, t: ExecutionTarget, targets: readonly ExecutionTarget[]) =>
  !t.models.some((m) => m.id === model) && targets.some((o) => o.provider !== t.provider && o.models.some((m) => m.id === model));

/** The form with the usual model in place of every foreign one. */
export function dropForeignModels(x: ExecForm, t: ExecutionTarget, targets: readonly ExecutionTarget[]): ExecForm {
  const kept = (model: string) => (isForeignModel(model.trim(), t, targets) ? "" : model);
  return { ...x, model: kept(x.model), subagent_model: kept(x.subagent_model), role_models: Object.fromEntries(Object.entries(x.role_models).filter(([, m]) => kept(m))) };
}

export function validateExec(x: ExecForm, targets: readonly ExecutionTarget[], run: boolean): Errors {
  const e: Errors = {};
  if (!x.target) {
    if (run) e.target = tx("Choose where the task runs.");
    return e;
  }
  const t = findTarget(targets, x.target);
  if (!t) e.target = tx("This target is no longer connected.");
  else if (run && !t.available) e.target = tr(t.reason) || tx("This target cannot run tasks now.");
  const cwd = x.cwd.trim();
  if (!cwd) e.cwd = tx("Choose a directory on that machine.");
  else if (!isAbsolute(cwd)) e.cwd = tx("Enter an absolute path.");
  else if (t?.allowed_roots.length && !underRoot(cwd, t.allowed_roots)) e.cwd = tx("Must be inside an allowed directory: {0}", t.allowed_roots.join(", "));
  if (!x.permission_mode || (t && !t.execution_modes.some((m) => m.id === x.permission_mode))) e.permission_mode = tx("Choose what the agent may do without asking.");
  const foreign = t && [x.model.trim(), x.subagent_model, ...Object.values(x.role_models)].find((m) => isForeignModel(m, t, targets));
  if (t && foreign) e.model = tx("{0} has no model {1}. Choose one of its models, or leave the usual one.", t.provider_name, foreign);
  if (x.max_minutes.trim() && !(Number.isInteger(Number(x.max_minutes)) && Number(x.max_minutes) >= 1)) e.max_minutes = tx("Enter whole minutes, 1 or more.");
  return e;
}

export function validateTask(f: TaskForm, targets: readonly ExecutionTarget[], mode: SubmitMode, workspace?: Workspace): Errors {
  const e: Errors = mode === "draft" ? {} : validateExec(f.exec, targets, mode === "run");
  if (!f.title.trim()) e.title = tx("Give the task a title.");
  if (mode === "run" && workspace?.settings.execution_enabled === false) e.target ??= tx("Execution is switched off for {0}. Change it in the workspace settings.", workspace.name);
  return e;
}

export function toExecConfig(x: ExecForm): ExecConfig | undefined {
  if (!x.target) return undefined;
  const [machine_id = "", provider = ""] = x.target.split("|");
  return {
    machine_id,
    provider,
    cwd: x.cwd.trim() || undefined,
    use_worktree: x.use_worktree,
    permission_mode: x.permission_mode || undefined,
    model: x.model.trim() || undefined,
    effort: x.effort || undefined,
    subagent_model: x.subagent_model || undefined,
    role_models: Object.values(x.role_models).some(Boolean) ? x.role_models : undefined,
    max_duration_sec: x.max_minutes.trim() && Number(x.max_minutes) > 0 ? Math.round(Number(x.max_minutes) * 60) : undefined,
    accept_provider_result: x.accept_provider_result,
    knowledge_projects: x.knowledge_projects ?? undefined,
    team: x.team || undefined,
  };
}
export function fromExecConfig(c: ExecConfig | null | undefined): ExecForm {
  const team = c?.team === "lead" || c?.team === "solo" ? c.team : "";
  if (!c?.machine_id || !c.provider) return { ...emptyExec, team };
  return {
    target: `${c.machine_id}|${c.provider}`,
    cwd: c.cwd ?? "",
    use_worktree: !!c.use_worktree,
    permission_mode: c.permission_mode ?? "",
    model: c.model ?? "",
    effort: c.effort ?? "",
    subagent_model: c.subagent_model ?? "",
    role_models: c.role_models ?? {},
    max_minutes: c.max_duration_sec ? String(Math.max(1, Math.round(c.max_duration_sec / 60))) : "",
    accept_provider_result: !!c.accept_provider_result,
    knowledge_projects: c.knowledge_projects ?? null,
    team,
  };
}

export function toCreateBody(f: TaskForm, mode: SubmitMode): TaskCreate {
  const criteria = f.criteria.map((t) => t.trim()).filter(Boolean);
  return {
    title: f.title.trim(),
    description: f.description.trim() || undefined,
    workspace_id: f.workspace_id || undefined,
    project_id: f.project_id || undefined,
    repository_id: f.repository_id || undefined,
    parent_task_id: f.parent_task_id || undefined,
    priority: Number(f.priority),
    tags: parseTags(f.tags),
    acceptance_criteria: criteria.map((text) => ({ text, done: false })),
    depends_on: f.depends_on,
    // A task that is only written down keeps the choice of who does it.
    exec_config: toExecConfig(f.exec) ?? (f.exec.team ? { team: f.exec.team } : undefined),
    workflow_id: f.workflow_id || undefined,
    stage_models: f.workflow_id && Object.values(f.stage_models).some(Boolean) ? f.stage_models : undefined,
    draft: mode === "draft" || undefined,
    run: mode === "run" || undefined,
  };
}
