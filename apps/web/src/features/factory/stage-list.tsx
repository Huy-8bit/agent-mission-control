import { Hand, Scale } from "lucide-react";
import type { AgentRole, ExecutionTarget, WorkflowStage } from "@/api/types";
import { tr, tx } from "@/lib/i18n";
import { modelName, ModelSelect } from "./models";

/** The stages of a workflow in order: who does them, with which model, and where a person decides. */
export function StageList({ stages, roles, models, chosen, onChoose }: { stages: readonly WorkflowStage[]; roles: readonly AgentRole[]; models: ExecutionTarget["models"]; chosen?: Record<string, string>; onChoose?: (key: string, model: string) => void }) {
  return (
    <ol aria-label={tx("Stages")} className="divide-y overflow-hidden rounded-md border">
      {stages.map((s, i) => {
        const role = roles.find((r) => r.key === s.role);
        const usual = s.model || role?.model;
        return (
          <li key={s.key} className="flex flex-wrap items-center gap-x-2 gap-y-1 px-2.5 py-1.5">
            <span className="min-w-0 flex-1"><span className="font-medium"><span className="tnum text-ink-3">{i + 1}. </span>{tr(s.name)}</span> <span className="text-sm text-ink-3">{tr(role?.name) ?? s.role}</span>
              {(s.gate || s.verdict) && <span className="flex flex-wrap gap-x-3 text-xs text-ink-2 [&_svg]:mr-1 [&_svg]:inline [&_svg]:size-3">{s.gate && <span><Hand />{tx("You approve")}</span>}{s.verdict && <span><Scale />{tx("Goes on only after a clear PASS")}</span>}</span>}
            </span>
            {onChoose ? <ModelSelect size="sm" className="w-40" label={tx("Model for {0}", tr(s.name))} empty={usual ? modelName(usual, models) : tx("The usual model")} models={models} value={chosen?.[s.key] ?? ""} onChange={(m) => onChoose(s.key, m)} />
              : <span className="text-sm text-ink-3">{usual ? modelName(usual, models) : tx("The usual model")}</span>}
          </li>
        );
      })}
    </ol>
  );
}
