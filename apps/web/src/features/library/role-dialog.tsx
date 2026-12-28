import { Trash2 } from "lucide-react";
import { useState } from "react";
import type { AgentRole } from "@/api/types";
import { errorText, useDeleteRole, useExecutionTargets, useSaveRole } from "@/api/queries";
import { ApiError } from "@/api/client";
import { Button } from "@/components/ui/button";
import { Segmented, SwitchRow } from "@/components/ui/controls";
import { Field, Input, Textarea } from "@/components/ui/input";
import { ConfirmButton, Dialog } from "@/components/ui/overlay";
import { EffortSelect, ModelSelect, type allModels } from "@/features/factory/models";
import { tr, tx } from "@/lib/i18n";
import { NameList } from "./name-list";
import { inputOf, roleErrors, TOOL, type RoleInput } from "./role";

const TOOLS = ["Read", "Grep", "Glob", "Edit", "Write", "Bash", "WebFetch", "WebSearch", "Agent"];

export function RoleDialog({ id, from, old, roles, used, models, onClose }: { id: string; from: RoleInput; old?: AgentRole; roles: AgentRole[]; /** Names of the workflows that need it. */ used: string[]; models: ReturnType<typeof allModels>; onClose: () => void }) {
  const [x, setX] = useState<RoleInput>(() => inputOf(from));
  const [tried, setTried] = useState(false);
  const save = useSaveRole();
  const remove = useDeleteRole();
  const efforts = [...new Set((useExecutionTargets().data ?? []).flatMap((t) => t.efforts))];
  const mine = roleErrors(x, roles.filter((r) => r.id !== id));
  const theirs = save.error instanceof ApiError ? save.error.fields : {};
  const e = { ...theirs, ...(tried ? mine : {}) };
  const set = (p: Partial<RoleInput>) => setX({ ...x, ...p });
  const submit = () => {
    setTried(true);
    if (!Object.keys(mine).length) save.mutate({ id, body: { ...x, name: x.name.trim() } }, { onSuccess: onClose });
  };
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()} title={old ? tx("Edit {0}", tr(old.name)) : tx("New agent")} className="w-[min(96vw,1600px)]"
      footer={<>
        {old && !old.builtin && (used.length ? <span className="mr-auto text-sm text-ink-3">{tx("Cannot be deleted: {0} needs it.", used.join(", "))}</span>
          : <ConfirmButton danger variant="ghost" className="mr-auto" title={tx("Delete this agent?")} body={tx("Runs that are finished keep their history.")} confirmLabel={tx("Delete")} onConfirm={() => remove.mutate(id, { onSuccess: onClose })}><Trash2 />{tx("Delete")}</ConfirmButton>)}
        <Button onClick={onClose}>{tx("Cancel")}</Button><Button variant="primary" disabled={save.isPending} onClick={submit}>{tx("Save")}</Button></>}>
      <div className="grid gap-5 md:grid-cols-[minmax(0,1fr)_minmax(0,22rem)] xl:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
        <div className="space-y-3">
          {save.error && !Object.keys(theirs).length && <p role="alert" className="text-sm text-err">{errorText(save.error)}</p>}
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tx("Name")} required error={e.name}>{(p) => <Input {...p} autoFocus value={x.name} onChange={(v) => set({ name: v.target.value })} />}</Field>
            <Field label={tx("Key")} required error={e.key} help={old?.builtin ? tx("The key of a built-in agent is fixed.") : tx("The name that agents use, such as reviewer")}>{(p) => <Input {...p} className="mono" disabled={old?.builtin} value={x.key} onChange={(v) => set({ key: v.target.value.toLowerCase() })} />}</Field>
          </div>
          <Field label={tx("When to use it")} required error={e.description} help={tx("The main agent reads this to decide whom to give work to.")}>{(p) => <Textarea {...p} value={x.description} onChange={(v) => set({ description: v.target.value })} />}</Field>
          <Field label={tx("How it works")} required error={e.instructions} help={tx("The instructions that this agent gets.")}>{(p) => <Textarea {...p} className="min-h-44" value={x.instructions} onChange={(v) => set({ instructions: v.target.value })} />}</Field>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tx("Model")} error={e.model} help={tx("Fast for searching, strong for planning and review")}>{(p) => <ModelSelect {...p} tiers empty={tx("That of the run")} models={models} value={x.model} onChange={(model) => set({ model })} />}</Field>
            <Field label={tx("Effort")} error={e.effort}>{(p) => <EffortSelect {...p} efforts={efforts} value={x.effort} onChange={(effort) => set({ effort })} />}</Field>
          </div>
          <div className="divide-y border-y">
            <SwitchRow label={tx("Does not edit files")} help={tx("The editing tools are taken away. Commands still follow the permission mode.")} checked={x.read_only} onCheckedChange={(read_only) => set({ read_only })} />
            <SwitchRow label={tx("Offer as a sub-agent")} help={tx("Every run may give work to this role.")} checked={x.subagent} onCheckedChange={(subagent) => set({ subagent })} />
          </div>
          <section className="space-y-1.5">
            <h3 className="text-sm font-medium text-ink-2">{tx("Tools")}</h3>
            <p className="text-xs text-ink-3">{x.tools.length ? tx("Only the chosen tools, when it works as a sub-agent.") : tx("Nothing is chosen, so it may use every tool of the run.")} {tx("A stage of a workflow always has the tools of its run.")}</p>
            <NameList label={tx("Tools")} value={x.tools} usual={TOOLS} placeholder="mcp__server__tool" valid={TOOL} onChange={(tools) => set({ tools })} />
            {e.tools && <p role="alert" className="text-xs text-err">{e.tools}</p>}
          </section>
          <section className="space-y-1.5">
            <h3 className="text-sm font-medium text-ink-2">{tx("Skills")}</h3>
            <p className="text-xs text-ink-3">{tx("Names of skills that exist on the machine. It loads them when it starts as a sub-agent.")}</p>
            <NameList label={tx("Skills")} value={x.skills} placeholder={tx("Name of a skill")} valid={TOOL} onChange={(skills) => set({ skills })} />
            {e.skills && <p role="alert" className="text-xs text-err">{e.skills}</p>}
          </section>
        </div>
        <Preview x={x} />
      </div>
    </Dialog>
  );
}

