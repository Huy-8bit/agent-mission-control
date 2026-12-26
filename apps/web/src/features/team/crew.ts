import type { Agent, AgentRole, ExecutionTarget, Execution, Project } from "@/api/types";
import { tr, tx } from "@/lib/i18n";

type Models = ExecutionTarget["models"];
type Choice = { model: string; subagent_model: string; role_models: Record<string, string> };

/** Strongest first. */
const TIERS = ["strong", "balanced", "fast"];

/** "@strong" as the model of that provider, so that a person reads its name. A tier that it does not report stays as it is. */
export const modelOfTier = (want: string, models: Models) => (want.startsWith("@") ? (models.find((m) => m.tier === want.slice(1))?.id ?? want) : want);
const tierOf = (model: string, models: Models) => (model.startsWith("@") ? model.slice(1) : models.find((m) => m.id === model)?.tier);
/** The tiers that the provider reports, strongest first. */
export const reportedTiers = (models: Models) => TIERS.filter((t) => models.some((m) => m.tier === t));
/** The next weaker tier that the provider reports, or the same one when there is none. */
const weaker = (tier: string, models: Models) => reportedTiers(models).find((t) => TIERS.indexOf(t) > TIERS.indexOf(tier)) ?? tier;

/** What a role does, in few words. Roles of the person's own are described by themselves. */
const SCOPE: Record<string, string> = {
  explorer: tx("Searches files and documents"),
  analyst: tx("Clarifies the request"),
  architect: tx("Plans the steps"),
  implementer: tx("Builds one clear step"),
  "senior-implementer": tx("Difficult or risky changes"),
  "quick-editor": tx("Small mechanical edits"),
  designer: tx("Interface and wording"),
  reviewer: tx("Reviews the result"),
  tester: tx("Runs the checks"),
  documenter: tx("Updates the documents"),
};
export const scopeOf = (role: Pick<AgentRole, "key" | "description">) => (Object.hasOwn(SCOPE, role.key) ? (SCOPE[role.key] as string) : tr(role.description));

export type Member = {
  role: AgentRole;
  /** An agent of the project that stands in for the role. Its model is its own and is not known here. */
  own?: string;
  /** A model ID or "@tier". Empty: that of the supervisor. */
  model: string;
};
export type Crew = {
  lead: string;
  /** One model for every worker, and where that was set. It goes before the choices per role. */
  forced?: { model: string; by: "task" | "project" };
  /** The project's model for all, when the task chose models for single roles: then only the default of the others. */
  fallback?: string;
  members: Member[];
};

/**
 * Who would do the work and on which model, in the order of the server: the task's model for all
 * workers, the task's model per role, the project's model for all workers, the model of the role.
 */
export function crewOf(roles: readonly AgentRole[], x: Choice, project?: Project): Crew {
  const offered = roles.filter((r) => r.subagent);
  // A choice for a role that an agent of the project stands in for reaches nobody.
  const chooses = offered.some((r) => x.role_models[r.key] && !project?.role_agents[r.key]);
  const common = project?.subagent_model || undefined;
  const forced: Crew["forced"] = x.subagent_model ? { model: x.subagent_model, by: "task" } : common && !chooses ? { model: common, by: "project" } : undefined;
  return {
    lead: x.model || project?.model || "@strong",
    forced,
    fallback: forced ? undefined : common,
    members: offered.map((role) => {
      const own = project?.role_agents[role.key] || undefined;
      return { role, own, model: forced?.model ?? (own ? "" : x.role_models[role.key] || common || role.model) };
    }),
  };
}

export type Preset = "recommended" | "save" | "best";
/** A preset is nothing but choices for the supervisor and the roles. */
export function presetOf(preset: Preset, roles: readonly AgentRole[], models: Models, project?: Project): Pick<Choice, "model" | "role_models"> {
  if (preset === "recommended") return { model: "", role_models: {} };
  const members = roles.filter((r) => r.subagent && !project?.role_agents[r.key]);
  if (preset === "best") return { model: "@strong", role_models: Object.fromEntries(members.map((r) => [r.key, "@strong"])) };
  const lower = (model: string) => { const tier = tierOf(model, models); return tier ? `@${weaker(tier, models)}` : undefined; };
  return {
    model: lower(project?.model || "@strong") ?? "",
    role_models: Object.fromEntries(members.flatMap((r) => { const usual = project?.subagent_model || r.model; const m = usual ? lower(usual) : undefined; return m ? [[r.key, m]] : []; })),
  };
}
export const isPreset = (p: Pick<Choice, "model" | "role_models">, x: Choice) =>
  p.model === x.model && Object.keys(p.role_models).length === Object.values(x.role_models).filter(Boolean).length && Object.entries(p.role_models).every(([k, v]) => x.role_models[k] === v);

/**
 * Whether the main agent of a session directs workers, and so is called the supervisor. Not so
 * for a solo run, or for a session that Mission Control did not start.
 */
export function supervises(session: string | null | undefined, executions: readonly Execution[], agents: readonly Agent[]): boolean {
  const run = executions.filter((x) => x.session_id === session).sort((a, b) => b.attempt - a.attempt)[0];
  if (!session || !run || run.config.team === "solo") return false;
  return run.config.team === "lead" || agents.some((a) => !a.is_main && a.session_id === session);
}
