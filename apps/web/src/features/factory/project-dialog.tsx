import { FileText, Folder, FolderSearch, LoaderCircle, Share2, Trash2 } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import type { ExecutionTarget, Factory, FolderScan, Project, ProjectInput, Workspace } from "@/api/types";
import { errorText, useDeleteProject, useSaveProject, useScanDirectory } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { Checkbox, Select } from "@/components/ui/controls";
import { Field, Input, Textarea } from "@/components/ui/input";
import { ConfirmButton, Dialog } from "@/components/ui/overlay";
import { ModelSelect } from "@/features/factory/models";
import { fullPath, SourceEditor } from "@/features/factory/sources";
import { workspaceName } from "@/features/shell/place";
import { ChooseFolder } from "@/features/tasks/exec-fields";
import { tr, tx } from "@/lib/i18n";

export type ProjectEdit = { id: string; from: ProjectInput; old?: Project };

const nameOf = (root: string) => root.split(/[\\/]/).filter(Boolean).at(-1) ?? root;
export const newProject = (workspace_id: string, machine_id?: string, root?: string): ProjectEdit => ({ id: crypto.randomUUID(), from: { workspace_id, machine_id: machine_id ?? null, root: root ?? null, name: root ? nameOf(root) : "" } });

/** The folder of the project: one that is allowed already, one that another project uses, or a new one. */
function RootField({ machine_id, root, targets, all, onChange }: { machine_id: string | null; root: string | null; targets: ExecutionTarget[]; all: Project[]; onChange: (machine_id: string, root: string) => void }) {
  const known = new Map<string, { machine: string; root: string }>();
  for (const t of targets) for (const r of t.allowed_roots) known.set(`${t.machine_id}|${r}`, { machine: t.machine_name, root: r });
  for (const p of all) if (p.root && p.machine_id) known.set(`${p.machine_id}|${p.root}`, { machine: p.machine_name ?? "", root: p.root });
  if (root && machine_id && !known.has(`${machine_id}|${root}`)) known.set(`${machine_id}|${root}`, { machine: "", root });
  return (
    <Field label={tx("Folder")} help={tx("Its agents work here. Several projects may use the same folder.")}>
      {(p) => (
        <div className="flex flex-wrap items-center gap-1.5">
          <Select {...p} className="min-w-0 flex-1" placeholder={tx("Choose a folder")} value={root && machine_id ? `${machine_id}|${root}` : undefined}
            onChange={(v) => { const x = v && known.get(v); if (x) onChange(v.slice(0, v.indexOf("|")), x.root); }}
            options={[...known].map(([value, x]) => ({ value, label: x.root, hint: targets.length > 1 ? x.machine : undefined }))} />
          {targets.map((t) => <ChooseFolder key={t.machine_id} machineId={t.machine_id} label={targets.length > 1 ? tx("Another folder on {0}…", t.machine_name) : tx("Another folder…")} onChosen={(dir) => onChange(t.machine_id, dir)} />)}
        </div>
      )}
    </Field>
  );
}