/** The very words that reach the run. They are English because the engine writes them so. */
function Preview({ x }: { x: RoleInput }) {
  const [as, setAs] = useState<"sub" | "stage">(x.subagent ? "sub" : "stage");
  const block = "mono max-h-[40vh] overflow-auto rounded-md border bg-bg px-2.5 py-2 text-xs whitespace-pre-wrap [overflow-wrap:anywhere]";
  return (
    <aside aria-label={tx("What the agent is told")} className="space-y-3 md:border-l md:pl-5">
      <h3 className="font-semibold">{tx("What the agent is told")}</h3>
      <Segmented label={tx("Used as")} value={as} onChange={setAs} options={[{ value: "sub", label: tx("Sub-agent") }, { value: "stage", label: tx("Stage of a workflow") }]} />
      {as === "sub" ? (
        x.subagent ? <>
          <div><p className="mb-1 text-sm text-ink-3">{tx("The main agent sees this line and decides itself when to call it:")}</p><pre className={block}>{`- ${x.key || "…"}: ${x.description || "…"}`}</pre></div>
          <div><p className="mb-1 text-sm text-ink-3">{tx("The sub-agent starts with this, then gets the assignment:")}</p><pre className={block}>{x.instructions || "…"}</pre></div>
        </> : <p className="text-sm text-ink-3">{tx("It is not offered as a sub-agent. Only the stages of workflows use it.")}</p>
      ) : (
        <div><p className="mb-1 text-sm text-ink-3">{tx("The agent of the stage starts with this. The task, the results of earlier stages, the knowledge and the rules of the project follow.")}</p><pre className={block}>{`# Your role: ${x.name || "…"}\n\n${x.instructions || "…"}`}</pre></div>
      )}
      <p className="text-xs text-ink-3">{tx("If a project names an agent of its own for this role, that agent works there with its own instructions.")}</p>
    </aside>
  );
}
