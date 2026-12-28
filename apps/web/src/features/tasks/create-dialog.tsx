import { ChevronRight, Plus, X } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router";
import { toast } from "sonner";
import { ApiError } from "@/api/client";
import type { Project } from "@/api/types";
import { errorText, useCreateTask, useExecutionTargets, useFactory, useProjects, useRepositories, useWorkspaces } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/controls";
import { Field, Input, Textarea } from "@/components/ui/input";
import { ConfirmDialog, Dialog, Tip } from "@/components/ui/overlay";
import { PRIORITIES } from "@/lib/format";
import { useTo, useProjectFilter, useWorkspaceFilter } from "@/lib/nav";
import { cn } from "@/lib/cn";
import { useUi } from "@/stores/ui";
import { DropZone, UploadList } from "../chat/attachments";
import { FilePicker } from "../chat/picker";
import { useUploads } from "../chat/uploads";
import { projectsAt } from "../factory/models";
import { StageList } from "../factory/stage-list";
import { CrewPreview } from "../team/crew-view";
import { TeamChoice, useHasWorkers } from "../team/team-choice";
import { closeTaskDraft, titleOf, useTaskDraft } from "./draft";
import { ExecFields } from "./exec-fields";
import { defaultExec, emptyTask, findTarget, isForeignModel, toCreateBody, validateTask, type ExecForm, type SubmitMode, type TaskForm } from "./form";
import { TaskField, TaskName, TaskPicker } from "./pickers";
import { UploadButton } from "./task-files";
import { WhatHappens } from "./what-happens";
import { tr, tx } from "@/lib/i18n";

const only = <T,>(l: T[]): T | undefined => (l.length === 1 ? l[0] : undefined);

