import { SlidersHorizontal } from "lucide-react";
import { useId, useState, type ReactNode } from "react";
import { Link } from "react-router";
import { useFactory } from "@/api/queries";
import type { ExecutionTarget, Project } from "@/api/types";
import { ModelBadge } from "@/components/model-badge";
import { RoleAvatar } from "@/components/role";
import { Button } from "@/components/ui/button";
import { ModelSelect, modelName } from "@/features/factory/models";
import { cn } from "@/lib/cn";
import { tr, tx } from "@/lib/i18n";
import { crewOf, isPreset, modelOfTier, presetOf, reportedTiers, scopeOf, type Member, type Preset } from "./crew";

type Choice = { model: string; subagent_model: string; role_models: Record<string, string> };

/** The line from the supervisor down to those below it. */
export const Trunk = ({ children }: { children: ReactNode }) => <div className="ml-4 space-y-3 border-l-2 border-line-strong pt-3 pl-4">{children}</div>;
export const Branch = ({ label, extra }: { label: ReactNode; extra?: ReactNode }) => (
  <div className="relative mb-1.5 flex flex-wrap items-center gap-x-2 text-sm font-medium text-ink-2 before:absolute before:top-1/2 before:-left-4 before:w-2.5 before:border-t-2 before:border-line-strong">
    <span>{label}</span>{extra}
  </div>
);
export const CARDS = "grid grid-cols-[repeat(auto-fill,minmax(min(100%,230px),1fr))] gap-2";

/** A worker that could be called on. It does nothing yet, which the dashed edge says too. */
export function Available({ role, name, scope, model, models, children }: { role: string; name: string; scope?: ReactNode; model: string; models: ExecutionTarget["models"]; children?: ReactNode }) {
  return (
    <li className="flex min-w-0 items-start gap-2.5 rounded-lg border border-dashed border-line-strong p-2.5">
      <RoleAvatar role={role} size="sm" />
      <span className="min-w-0 flex-1">
        <span className="block font-medium [overflow-wrap:anywhere]">{name}</span>
        {scope && <span className="line-clamp-2 text-xs text-ink-3">{scope}</span>}
        <span className="mt-1 flex min-w-0">{children ?? (model ? <ModelBadge model={modelOfTier(model, models)} /> : <span className="text-xs text-ink-3">{tx("Same model as the supervisor")}</span>)}</span>
      </span>
    </li>
  );
}

const PRESETS: { key: Preset; label: string; hint: string }[] = [
  { key: "recommended", label: tx("Recommended"), hint: tx("Each role on the model in its settings") },
  { key: "save", label: tx("Economy"), hint: tx("Everyone one tier lower") },
  { key: "best", label: tx("Best quality"), hint: tx("Everyone on the strongest model") },
];

