import { Trash2, TriangleAlert } from "lucide-react";
import { Link } from "react-router";
import type { AgentRole, ExecutionTarget } from "@/api/types";
import { Button } from "@/components/ui/button";
import { Checkbox, Select, SwitchRow } from "@/components/ui/controls";
import { Field, Input, Textarea } from "@/components/ui/input";
import { EffortSelect, ModelSelect } from "@/features/factory/models";
import { tr, tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { connect, disconnect, ordered, remove, waitsFor, type Draft } from "./model";

type Props = { s: Draft; stages: Draft[]; roles: readonly AgentRole[]; models: ExecutionTarget["models"]; efforts: readonly string[]; problems?: string[]; /** Absent: read only. */ onChange?: (l: Draft[]) => void };

/** Everything about one stage. The canvas shows it in its side panel, the list below each stage. */
export function StageForm({ s, stages, roles, models, efforts, problems, onChange }: Props) {
  const to = useTo();
  const locked = !onChange;
  const set = (p: Partial<Draft>) => onChange?.(stages.map((x) => (x.uid === s.uid ? { ...x, ...p } : x)));
  const role = roles.find((r) => r.key === s.role);
  const others = (ordered(stages) ?? stages).filter((x) => x.uid !== s.uid);
  return (
    <fieldset disabled={locked} className="min-w-0 space-y-3">
      <legend className="sr-only">{tr(s.name) || tx("Stage")}</legend>
      {problems && <ul role="alert" className="space-y-1 rounded-md border border-err/50 bg-err/8 px-2.5 py-2 text-sm text-err">{problems.map((p) => <li key={p} className="flex gap-1.5"><TriangleAlert className="mt-0.5 size-3.5 shrink-0" aria-hidden /><span>{p}</span></li>)}</ul>}
      <div className="grid gap-3 @min-[420px]:grid-cols-2">
        <Field label={tx("Name")} required>{(p) => <Input {...p} value={locked ? tr(s.name) : s.name} onChange={(e) => set({ name: e.target.value })} />}</Field>
        <Field label={tx("Key")} required>{(p) => <Input {...p} className="mono" value={s.key} spellCheck={false} onChange={(e) => set({ key: e.target.value.toLowerCase() })} />}</Field>
      </div>
      <Field label={tx("Who does it")} required help={role && <>{tr(role.description)} <Link className="text-accent hover:underline" to={to("/library", { role: role.id })}>{tx("Open in the library")}</Link></>}>
        {(p) => <Select {...p} disabled={locked} value={s.role} placeholder={tx("Choose an agent")} onChange={(v) => v && set({ role: v })} options={roles.map((r) => ({ value: r.key, label: tr(r.name) }))} />}
      </Field>
      <Field label={tx("What to do in this stage")} help={tx("Added to what the agent is told by its role. It gets the task and the results of the stages before it.")}>{(p) => <Textarea {...p} className="min-h-28" value={locked ? (tr(s.instructions) ?? "") : s.instructions} onChange={(e) => set({ instructions: e.target.value })} />}</Field>
      <div className="grid gap-3 @min-[420px]:grid-cols-2">
        <Field label={tx("Model")}>{(p) => <ModelSelect {...p} tiers empty={tx("As its role says")} models={models} value={s.model} onChange={(model) => set({ model })} />}</Field>
        <Field label={tx("Effort")}>{(p) => <EffortSelect {...p} empty={tx("As its role says")} efforts={efforts} value={s.effort} onChange={(effort) => set({ effort })} />}</Field>
      </div>
      <div role="group" aria-label={tx("Waits for")}>
        <p className="text-sm font-medium text-ink-2">{tx("Waits for")}</p>
        <p className="mb-1 text-xs text-ink-3">{s.after.length ? tx("It starts when all of these are done, and gets their results.") : tx("Nothing: it starts at once, at the same time as others that wait for nothing.")}</p>
        <ul>
          {others.map((o) => {
            const cycle = !s.after.includes(o.uid) && waitsFor(stages, o.uid, s.uid);
            return <li key={o.uid}><label className="flex min-h-7 items-center gap-2" title={cycle ? tx("{0} waits for this stage already.", tr(o.name)) : undefined}>
              <Checkbox aria-label={tr(o.name) || o.key} checked={s.after.includes(o.uid)} disabled={locked || cycle} onCheckedChange={(v) => onChange?.(v === true ? connect(stages, o.uid, s.uid) : disconnect(stages, o.uid, s.uid))} />
              <span className={cycle ? "text-ink-3" : undefined}>{tr(o.name) || o.key}</span>{cycle && <span className="text-xs text-ink-3">{tx("comes later")}</span>}
            </label></li>;
          })}
        </ul>
      </div>
      <div className="divide-y border-y">
        <SwitchRow disabled={locked} label={tx("I approve the result before the next stage")} checked={s.gate} onCheckedChange={(gate) => set({ gate })} />
        <SwitchRow disabled={locked} label={tx("Go on only after a clear PASS")} help={tx("The agent ends with PASS or CHANGES. With CHANGES the work waits for you, and you can send it back.")} checked={s.verdict} onCheckedChange={(verdict) => set({ verdict })} />
      </div>
      {onChange && <Button variant="danger" disabled={stages.length === 1} onClick={() => onChange(remove(stages, s.uid))}><Trash2 />{tx("Remove this stage")}</Button>}
    </fieldset>
  );
}
