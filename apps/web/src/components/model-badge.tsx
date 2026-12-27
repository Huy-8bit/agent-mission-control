import { useExecutionTargets } from "@/api/queries";
import { allModels, modelName } from "@/features/factory/models";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";

const TIERS: Record<string, { step: number; word: string }> = {
  fast: { step: 1, word: tx("Fast") },
  balanced: { step: 2, word: tx("Balanced") },
  strong: { step: 3, word: tx("Strongest") },
};
const HEIGHT = ["h-1.5", "h-2", "h-2.5"];

/**
 * The model in words, with one to three bars for its strength. The strength comes from `tier`, from an
 * "@tier" or from what the provider says about the model. It is never guessed from the name.
 */
export function ModelBadge({ model, tier, className }: { model?: string | null; tier?: string; className?: string }) {
  const models = allModels(useExecutionTargets(!!model && !model.startsWith("@")).data);
  const alias = model?.startsWith("@") ? model.slice(1) : undefined;
  const level = TIERS[tier || alias || models.find((m) => m.id === model)?.tier || ""];
  const name = !model ? tx("Model unknown") : ((alias && TIERS[alias]?.word) || modelName(model, models));
  return (
    <span className={cn("inline-flex h-5.5 max-w-full min-w-0 items-center gap-1.5 rounded-full border bg-surface px-2 text-xs font-medium", model ? "text-ink-2" : "text-ink-3", className)} title={model ?? undefined}>
      {level && (
        <span className="flex shrink-0 items-end gap-px">
          {HEIGHT.map((h, i) => <span key={h} aria-hidden className={cn("w-[3px] rounded-full", h, i < level.step ? "bg-ink-2" : "bg-line-strong")} />)}
          {name !== level.word && <span className="sr-only">{level.word}</span>}
        </span>
      )}
      <span className="truncate">{name}</span>
    </span>
  );
}
