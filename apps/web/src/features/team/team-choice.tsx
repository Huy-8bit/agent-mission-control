import { useId } from "react";
import { useProviders } from "@/api/queries";
import type { ExecutionTarget } from "@/api/types";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";

export type Choice = { value: string; name: string; hint: string };

/** Whether a main agent can have workers there. Without a target or before the providers are known, nothing is ruled out. */
export function useHasWorkers(target: ExecutionTarget | undefined): boolean {
  const providers = useProviders().data;
  if (!target || !providers) return true;
  const level = providers.find((p) => p.machine_id === target.machine_id && p.descriptor.id === target.provider)?.descriptor.capabilities.subagent_observation?.level;
  return !!level && level !== "unsupported";
}

/** Who does the work: decided by its size, a main agent with workers, one agent, or (for a new task) a workflow. */
export function TeamChoice({ value, onChange, lead, more = [] }: { value: string; onChange: (v: string) => void; lead: boolean; more?: Choice[] }) {
  const id = useId();
  const options: Choice[] = [
    { value: "auto", name: tx("Automatic (recommended)"), hint: tx("Large work gets a main agent with workers, small work one agent.") },
    ...(lead ? [{ value: "lead", name: tx("Main agent + workers"), hint: tx("A main agent splits the work among workers that run at the same time, and checks the result.") }] : []),
    { value: "solo", name: tx("One agent"), hint: tx("One agent does all of it.") },
    ...more,
  ];
  return (
    <fieldset className="min-w-0">
      <legend className="mb-1 text-sm font-medium text-ink-2">{tx("Who does it")}</legend>
      <div className="grid gap-1.5 sm:grid-cols-2">
        {options.map((o, i) => (
          <label key={o.value} className={cn("flex cursor-pointer items-start gap-2.5 rounded-md border border-line-strong px-2.5 py-1.5 hover:bg-hover", value === o.value && "border-accent bg-selected")}>
            <input type="radio" name={`${id}-team`} className="mt-1 accent-(--accent)" checked={value === o.value} onChange={() => onChange(o.value)} aria-labelledby={`${id}-${i}`} aria-describedby={`${id}-${i}-hint`} />
            <span className="min-w-0"><span id={`${id}-${i}`} className="font-medium">{o.name}</span><span id={`${id}-${i}-hint`} className="block text-sm text-ink-3 [overflow-wrap:anywhere]">{o.hint}</span></span>
          </label>
        ))}
      </div>
      {!lead && <p className="mt-1 text-xs text-ink-3">{tx("This AI tool reports no sub-agents, so a main agent with workers is not offered.")}</p>}
    </fieldset>
  );
}
