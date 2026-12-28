import { BookOpen, CircleAlert, FolderOpen, LoaderCircle } from "lucide-react";
import type { ReactNode } from "react";
import type { ExecutionTarget, Repository } from "@/api/types";
import { useChooseDirectory, useProjects, useWorkspaces } from "@/api/queries";
import { CopyText, Disclosure } from "@/components/layout";
import { SimulatedBadge } from "@/components/status";
import { Button } from "@/components/ui/button";
import { Checkbox, Segmented, Select, SwitchRow, type Option } from "@/components/ui/controls";
import { Field, Input } from "@/components/ui/input";
import { EffortSelect, ModelSelect, projectsAt } from "@/features/factory/models";
import { cn } from "@/lib/cn";
import { defaultCwd, dropForeignModels, emptyExec, findTarget, onTarget, targetKey, underRoot, type Errors, type ExecForm } from "./form";
import { useMachineWords } from "@/features/shell/machines";
import { tr, tx } from "@/lib/i18n";

export function ModePicker({ modes, value, onChange, error, current, autoFocus }: { modes: ExecutionTarget["execution_modes"]; value: string; onChange: (v: string) => void; error?: string; /** The mode that a task has now. Marked, and the choice is not a required field of a form then. */ current?: string | null; autoFocus?: boolean }) {
  return (
    <fieldset>
      <legend className="mb-1 text-sm font-medium text-ink-2">{tx("Permission mode")}{current === undefined && <span className="text-err" aria-hidden> *</span>}</legend>
      <div className={cn("divide-y overflow-hidden rounded-md border border-line-strong", error && "border-err")}>
        {modes.map((m) => (
          <label key={m.id} className={cn("flex cursor-pointer items-start gap-2.5 px-2.5 py-1.5 hover:bg-hover", value === m.id && "bg-selected")}>
            <input type="radio" name="permission_mode" className="mt-1 accent-(--accent)" checked={value === m.id} onChange={() => onChange(m.id)} autoFocus={autoFocus && value === m.id} />
            <span className="min-w-0 [overflow-wrap:anywhere]"><span className="font-medium">{tr(m.name)}</span>{m.id === current && <span className="ml-1.5 rounded-sm border border-line-strong px-1 text-2xs text-ink-2">{tx("Current")}</span>}<span className="block text-sm text-ink-3">{tr(m.description)}</span></span>
          </label>
        ))}
        {!modes.length && <p className="px-2.5 py-2 text-sm text-ink-3">{tx("This provider declares no execution modes.")}</p>}
      </div>
      {error && <p role="alert" className="mt-1 text-xs text-err">{error}</p>}
    </fieldset>
  );
}

/** The system's own folder window on that machine. Choosing there is the permission, and it is remembered. */
export function ChooseFolder({ machineId, onChosen, variant, label }: { machineId: string; onChosen?: (dir: string) => void; variant?: "primary"; label?: string }) {
  const choose = useChooseDirectory();
  return (
    <Button size="sm" className="h-7 shrink-0" variant={variant} disabled={choose.isPending} onClick={() => choose.mutate(machineId, { onSuccess: (r) => { if (r.directory) onChosen?.(r.directory); } })}>
      {choose.isPending ? <LoaderCircle className="animate-spin motion-reduce:animate-none" /> : <FolderOpen />}{choose.isPending ? tx("Choose in the window that opened") : (label ?? tx("Choose folder…"))}
    </Button>
  );
}