/** The supervisor and the workers it can call on, and on which model each of them runs. */
export function CrewPreview({ exec, onChange, target, project }: { exec: Choice; /** Absent: only shown. */ onChange?: (p: Partial<Choice>) => void; target: ExecutionTarget | undefined; project: Project | undefined }) {
  const roles = useFactory().data?.roles;
  const [adjust, setAdjust] = useState(() => !!onChange && (!!exec.model || Object.keys(exec.role_models).length > 0));
  const id = useId();
  if (!roles) return null;
  const models = target?.models ?? [];
  const crew = crewOf(roles, exec, project);
  const can = !!onChange && models.length > 0;
  const editing = can && adjust;
  const tiers = reportedTiers(models);
  const setRole = (key: string, model: string) => {
    const { [key]: _old, ...rest } = exec.role_models;
    onChange?.({ role_models: model ? { ...rest, [key]: model } : rest });
  };
  const named = (model: string) => modelName(modelOfTier(model, models), models);
  const common = project?.subagent_model;
  const usual = (m: Member) => (common || m.role.model ? named(common || m.role.model) : tx("Same as the supervisor"));
  return (
    <section aria-labelledby={`${id}-h`} className="min-w-0 rounded-lg border bg-bg p-3">
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <h3 id={`${id}-h`} className="mr-auto text-sm font-semibold">{tx("The team for this task")}</h3>
        {can && <Button size="sm" aria-expanded={adjust} onClick={() => setAdjust(!adjust)}><SlidersHorizontal />{tx("Adjust models")}</Button>}
      </div>
      {editing && tiers.length > 0 && (
        <div role="group" aria-label={tx("Presets")} className="mb-2 flex flex-wrap gap-1.5">
          {PRESETS.filter((p) => p.key !== "save" || tiers.length > 1).map((p) => {
            const values = presetOf(p.key, roles, models, project);
            const on = isPreset(values, exec);
            return (
              <button key={p.key} type="button" aria-pressed={on} onClick={() => onChange?.(values)} title={p.key === "recommended" && common ? tx("Chooses nothing, so the project's {0} applies to all workers", named(common)) : p.hint} className={cn("rounded-md border border-line-strong bg-surface px-2.5 py-1 text-sm font-medium hover:bg-hover", on && "border-ink bg-selected")}>{p.label}</button>
            );
          })}
        </div>
      )}
      <div className="flex min-w-0 flex-wrap items-center gap-2.5 rounded-lg border bg-surface p-2.5">
        <RoleAvatar role="supervisor" />
        <span className="min-w-0 flex-[1_1_10rem]"><span className="block font-semibold">{tx("Supervisor")}</span><span className="block text-xs text-ink-3">{tx("Splits the work, hands it out and checks the result")}</span></span>
        {editing ? <ModelSelect size="sm" className="w-48" tiers reported label={tx("Model of the supervisor")} empty={project?.model ? tx("The project's: {0}", modelName(modelOfTier(project.model, models), models)) : tx("Strongest (recommended)")} models={models} value={exec.model} onChange={(model) => onChange?.({ model })} />
          : <ModelBadge model={modelOfTier(crew.lead, models)} />}
      </div>
      <Trunk>
        {crew.forced?.by === "task" && (
          <div role="note" className="flex flex-wrap items-center gap-x-2 gap-y-1 rounded-md bg-warn-soft px-2.5 py-1.5 text-sm">
            <span className="min-w-0 flex-[1_1_14rem]">{tx("One model is set for all workers: {0}. It replaces the model of every role.", named(crew.forced.model))}</span>
            {onChange && <Button size="sm" onClick={() => onChange({ subagent_model: "" })}>{tx("Remove for this task")}</Button>}
          </div>
        )}
        {common && crew.forced?.by !== "task" && (
          <p role="note" className="rounded-md bg-hover px-2.5 py-1.5 text-sm text-ink-2">
            {crew.fallback ? tx("You chose models for single roles, so the model of the project {0}, {1}, is only the default of the other roles.", project?.name, named(common))
              : can ? tx("The project {0} sets {1} for all workers; once you choose a model for a role, the project's is only the default of the others.", project?.name, named(common))
              : tx("The project {0} sets one model for all workers: {1}.", project?.name, named(common))}{" "}
            {onChange && <Link className="text-accent hover:underline" target="_blank" rel="noreferrer" to={`/projects?id=${project?.id}`}>{tx("Change in the project")}</Link>}
          </p>
        )}
        <div>
          <Branch label={tx("Workers it can call on")} extra={<span className="tnum text-xs font-normal text-ink-3">{crew.members.length}</span>} />
          {crew.members.length === 0 ? <p className="text-sm text-ink-3">{tx("No role is offered as a worker. Switch one on in the library.")}</p> : (
            <ul aria-label={tx("Workers it can call on")} className={CARDS}>
              {crew.members.map((m) => (
                <Available key={m.role.key} role={m.role.key} name={tr(m.role.name)} scope={scopeOf(m.role)} model={m.model} models={models}>
                  {m.own && !crew.forced ? <span className="text-xs text-ink-3">{tx("The project's own agent: {0}", m.own)}</span>
                    : editing && !m.own && crew.forced?.by !== "task" ? <ModelSelect size="sm" className="w-full" tiers reported label={tx("Model for {0}", tr(m.role.name))} empty={usual(m)} models={models} value={exec.role_models[m.role.key] ?? ""} onChange={(v) => setRole(m.role.key, v)} />
                    : undefined}
                </Available>
              ))}
            </ul>
          )}
        </div>
      </Trunk>
    </section>
  );
}