export function TaskCreateDialog() {
  const parentId = useUi((s) => s.createTask.parentId);
  const draft = useTaskDraft((s) => s.draft);
  const filterWs = useWorkspaceFilter(), filterProject = useProjectFilter();
  const navigate = useNavigate();
  const to = useTo();
  const workspaces = useWorkspaces().data ?? [];
  const targetList = useExecutionTargets().data;
  const targets = targetList ?? [];
  const { data: repositories } = useRepositories();
  const [fields, setF] = useState<TaskForm>({ ...emptyTask, parent_task_id: parentId ?? "", title: draft?.title ?? "", description: draft?.description ?? "", workspace_id: draft?.workspace_id ?? filterWs ?? "", project_id: draft?.project_id ?? (draft?.workspace_id && draft.workspace_id !== filterWs ? "" : filterProject) ?? "", repository_id: draft?.repository_id ?? "" });
  const [exec, setExec] = useState<ExecForm | null>(null); // null: nothing changed, the defaults below apply
  const [way, setWay] = useState<string | null>(null); // null: as the project says, else "auto", "lead", "solo" or a workflow
  const [mode, setMode] = useState<SubmitMode | null>(null);
  const [server, setServer] = useState<Record<string, string>>({});
  const [discard, setDiscard] = useState(false);
  const create = useCreateTask();
  // Without a workspace of its own a file can go to whichever the person chooses in the end.
  const uploads = useUploads(undefined, draft?.files?.filter((a) => draft.picked?.includes(a.id)));
  const allProjects = useProjects().data ?? [];

  const set = (p: Partial<TaskForm>) => setF((x) => ({ ...x, ...p }));
  const wsId = fields.workspace_id || workspaces.find((w) => w.is_inbox)?.id || "";
  const workspace = workspaces.find((w) => w.id === wsId);
  const projects = allProjects.filter((p) => p.workspace_id === wsId);
  const project = projects.find((p) => p.id === fields.project_id);
  const usualExec = defaultExec(targets, repositories ?? [], fields.repository_id, workspace?.settings.default_permission_mode);
  // The folder of the project. Without one, a workspace with a single folder leaves no doubt either.
  const roots = [...new Set((project ? [project] : projects).flatMap((p) => (p.root && usualExec.target.startsWith(`${p.machine_id}|`) ? [p.root] : [])))];
  if (!fields.repository_id && roots.length === 1) usualExec.cwd = roots[0] ?? "";
  // Without a title of its own, the task is named by the first line of what should be done.
  const f: TaskForm = { ...fields, title: fields.title.trim() ? fields.title : titleOf(fields.description), exec: exec ?? usualExec };
  const canRun = targets.some((t) => t.available) && workspace?.settings.execution_enabled !== false;
  const repos = useMemo(() => (repositories ?? []).filter((r) => !wsId || r.workspace_id === wsId), [repositories, wsId]);
  // Errors show after the first attempt, then follow the typing.
  const local = mode ? validateTask(f, targets, mode, workspace) : {};
  const factory = useFactory().data;
  // Until the person chooses, the way of working is that of the project.
  const target = findTarget(targets, f.exec.target);
  const usual = target ? (project ?? only(projectsAt(projects, target.machine_id, f.exec.cwd)))?.workflow_id : project?.workflow_id;
  const chosen = way ?? usual ?? "auto";
  const workflow = factory?.workflows.find((w) => w.id === chosen);
  f.workflow_id = workflow?.id ?? "";
  const lead = useHasWorkers(target);
  const team: ExecForm["team"] = workflow ? "" : chosen === "solo" ? "solo" : chosen === "lead" && lead ? "lead" : "";
  f.exec = { ...f.exec, team };
  // A stage model that was picked before the task moved to another provider does not go with it.
  if (target) f.stage_models = Object.fromEntries(Object.entries(fields.stage_models).filter(([, m]) => !isForeignModel(m, target, targets)));
  const crew = !workflow && lead && team !== "solo";
  const own = project ?? (target ? only(projectsAt(projects, target.machine_id, f.exec.cwd)) : undefined);
  const errors = { target: server["exec_config.machine_id"] ?? server["exec_config.provider"], cwd: server["exec_config.cwd"], permission_mode: server["exec_config.permission_mode"], model: server["exec_config.model"], max_minutes: server["exec_config.max_duration_sec"], title: server.title, ...local };
  // The options unfold by themselves when something there is missing or wrong, and stay open.
  const [options, setOptions] = useState(!!parentId);
  const missing = !!targetList && !!repositories && (!targets.some((t) => t.available) || (!f.exec.target && targets.some((t) => t.available && !t.simulated)) || (!!target && (!f.exec.cwd.trim() || !f.exec.permission_mode)));
  const wrong = !!(errors.target || errors.cwd || errors.permission_mode || errors.model || errors.max_minutes);
  useEffect(() => { if (missing || wrong) setOptions(true); }, [missing, wrong]);
  const dirty = fields.title.trim() !== "" || f.description.trim() !== "" || uploads.list.length > 0;
  const more = draft?.files?.filter((a) => !uploads.ids.includes(a.id)) ?? [];
  const inbox = workspaces.find((w) => w.is_inbox)?.id;
  const foreign = uploads.list.filter((u) => u.attachment && u.attachment.workspace_id !== wsId && u.attachment.workspace_id !== inbox);
  const fileError = uploads.broken ? tx("Remove the file that failed, or upload it again") : foreign.length ? tx("These files belong to another workspace: {0}", foreign.map((u) => u.name).join(", ")) : undefined;

  // What the person set for the run stays, only its folder follows the project.
  const follow = (p: Project | undefined) => { setWay(null); setExec((x) => (!p ? null : x && p.root && x.target.startsWith(`${p.machine_id}|`) ? { ...x, cwd: p.root } : x)); };

  const submit = (m: SubmitMode) => {
    setMode(m);
    setServer({});
    const found = validateTask(f, targets, m, workspace);
    if (found.target || found.cwd || found.permission_mode || found.model || found.max_minutes) setOptions(true);
    if (Object.keys(found).length || uploads.busy || fileError) return;
    create.mutate({ ...toCreateBody(f, m), workspace_id: wsId || undefined, attachment_ids: uploads.ids.length ? uploads.ids : undefined, conversation_id: draft?.conversation_id }, {
      onSuccess: (t) => {
        toast.success(m === "run" ? tx("Task created and queued") : m === "draft" ? tx("Draft saved") : tx("Task created"));
        closeTaskDraft();
        void navigate(to(`/tasks/${t.id}`));
      },
      onError: (e) => {
        if (e instanceof ApiError) setServer(e.fields);
        toast.error(errorText(e));
      },
    });
  };

  const busy = create.isPending || uploads.busy;
  return (
    <Dialog
      open
      onOpenChange={(v) => { if (!v) { if (dirty) setDiscard(true); else closeTaskDraft(); } }}
      title={tx("New task")}
      description={draft?.conversation_id ? tx("Filled in from your conversation with the assistant. Everything can be changed.") : undefined}
      className="w-[min(96vw,720px)]"
      footer={
        <>
          <Button variant="ghost" className="mr-auto" disabled={busy} onClick={() => submit("draft")}>{tx("Save as draft")}</Button>
          <Button variant={canRun ? "default" : "primary"} disabled={busy} onClick={() => submit("create")}>{tx("Create, run later")}</Button>
          <Tip content={uploads.busy ? tx("Wait for the upload") : canRun ? undefined : tx("No machine can run tasks now. The box above says what to do.")}><Button variant={canRun ? "primary" : "default"} aria-disabled={!canRun || busy} onClick={() => canRun && !busy && submit("run")}>{tx("Create and run")}</Button></Tip>
        </>
      }
    >
      <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); submit("create"); }}>
        <DropZone className="space-y-3" onFiles={uploads.add}>
          <Field label={tx("What should be done")} help={tx("The agent gets this text as its request. Say what to do and what the result should be.")}>{(p) => <Textarea {...p} autoFocus className="max-h-80 min-h-32 text-md" value={f.description} onChange={(e) => set({ description: e.target.value })}
            placeholder={tx("For example: let a person download the order list as a CSV file, with tests.")}
            onPaste={(e) => { const files = [...e.clipboardData.files]; if (files.length && !e.clipboardData.getData("text/plain")) { e.preventDefault(); uploads.add(files); } }} />}</Field>
          <Field label={tx("Title")} help={fields.title.trim() ? undefined : tx("Empty: the first line of the text above")} error={errors.title}>{(p) => <Input {...p} value={fields.title} onChange={(e) => set({ title: e.target.value })} placeholder={titleOf(fields.description)} />}</Field>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tx("Workspace")}>{(p) => <Select {...p} value={wsId} onChange={(v) => { set({ workspace_id: v ?? "", repository_id: "", project_id: "" }); follow(undefined); }} options={workspaces.map((w) => ({ value: w.id, label: w.name }))} />}</Field>
            <Field label={tx("Project")} error={server.project_id}>{(p) => <Select {...p} clearable placeholder={projects.length ? tx("Choose a project") : tx("No project yet")} value={f.project_id || undefined} onChange={(v) => { set({ project_id: v ?? "" }); follow(projects.find((x) => x.id === v)); }} options={projects.map((x) => ({ value: x.id, label: x.name, hint: x.description || undefined }))} />}</Field>
          </div>
          <div className="space-y-1.5">
            <div className="flex flex-wrap items-center gap-1.5"><span className="mr-auto text-sm font-medium text-ink-2">{tx("Files")}</span><FilePicker workspaceId={wsId || undefined} chosen={uploads.ids} label={tx("Choose files")} onToggle={(a) => { const u = uploads.list.find((x) => x.attachment?.id === a.id); if (u) uploads.remove(u.key); else uploads.attach(a); }} /><UploadButton uploads={uploads} size="sm" /></div>
            <UploadList uploads={uploads} />
            {!uploads.list.length && <p className="text-xs text-ink-3">{tx("Paste a picture, drop files here, or upload them. The agent gets them with the request.")}</p>}
            {more.length > 0 && <div><p className="mb-1 text-xs text-ink-3">{tx("Also in the conversation. Click to take it along:")}</p><ul className="flex flex-wrap gap-1.5">{more.map((a) => <li key={a.id}><Button size="sm" aria-label={tx("Take {0} along", a.name)} onClick={() => uploads.attach(a)}><Plus /><span className="min-w-0 [overflow-wrap:anywhere]">{a.name}</span></Button></li>)}</ul></div>}
            {fileError && <p role="alert" className="text-xs text-err">{fileError}</p>}
          </div>
        </DropZone>
        <TeamChoice value={workflow?.id ?? (team || "auto")} onChange={(v) => { setWay(v); set({ stage_models: {} }); }} lead={lead}
          more={(factory?.workflows ?? []).map((w) => ({ value: w.id, name: tr(w.name), hint: w.stages.map((s) => tr(s.name)).join(" → ") }))} />
        {crew && <CrewPreview exec={f.exec} onChange={(p) => setExec({ ...f.exec, ...p })} target={target} project={own} />}
        {workflow && <div className="space-y-1.5"><p className="text-sm text-ink-3">{tr(workflow.description)}</p><StageList stages={workflow.stages} roles={factory?.roles ?? []} models={target?.models ?? []} chosen={f.stage_models} onChoose={(key, model) => set({ stage_models: { ...f.stage_models, [key]: model } })} /></div>}
        <div className="rounded-lg border">
          <button type="button" aria-expanded={options} aria-controls="task-options" onClick={() => setOptions(!options)} className="flex w-full items-center gap-1.5 px-3 py-2 text-left font-medium hover:bg-hover"><ChevronRight className={cn("size-3.5 transition-transform", options && "rotate-90")} aria-hidden />{tx("More options")}</button>
          <WhatHappens className="px-3 pb-2.5" exec={f.exec} target={target} staged={!!workflow} project={project} uploads={uploads} />
          {/* Kept in the page while folded, so nothing that was typed is lost. */}
          <div id="task-options" hidden={!options} className="space-y-3 border-t p-3">
            <ExecFields staged={!!workflow} crew={crew && !!target} workspaceId={wsId || undefined} projectId={f.project_id || undefined} value={f.exec} onChange={setExec} errors={errors} targets={targets} repositories={repositories ?? []} repositoryId={f.repository_id} defaultMode={workspace?.settings.default_permission_mode} />
          <Field label={tx("Repository")} help={tx("The project folder that the task is about.")}>{(p) => <Select {...p} clearable placeholder={tx("None")} value={f.repository_id || undefined} onChange={(v) => set({ repository_id: v ?? "" })} options={repos.map((r) => ({ value: r.id, label: r.name }))} />}</Field>
          <div>
            <p className="mb-1 text-sm font-medium text-ink-2">{tx("Acceptance criteria")}</p>
            <ul className="space-y-1">
              {f.criteria.map((c, i) => (
                <li key={i} className="flex gap-1">
                  <Input aria-label={tx("Criterion {0}", i + 1)} autoFocus={c === ""} value={c} onChange={(e) => set({ criteria: f.criteria.map((x, j) => (j === i ? e.target.value : x)) })}
                    onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); if (c.trim()) set({ criteria: [...f.criteria.slice(0, i + 1), "", ...f.criteria.slice(i + 1)] }); } }} />
                  <Button variant="ghost" size="icon" aria-label={tx("Remove criterion {0}", i + 1)} onClick={() => set({ criteria: f.criteria.filter((_, j) => j !== i) })}><X /></Button>
                </li>
              ))}
            </ul>
            <Button variant="ghost" size="sm" className="mt-1" onClick={() => set({ criteria: [...f.criteria, ""] })}><Plus />{tx("Add criterion")}</Button>
          </div>
          <Field label={tx("Priority")}>{(p) => <Select {...p} value={f.priority} onChange={(v) => set({ priority: v ?? "1" })} options={PRIORITIES.map((label, i) => ({ value: String(i), label }))} />}</Field>
          <Field label={tx("Tags")} help={tx("Separate with commas")}>{(p) => <Input {...p} value={f.tags} onChange={(e) => set({ tags: e.target.value })} />}</Field>
          <Field label={tx("Parent task")}>{(p) => <TaskField {...p} placeholder={tx("None")} workspace={wsId || undefined} value={f.parent_task_id} onChange={(parent_task_id) => set({ parent_task_id })} />}</Field>
          <div>
            <p className="mb-1 text-sm font-medium text-ink-2">{tx("Depends on")}</p>
            <ul className="mb-1 space-y-1">
              {f.depends_on.map((id) => <li key={id} className="flex h-7 items-center gap-1 rounded-md border px-2"><TaskName id={id} /><Button variant="ghost" size="iconSm" className="ml-auto" aria-label={tx("Remove dependency")} onClick={() => set({ depends_on: f.depends_on.filter((x) => x !== id) })}><X /></Button></li>)}
            </ul>
            <TaskPicker workspace={wsId || undefined} exclude={f.depends_on} onPick={(id) => set({ depends_on: [...f.depends_on, id] })} trigger={<Button variant="ghost" size="sm"><Plus />{tx("Add dependency")}</Button>} />
          </div>
          </div>
        </div>
        <button type="submit" hidden />
      </form>
      <ConfirmDialog open={discard} onOpenChange={setDiscard} title={tx("Discard this task?")} confirmLabel={tx("Discard")} danger onConfirm={closeTaskDraft}>{tx("What you typed is not saved.")}</ConfirmDialog>
    </Dialog>
  );
}