const NEEDS_FOLDER = /^(Execution is off in the collector's configuration|The collector has no allowed directories)/;

/** Why nothing can run now, and the one thing that a person on that machine has to do. */
function CannotRun({ targets, directory, onChosen }: { targets: ExecutionTarget[]; directory?: string; onChosen: (t: ExecutionTarget, dir: string) => void }) {
  const { place } = useMachineWords();
  const fixable = targets.find((t) => !t.simulated && NEEDS_FOLDER.test(t.reason));
  if (fixable) {
    return (
      <div role="note" className="space-y-2 rounded-md border border-line-strong bg-hover/50 px-3 py-2 text-sm">
        <p className="font-medium">{tx("Choose the folder that the agent may work in")}</p>
        <p className="text-ink-2">{tx("A window opens on {0}. You allow a folder once; the folders inside it are included and it is remembered.", place(fixable.machine_name))}</p>
        <ChooseFolder machineId={fixable.machine_id} variant="primary" onChosen={(dir) => onChosen(fixable, dir)} />
      </div>
    );
  }
  const reasons = [...new Set(targets.filter((t) => !t.simulated).map((t) => t.reason).filter(Boolean))];
  const command = `./bin/amc-collector allow ${/^[\w./~-]+$/.test(directory ?? "") ? directory : directory ? `'${directory.replaceAll("'", "'\\''")}'` : tx("/path/to/project")}`;
  return (
    <div role="note" className="space-y-1.5 rounded-md border border-warn/50 bg-warn/8 px-3 py-2 text-sm">
      <p className="font-medium">{tx("Tasks cannot run yet")}</p>
      {reasons.length > 0 && <ul className="text-ink-2">{reasons.map((r) => <li key={r}>{tr(r)}</li>)}</ul>}
      <p className="text-ink-2">{tx("Start Mission Control on that machine with the command amc. To allow a folder without a window:")}</p>
      <CopyText text={command} className="max-w-full" />
      <p className="text-ink-3">{tx("You can create the task now and run it later.")}</p>
    </div>
  );
}

/** Which knowledge the agent will get, by the project or else by the directory. */
function KnowledgeLine({ machineId, cwd, workspaceId, projectId }: { machineId: string; cwd: string; workspaceId?: string; projectId?: string }) {
  const all = useProjects().data;
  const workspaces = useWorkspaces().data;
  if (!all || !cwd.trim()) return null;
  const here = all.filter((p) => !workspaceId || p.workspace_id === workspaceId);
  const at = projectsAt(here, machineId, cwd.trim());
  const own = here.find((p) => p.id === projectId) ?? (at.length === 1 ? at[0] : undefined);
  const elsewhere = at.length ? undefined : projectsAt(all, machineId, cwd.trim())[0];
  if (elsewhere) return (
    <p role="alert" className="flex items-start gap-1.5 text-sm text-err [&_svg]:mt-0.5 [&_svg]:size-3.5 [&_svg]:shrink-0"><CircleAlert /><span>{tx("This folder belongs to the project {0} of the workspace {1}. Choose that workspace to run here.", elsewhere.name, workspaces?.find((x) => x.id === elsewhere.workspace_id)?.name ?? "")}</span></p>
  );
  const shared = workspaces?.find((x) => x.id === workspaceId)?.is_inbox ? [] : here.filter((p) => p !== own && p.knowledge.length > 0);
  const link = `/projects?${new URLSearchParams(own ? { id: own.id } : { ...(workspaceId && { workspace: workspaceId }), machine: machineId, add: cwd.trim() }).toString()}`;
  return (
    <p className="flex items-start gap-1.5 text-sm text-ink-2 [&_svg]:mt-0.5 [&_svg]:size-3.5 [&_svg]:shrink-0">
      <BookOpen />
      <span className="min-w-0 [overflow-wrap:anywhere]">
        {own?.knowledge.length ? tx("Knowledge of {0}: {1}", own.name, own.knowledge.map((k) => k.path).join(", ")) : own ? tx("{0} has no knowledge sources yet.", own.name) : at.length > 1 ? tx("Several projects work in this folder. Choose one, so that the agent knows which is meant.") : tx("This folder has no knowledge set up, so the agent only finds what it looks for itself.")}{" "}
        {shared.length > 0 && <span className="block">{tx("Shared in the workspace: {0}.", shared.map((p) => p.name).join(", "))}</span>}
        {(own || !at.length) && <a className="text-accent hover:underline" target="_blank" rel="noreferrer" href={link}>{own ? tx("Change") : tx("Set it up")}</a>}
      </span>
    </p>
  );
}

/** Whose knowledge the run is told about: as usual, or only that of chosen projects. */
function KnowledgeChoice({ value, onChange, workspaceId, projectId, children }: { value: string[] | null; onChange: (v: string[] | null) => void; workspaceId?: string; projectId?: string; children: ReactNode }) {
  const here = (useProjects().data ?? []).filter((p) => p.workspace_id === workspaceId);
  if (!here.length) return <>{children}</>;
  return (
    <fieldset className="space-y-1.5">
      <legend className="mb-1 text-sm font-medium text-ink-2">{tx("Knowledge")}</legend>
      <Segmented label={tx("Knowledge")} value={value ? "chosen" : "usual"} onChange={(v) => onChange(v === "usual" ? null : here.filter((p) => p.id === projectId || p.knowledge.length > 0).map((p) => p.id))} options={[{ value: "usual", label: tx("As usual") }, { value: "chosen", label: tx("Choose projects") }]} />
      {!value ? children : (
        <ul aria-label={tx("Projects whose knowledge the agent gets")} className="divide-y rounded-md border border-line-strong">
          {here.map((p) => (
            <li key={p.id}><label className="flex cursor-pointer items-start gap-2 px-2.5 py-1.5 hover:bg-hover"><Checkbox className="mt-0.5" checked={value.includes(p.id)} onCheckedChange={(v) => onChange(v === true ? [...value, p.id] : value.filter((x) => x !== p.id))} />
              <span className="min-w-0"><span className="font-medium">{p.name}</span><span className="block text-xs text-ink-3 [overflow-wrap:anywhere]">{p.knowledge.length ? p.knowledge.map((k) => k.path).join(", ") : tx("No knowledge sources")}</span></span></label></li>
          ))}
        </ul>
      )}
      {value?.length === 0 && <p className="text-sm text-ink-2">{tx("The agent is told about no knowledge source.")}</p>}
    </fieldset>
  );
}

export function ExecFields({
  value, onChange, errors, targets, repositories, repositoryId, defaultMode, staged, crew, workspaceId, projectId,
}: { staged?: boolean; /** The team view above chooses the models of the supervisor and the roles. */ crew?: boolean; workspaceId?: string; projectId?: string; value: ExecForm; onChange: (v: ExecForm) => void; errors: Errors; targets: ExecutionTarget[]; repositories: Repository[]; repositoryId?: string; defaultMode?: string | null }) {
  const set = (p: Partial<ExecForm>) => onChange({ ...value, ...p });
  const { on } = useMachineWords();
  const target = findTarget(targets, value.target);
  const options: Option[] = targets.map((t) => ({
    value: targetKey(t), text: on(t.provider_name, t.machine_name),
    label: <span className="flex items-center gap-1.5">{on(t.provider_name, t.machine_name)}{t.simulated && <SimulatedBadge />}</span>,
    hint: t.available ? undefined : <span className="flex items-center gap-1"><CircleAlert className="size-3" aria-hidden />{tr(t.reason) || tx("Not available")}</span>,
    disabled: !t.available && targetKey(t) !== value.target,
  }));
  // Known places of the chosen repository on that machine first, then every other known place there.
  const places = target
    ? repositories
        .flatMap((r) => r.locations.filter((l) => l.machine_id === target.machine_id).map((l) => ({ r, l })))
        .sort((a, b) => Number(b.r.id === repositoryId) - Number(a.r.id === repositoryId) || a.l.root.localeCompare(b.l.root))
        .filter((x, i, all) => all.findIndex((y) => y.l.root === x.l.root) === i)
    : [];
  const pickTarget = (key: string | undefined) => {
    const t = findTarget(targets, key ?? "");
    if (!t) return onChange(emptyExec);
    onChange({ ...onTarget(value, t, defaultMode), cwd: value.cwd || defaultCwd(t, repositories, repositoryId) });
  };
  return (
    <div className="space-y-3">
      {!targets.some((t) => t.available) && <CannotRun targets={targets} directory={repositories.find((r) => r.id === repositoryId)?.locations[0]?.root}
        onChosen={(t, cwd) => onChange({ ...onTarget(value, t, defaultMode), cwd })} />}
      <Field label={tx("Runs on")} error={errors.target} help={targets.length ? tx("The machine and the tool that do the work. Leave empty to only write the task down.") : undefined}>
        {(p) => <Select {...p} clearable placeholder={tx("Do not run, only write it down")} value={value.target || undefined} onChange={pickTarget} options={options} />}
      </Field>
      {target && (
        <>
          <Field label={tx("Directory")} required error={errors.cwd} help={target.allowed_roots.length ? tx("Allowed already: {0}. Choose another folder to add it; you are asked only once.", target.allowed_roots.join(", ")) : undefined}>
            {(p) => (
              <div className="space-y-1.5">
                <Input {...p} className="mono" value={value.cwd} onChange={(e) => set({ cwd: e.target.value })} placeholder="/path/to/repository" spellCheck={false} autoComplete="off" />
                <div className="flex flex-wrap gap-1.5">
                <ChooseFolder machineId={target.machine_id} onChosen={(cwd) => set({ cwd })} />
                {places.length > 0 && (
                  <Select size="sm" className="w-44 shrink-0" label={tx("Known directories")} placeholder={tx("Known projects")} value={undefined} onChange={(v) => v && set({ cwd: v })}
                    options={places.map(({ r, l }) => {
                      const ok = !target.allowed_roots.length || underRoot(l.root, target.allowed_roots);
                      return { value: l.root, label: `${r.name}${l.is_worktree ? " (worktree)" : ""}`, hint: <span className="mono">{l.root}{l.branch ? ` · ${l.branch}` : ""}{ok ? "" : ` · ${tx("not allowed")}`}</span>, disabled: !ok };
                    })} />
                )}
                </div>
              </div>
            )}
          </Field>
          <ModePicker modes={target.execution_modes} value={value.permission_mode} onChange={(permission_mode) => set({ permission_mode })} error={errors.permission_mode} />
          {!target.approvals && <p className="text-sm text-ink-2">{tx("{0} does not ask you during a run. What the permission mode does not allow is refused.", target.provider_name)}</p>}
          {errors.model && (
            <p role="alert" className="flex flex-wrap items-center gap-2 text-sm text-err">
              <span className="min-w-0">{errors.model}</span>
              <Button size="sm" onClick={() => onChange(dropForeignModels(value, target, targets))}>{tx("Use the usual model")}</Button>
            </p>
          )}
          <KnowledgeChoice value={value.knowledge_projects} onChange={(knowledge_projects) => set({ knowledge_projects })} workspaceId={workspaceId} projectId={projectId}>
            <KnowledgeLine machineId={target.machine_id} cwd={value.cwd} workspaceId={workspaceId} projectId={projectId} />
          </KnowledgeChoice>
          {(target.models.length > 0 || target.efforts.length > 0) && <div className="grid grid-cols-2 gap-3">
            {!crew && <Field label={tx("Model")} help={staged ? tx("For stages without their own") : undefined}>{(p) => <ModelSelect {...p} models={target.models} value={value.model} onChange={(model) => set({ model })} />}</Field>}
            <Field label={tx("Effort")}>{(p) => <EffortSelect {...p} efforts={target.efforts} value={value.effort} onChange={(effort) => set({ effort })} />}</Field>
            {target.agent_definitions && <Field label={tx("One model for all workers")}>{(p) => <ModelSelect {...p} empty={tx("As their roles say")} models={target.models} value={value.subagent_model} onChange={(subagent_model) => set({ subagent_model })} />}</Field>}
          </div>}
          <Disclosure defaultOpen={!!(errors.max_minutes || value.max_minutes || value.use_worktree || value.accept_provider_result)} summary={tx("More run settings")}><div className="space-y-3"><div className="grid grid-cols-2 gap-3">
            <Field label={tx("Full model name")} help={tx("Only for a model that is not in the list above")}>{(p) => <Input {...p} className="mono" value={value.model} onChange={(e) => set({ model: e.target.value })} spellCheck={false} autoComplete="off" />}</Field>
            <Field label={tx("Max duration, minutes")} error={errors.max_minutes} help={tx("Empty: no limit")}>{(p) => <Input {...p} inputMode="numeric" value={value.max_minutes} onChange={(e) => set({ max_minutes: e.target.value })} />}</Field>
          </div>
          {!staged && <div className="divide-y border-t">
            {(target.worktrees || value.use_worktree) && <SwitchRow label={tx("Work in a new Git worktree")} help={tx("Keeps the agent's changes apart from your working copy.")} checked={value.use_worktree} onCheckedChange={(use_worktree) => set({ use_worktree })} />}
            <SwitchRow label={tx("Complete automatically when the provider reports success")} help={tx("Off: the task waits for your review when the run ends.")} checked={value.accept_provider_result} onCheckedChange={(accept_provider_result) => set({ accept_provider_result })} />
          </div>}</div></Disclosure>
        </>
      )}
    </div>
  );
}
