import type { ExecutionTarget, Project } from "@/api/types";
import { Select, type Option } from "@/components/ui/controls";
import { tx } from "@/lib/i18n";
import { underRoot } from "../tasks/form";

type Model = ExecutionTarget["models"][number];

const TIERS: Record<string, string> = { strong: tx("Strongest"), balanced: tx("Balanced"), fast: tx("Fast and cheap") };
export const tierOptions: Option[] = Object.entries(TIERS).map(([k, label]) => ({ value: `@${k}`, label, hint: tx("The provider's model of this kind") }));

const EFFORTS: Record<string, string> = { low: tx("Low"), medium: tx("Medium"), high: tx("High"), xhigh: tx("Very high"), max: tx("Maximum") };
export const effortName = (e: string) => EFFORTS[e] ?? e;

/** "@fast" and "opus" as a person reads them. */
export function modelName(model: string, models: readonly Model[] = []): string {
  if (model.startsWith("@")) return TIERS[model.slice(1)] ?? model;
  return models.find((m) => m.id === model)?.name ?? model;
}

/** The models of every connected provider, each once. */
export function allModels(targets: readonly ExecutionTarget[] | undefined): Model[] {
  return (targets ?? []).flatMap((t) => t.models).filter((m, i, l) => l.findIndex((x) => x.id === m.id) === i);
}

type Control = { id?: string; "aria-describedby"?: string; "aria-invalid"?: true };

/** A value that the list does not know, such as a full model name, stays selectable. */
export function ModelSelect({ value, onChange, models, tiers, reported, empty = tx("The usual model"), label, size, className, ...p }: { value: string; onChange: (v: string) => void; models: readonly Model[]; tiers?: boolean; /** Offer only the tiers that these models have. */ reported?: boolean; empty?: string; label?: string; size?: "sm" | "md"; className?: string } & Control) {
  const known = reported ? tierOptions.filter((o) => models.some((m) => `@${m.tier}` === o.value)) : [];
  const options: Option[] = [...(tiers ? (known.length ? known : tierOptions) : []), ...models.map((m) => ({ value: m.id, label: m.name, hint: m.tier && TIERS[m.tier] }))];
  if (value && !options.some((o) => o.value === value)) options.push({ value, label: modelName(value) });
  return <Select {...p} label={label} size={size} className={className} clearable placeholder={empty} value={value || undefined} onChange={(v) => onChange(v ?? "")} options={options} />;
}

export function EffortSelect({ value, onChange, efforts, empty = tx("The usual effort"), label, size, className, ...p }: { value: string; onChange: (v: string) => void; efforts: readonly string[]; empty?: string; label?: string; size?: "sm" | "md"; className?: string } & Control) {
  const all = value && !efforts.includes(value) ? [...efforts, value] : efforts;
  return <Select {...p} label={label} size={size} className={className} clearable placeholder={empty} value={value || undefined} onChange={(v) => onChange(v ?? "")} options={all.map((e) => ({ value: e, label: effortName(e) }))} />;
}

/** The projects whose folder holds this directory, those of the deepest folder only. More than one can work there. */
export function projectsAt(projects: readonly Project[] | undefined, machine_id: string | undefined, cwd: string): Project[] {
  const l = (projects ?? []).filter((p) => p.root && p.machine_id === machine_id && underRoot(cwd, [p.root]));
  const deepest = Math.max(0, ...l.map((p) => p.root?.length ?? 0));
  return l.filter((p) => p.root?.length === deepest);
}
