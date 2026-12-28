import { Network, User, Workflow, type LucideIcon } from "lucide-react";
import { useId } from "react";
import { useProviders } from "@/api/queries";
import type { ExecutionTarget } from "@/api/types";
import { Checkbox } from "@/components/ui/controls";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";

export type Choice = { value: string; name: string; hint: string };

/** Whether a main agent can have workers there. Without a target or before the providers are known, nothing is ruled out. */
export function useHasWorkers(target: ExecutionTarget | undefined): boolean {
  const providers = useProviders().data;
  if (!target || !providers) return true;
  const caps = providers.find((p) => p.machine_id === target.machine_id && p.descriptor.id === target.provider)?.descriptor.capabilities;
  // An older collector does not name agent_definitions; there the sub-agents that it reports count, as on the server.
  const level = (caps?.agent_definitions ?? caps?.subagent_observation)?.level;
  return !!level && level !== "unsupported";
}

/**
 * Who does the work: a supervisor with workers, one agent, or (for a new task) a workflow.
 * The first is "auto", which the server turns into one agent for a single short question; "lead" insists on the team.
 */
export function TeamChoice({ value, onChange, lead, more = [] }: { value: string; onChange: (v: string) => void; lead: boolean; more?: Choice[] }) {
  const id = useId();
  const team = value === "auto" || value === "lead";
  const options: (Choice & { icon: LucideIcon; badge?: string })[] = [
    ...(lead ? [{ value: team ? value : "auto", icon: Network, name: tx("Supervisor + workers"), badge: tx("Recommended"), hint: tx("A supervisor splits the task, workers do the parts at the same time, and the result is checked.") }] : []),
    { value: "solo", icon: User, name: tx("One agent"), hint: tx("One agent does all of it.") },
    ...more.map((o) => ({ ...o, icon: Workflow })),
  ];
  const chosen = !lead && team ? "solo" : value;
  return (
    <fieldset className="min-w-0">
      <legend className="mb-1.5 text-sm font-medium text-ink-2">{tx("Who does it")}</legend>
      <div className="grid gap-2 sm:grid-cols-2">
        {options.map((o, i) => (
          <label key={o.value} className={cn("flex min-w-0 cursor-pointer items-start gap-2.5 rounded-lg border border-line-strong p-2.5 hover:bg-hover", chosen === o.value && "border-ink bg-selected ring-1 ring-ink")}>
            <input type="radio" name={`${id}-team`} className="sr-only peer" checked={chosen === o.value} onChange={() => onChange(o.value)} aria-labelledby={`${id}-${i}`} aria-describedby={`${id}-${i}-hint`} />
            <span className={cn("flex size-8 shrink-0 items-center justify-center rounded-lg peer-focus-visible:ring-2 peer-focus-visible:ring-accent", chosen === o.value ? "bg-ink text-bg" : "bg-hover text-ink-2")}><o.icon className="size-4" aria-hidden /></span>
            <span className="min-w-0">
              <span className="flex flex-wrap items-center gap-x-1.5"><span id={`${id}-${i}`} className="font-medium">{o.name}</span>{o.badge && <span className="rounded-full bg-selected px-1.5 text-2xs font-medium text-ink-2">{o.badge}</span>}</span>
              <span id={`${id}-${i}-hint`} className="block text-sm text-ink-3 [overflow-wrap:anywhere]">{o.hint}</span>
            </span>
          </label>
        ))}
      </div>
      {lead && team && (
        <label className="mt-1.5 flex cursor-pointer items-center gap-2 text-sm text-ink-2"><Checkbox checked={value === "lead"} onCheckedChange={(v) => onChange(v === true ? "lead" : "auto")} />{tx("Use the team even for one short question")}</label>
      )}
      {!lead && <p className="mt-1 text-xs text-ink-3">{tx("This AI tool takes no sub-agents from Mission Control, so a supervisor with workers is not offered.")}</p>}
    </fieldset>
  );
}