export function ProjectDialog({ id, from, old, factory, workspaces, targets, all, onClose }: ProjectEdit & { factory: Factory; workspaces: Workspace[]; targets: ExecutionTarget[]; all: Project[]; onClose: () => void }) {
  const [x, setX] = useState(() => ({ workspace_id: from.workspace_id || workspaces.find((w) => w.is_inbox)?.id || "", description: from.description ?? "", machine_id: from.machine_id ?? null, root: from.root ?? null, name: from.name, rules: from.rules ?? "", knowledge: from.knowledge ?? [], role_agents: from.role_agents ?? {}, workflow_id: from.workflow_id ?? null, model: from.model ?? "", subagent_model: from.subagent_model ?? "" }));
  const [found, setFound] = useState<FolderScan | null>(old?.scan ?? null);
  const save = useSaveProject();
  const remove = useDeleteProject();
  const scan = useScanDirectory();
  const set = (p: Partial<typeof x>) => setX((v) => ({ ...v, ...p }));
  const models = (targets.find((t) => t.machine_id === x.machine_id) ?? targets[0])?.models ?? [];
  // Agents of a project and one model for all workers reach only a tool that takes such definitions.
  const here = targets.filter((t) => !x.machine_id || t.machine_id === x.machine_id);
  const defines = !here.length || here.some((t) => t.agent_definitions);
  const look = (machine_id = x.machine_id, root = x.root) => {
    if (!machine_id || !root) return;
    scan.mutate({ machine_id, directory: root }, {
      onSuccess: (r) => {
        setFound(r.scan);
        // For a new project the likely sources are ticked already, except those that another project of the workspace shares.
        const shared = (ws: string, path: string) => workspaces.some((w) => w.id === ws && w.knowledge.some((k) => k.path === fullPath(r.directory, path))) || all.some((p) => p.workspace_id === ws && p.root === r.directory && p.knowledge.some((k) => k.path === path));
        if (!old) setX((v) => (v.knowledge.length ? v : { ...v, root: r.directory, knowledge: r.scan.sources.filter((s) => s.suggested && !shared(v.workspace_id, s.path)).map((s) => ({ path: s.path, about: "" })) }));
      },
    });
  };
  const started = useRef(false);
  useEffect(() => {
    if (started.current || old || !x.root) return;
    started.current = true;
    look();
  });
  const others = all.filter((p) => p.workspace_id === x.workspace_id && p.id !== id && p.knowledge.length > 0);
  const home = workspaces.find((w) => w.id === x.workspace_id);
  const inbox = home?.is_inbox, common = inbox ? 0 : (home?.knowledge.length ?? 0);
  const has = (p: string) => x.knowledge.some((k) => k.path === p);
  const add = (p: string) => { if (p && !has(p)) set({ knowledge: [...x.knowledge, { path: p, about: "" }] }); };
  const drop = (p: string) => set({ knowledge: x.knowledge.filter((k) => k.path !== p) });
  const agents = found?.agents ?? [];
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()} title={old ? tx("Project {0}", old.name) : tx("New project")} className="w-[min(96vw,1440px)]"
      footer={<>
        {old && <ConfirmButton danger variant="ghost" className="mr-auto" title={tx("Delete this project?")} body={tx("Its files, tasks and sessions stay. Agents no longer get its knowledge and rules.")} confirmLabel={tx("Delete")} onConfirm={() => remove.mutate(id, { onSuccess: onClose })}><Trash2 />{tx("Delete project")}</ConfirmButton>}
        <Button onClick={onClose}>{tx("Cancel")}</Button><Button variant="primary" disabled={save.isPending || !x.name.trim()} onClick={() => save.mutate({ id, body: x }, { onSuccess: onClose })}>{tx("Save")}</Button></>}>
      <div className="grid items-start gap-x-8 gap-y-5 xl:grid-cols-2 [&>p[role=alert]]:col-span-full">
        {save.error && <p role="alert" className="text-sm text-err">{errorText(save.error)}</p>}
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tx("Name")} required>{(p) => <Input {...p} autoFocus={!old} value={x.name} onChange={(e) => set({ name: e.target.value })} />}</Field>
          <Field label={tx("Workspace")} help={old && old.workspace_id !== x.workspace_id ? tx("Its repositories and tasks move along.") : undefined}>{(p) => <Select {...p} value={x.workspace_id} onChange={(v) => v && set({ workspace_id: v })} options={workspaces.map((w) => ({ value: w.id, label: workspaceName(w) }))} />}</Field>
        </div>
        <Field label={tx("Description")} help={tx("What it is and which subfolders it is about. The agents read this.")}>{(p) => <Textarea {...p} value={x.description} onChange={(e) => set({ description: e.target.value })} />}</Field>
        <RootField machine_id={x.machine_id} root={x.root} targets={targets} all={all} onChange={(machine_id, root) => { set({ machine_id, root, name: x.name || nameOf(root) }); setFound(null); started.current = true; look(machine_id, root); }} />

        <section aria-label={tx("Knowledge")} className="space-y-2">
          <div className="flex items-center gap-2"><h3 className="font-semibold">{tx("Knowledge")}</h3><Button size="sm" className="ml-auto" disabled={scan.isPending || !x.root} onClick={() => look()}>{scan.isPending ? <LoaderCircle className="animate-spin motion-reduce:animate-none" /> : <FolderSearch />}{scan.isPending ? tx("Looking…") : tx("Look for documents")}</Button></div>
          <p className="text-sm text-ink-3">{tx("The agents are told to look here before they conclude or change something. A short note helps them to choose.")}</p>
          {common > 0 && <p className="flex items-start gap-2 text-sm text-ink-2 [&_svg]:mt-0.5 [&_svg]:size-3.5 [&_svg]:shrink-0 [&_svg]:text-ink-3"><Share2 /><span>{tx("It also uses the {0} shared documents and the rules of the workspace.", common)}</span></p>}
          {others.length > 0 && !inbox && <p className="flex items-start gap-2 text-sm text-ink-2 [&_svg]:mt-0.5 [&_svg]:size-3.5 [&_svg]:shrink-0 [&_svg]:text-ink-3"><Share2 /><span>{tx("This workspace shares the knowledge of {0} already, so do not add it again.", others.map((p) => p.name).join(", "))}</span></p>}
          {scan.error && <p role="alert" className="text-sm text-err">{errorText(scan.error)}</p>}
          <SourceEditor value={x.knowledge} onChange={(knowledge) => set({ knowledge })} placeholder={tx("Another path, such as docs/design or a full path")} />
          {found && (
            <div className="rounded-md border">
              <p className="border-b bg-bg px-2.5 py-1 text-xs text-ink-3">{found.sources.length ? tx("Found in this folder. Only names were read, no contents.") : tx("No documents were found in this folder.")}{found.truncated && <> {tx("The folder is large, so the numbers are a minimum.")}</>}</p>
              <ul className="max-h-[40vh] divide-y overflow-y-auto">
                {found.sources.map((s) => (
                  <li key={s.path}><label className="flex cursor-pointer items-center gap-2 px-2.5 py-1 hover:bg-hover [&_svg]:size-3.5"><Checkbox checked={has(s.path)} onCheckedChange={(v) => (v === true ? add(s.path) : drop(s.path))} />{s.kind === "directory" ? <Folder className="text-ink-3" /> : <FileText className="text-ink-3" />}<span className="mono min-w-0 flex-1 [overflow-wrap:anywhere]">{s.path}</span>{s.kind === "directory" && <span className="tnum text-xs text-ink-3">{tx("{0} documents", s.documents)}</span>}</label></li>
                ))}
              </ul>
              {found.instructions.length > 0 && <p className="border-t px-2.5 py-1 text-xs text-ink-3">{tx("The agent reads these by itself: {0}", found.instructions.join(", "))}</p>}
            </div>
          )}
        </section>

        <Field label={tx("Rules of this project")} help={tx("Every agent of this project gets them, for example what it must never do.")}>{(p) => <Textarea {...p} className="min-h-24" value={x.rules} onChange={(e) => set({ rules: e.target.value })} />}</Field>

        <section className="space-y-2">
          <h3 className="font-semibold">{tx("How work is done here")}</h3>
          <div className="grid gap-3 sm:grid-cols-3">
            <Field label={tx("Way of working")}>{(p) => <Select {...p} clearable placeholder={tx("Automatic (recommended)")} value={x.workflow_id ?? undefined} onChange={(v) => set({ workflow_id: v ?? null })} options={factory.workflows.map((w) => ({ value: w.id, label: tr(w.name) }))} />}</Field>
            <Field label={tx("Model")}>{(p) => <ModelSelect {...p} tiers models={models} value={x.model} onChange={(model) => set({ model })} />}</Field>
            {(defines || x.subagent_model) && <Field label={tx("One model for all workers")}>{(p) => <ModelSelect {...p} tiers empty={tx("As their roles say")} models={models} value={x.subagent_model} onChange={(subagent_model) => set({ subagent_model })} />}</Field>}
          </div>
        </section>

        {((defines && agents.length > 0) || Object.keys(x.role_agents).length > 0) && (
          <section className="space-y-2">
            <h3 className="font-semibold">{tx("Agents of this project")}</h3>
            <p className="text-sm text-ink-3">{tx("The project defines its own agents. Choose which one takes the place of a role here.")}</p>
            <div className="grid gap-x-4 gap-y-2 sm:grid-cols-2">
              {factory.roles.map((r) => {
                const now = x.role_agents[r.key];
                const names = [...new Set([...agents.map((a) => a.name), ...(now ? [now] : [])])];
                return <Field key={r.key} label={tr(r.name)}>{(p) => <Select {...p} clearable placeholder={tx("The role as it is")} value={now} onChange={(v) => { const { [r.key]: _, ...rest } = x.role_agents; set({ role_agents: v ? { ...rest, [r.key]: v } : rest }); }} options={names.map((n) => ({ value: n, label: n, hint: agents.find((a) => a.name === n)?.description?.slice(0, 120) }))} />}</Field>;
              })}
            </div>
          </section>
        )}
      </div>
    </Dialog>
  );
}
