import { ChevronDown, CircleStop, Play, RotateCw } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import type { Execution, Task, TaskDetail, TaskStatus } from "@/api/types";
import { useCancelExecution, useExecutionTargets, useIsAdmin, usePatchTask, useProjects, useRepositories, useRunTask, useSetTaskStatus, useWorkspaces } from "@/api/queries";
import { StatusIcon } from "@/components/status";
import { Button } from "@/components/ui/button";
import { Field, Textarea } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuLabel, MenuTrigger } from "@/components/ui/menu";
import { ConfirmButton, Dialog, Tip } from "@/components/ui/overlay";
import { statusMeta } from "@/lib/status";
import { CrewPreview } from "../team/crew-view";
import { TeamChoice, useHasWorkers } from "../team/team-choice";
import { ExecFields } from "./exec-fields";
import { findTarget, fromExecConfig, toExecConfig, validateExec } from "./form";
import { tr, tx } from "@/lib/i18n";

export const NOT_STOPPED = tx("Changing the status does not stop the running agent. Use “Stop execution” for that.");
const ASK_REASON: TaskStatus[] = ["BLOCKED", "FAILED", "CANCELLED"];

/** Only the transitions that the server allows for this task. */
export function StatusMenu({ task, size = "md" }: { task: Task; size?: "sm" | "md" }) {
  const setStatus = useSetTaskStatus();
  const admin = useIsAdmin();
  const [ask, setAsk] = useState<TaskStatus | null>(null);
  const [reason, setReason] = useState("");
  if (!admin || !task.allowed_transitions.length) return null;
  const running = task.active_execution_id !== null;
  const apply = (status: TaskStatus) => setStatus.mutate({ id: task.id, status, reason: reason.trim() }, { onSuccess: () => { setAsk(null); setReason(""); toast.success(tx("Status set to {0}", statusMeta(status).exact), running ? { description: NOT_STOPPED } : undefined); } });
  return (
    <>
      <Menu>
        <MenuTrigger asChild><Button size={size} disabled={setStatus.isPending}>{tx("Set status")}<ChevronDown /></Button></MenuTrigger>
        <MenuContent align="end" className="max-w-72">
          {running && <MenuLabel className="whitespace-normal">{NOT_STOPPED}</MenuLabel>}
          {task.allowed_transitions.map((s) => <MenuItem key={s} onSelect={() => (ASK_REASON.includes(s) || running ? setAsk(s) : apply(s))}><StatusIcon status={s} />{statusMeta(s).exact}</MenuItem>)}
        </MenuContent>
      </Menu>
      <Dialog open={ask !== null} onOpenChange={(v) => !v && setAsk(null)} title={ask ? tx("Set status to {0}", statusMeta(ask).exact) : ""} description={running ? NOT_STOPPED : undefined}
        footer={<><Button onClick={() => setAsk(null)}>{tx("Cancel")}</Button><Button variant="primary" disabled={setStatus.isPending} onClick={() => ask && apply(ask)}>{tx("Set status")}</Button></>}>
        <Field label={tx("Reason")} help={tx("Optional. Shown next to the status.")}>{(p) => <Textarea {...p} value={reason} onChange={(e) => setReason(e.target.value)} />}</Field>
      </Dialog>
    </>
  );
}

export function StopButton({ execution, size }: { execution: Pick<Execution, "id" | "can_cancel" | "status" | "cancel_requested_at">; size?: "sm" | "md" }) {
  const cancel = useCancelExecution();
  const admin = useIsAdmin();
  if (!admin || !execution.can_cancel) return null;
  if (execution.cancel_requested_at) return <span className="text-sm text-ink-3">{tx("Stop requested")}</span>;
  const queued = execution.status === "QUEUED";
  return (
    <ConfirmButton danger variant="danger" size={size} disabled={cancel.isPending} confirmLabel={queued ? tx("Cancel attempt") : tx("Stop execution")} title={queued ? tx("Cancel this queued attempt?") : tx("Stop this execution?")}
      body={queued ? tx("It has not started, so nothing is interrupted.") : tx("The provider process ends. Work that the agent has not saved is lost; files it already changed stay as they are.")} onConfirm={() => cancel.mutate(execution.id)}>
      <CircleStop />{queued ? tx("Cancel attempt") : tx("Stop execution")}
    </ConfirmButton>
  );
}

/** Run or retry. Says why when the target cannot run the task. */
export function RunButton({ task, label: own }: { task: TaskDetail; label?: string }) {
  const run = useRunTask();
  const admin = useIsAdmin();
  const [configure, setConfigure] = useState(false);
  const targets = useExecutionTargets(admin);
  if (task.stages.some((s) => s.active_execution_id)) return null; // the stages run already
  if (!admin || task.active_execution_id || !(task.allowed_transitions.includes("QUEUED") || task.status === "QUEUED")) return null;
  const c = task.exec_config;
  const target = c ? targets.data?.find((t) => t.machine_id === c.machine_id && t.provider === c.provider) : undefined;
  const again = task.attempt_count > 0;
  const label = <>{again ? <RotateCw /> : <Play />}{own ?? (again ? tx("Run again") : tx("Run"))}</>;
  if (!c?.machine_id || !c.provider) return <><Button variant={own || task.status === "WAITING_FOR_USER" ? "default" : "primary"} size={own ? "sm" : "md"} onClick={() => setConfigure(true)}><Play />{tx("Set up and run")}</Button>{configure && <ExecConfigDialog task={task} run onClose={() => setConfigure(false)} />}</>;
  const reason = targets.data ? (!target ? tx("The machine or provider of this task is not connected.") : !target.available ? tr(target.reason) || tx("The target cannot run tasks now.") : task.blocked_by_count ? tx("Dependencies not completed yet: {0}", task.blocked_by_count) : null) : tx("Checking the target");
  const blocked = reason !== null && !(target?.available && task.blocked_by_count);
  return (
    <Tip content={reason}>
      <Button variant={own || task.status === "WAITING_FOR_USER" ? "default" : "primary"} size={own ? "sm" : "md"} aria-disabled={blocked || run.isPending} onClick={() => !blocked && !run.isPending && run.mutate(task.id)}>{label}</Button>
    </Tip>
  );
}

export function ExecConfigDialog({ task, run, onClose }: { task: TaskDetail; run?: boolean; onClose: () => void }) {
  const targets = useExecutionTargets().data ?? [];
  const repositories = useRepositories().data ?? [];
  const workspace = useWorkspaces().data?.find((w) => w.id === task.workspace_id);
  const [x, setX] = useState(() => fromExecConfig(task.exec_config));
  const [tried, setTried] = useState(false);
  const patch = usePatchTask();
  const start = useRunTask();
  const errors = tried ? validateExec(x, targets, !!run) : {};
  const target = findTarget(targets, x.target);
  const lead = useHasWorkers(target);
  const choice = x.team === "lead" && !lead ? "" : x.team;
  const project = useProjects().data?.find((p) => p.id === task.project_id);
  const plain = !task.workflow && !task.stage;
  // With a team and a place to run it, the models are chosen in the team view.
  const crew = plain && lead && choice !== "solo" && !!target;
  const save = async () => {
    setTried(true);
    if (Object.keys(validateExec(x, targets, !!run)).length) return;
    try {
      const next = toExecConfig({ ...x, team: choice });
      // Limits that the form does not show are of the provider too, and do not move to another one.
      const moved = !!next && next.provider !== task.exec_config?.provider;
      await patch.mutateAsync({ id: task.id, body: { exec_config: { ...task.exec_config, ...(moved && { allowed_tools: undefined, max_turns: undefined }), ...next } } });
      if (run) await start.mutateAsync(task.id);
      onClose();
    } catch {
      // The mutation has already shown the message; the dialog stays open with what was typed.
    }
  };
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()} title={run ? tx("Set up and run") : tx("Execution settings")} description={run ? tx("The settings are saved with the task.") : tx("Used by the next attempt. A running attempt keeps its own settings.")}
      className="w-[min(96vw,720px)]"
      footer={<><Button onClick={onClose}>{tx("Cancel")}</Button><Button variant="primary" disabled={patch.isPending || start.isPending} onClick={() => void save()}>{run ? tx("Save and run") : tx("Save")}</Button></>}>
      {plain && <div className="mb-3 space-y-3">
        <TeamChoice value={choice || "auto"} onChange={(v) => setX({ ...x, team: v === "lead" || v === "solo" ? v : "" })} lead={lead} />
        {lead && choice !== "solo" && <CrewPreview exec={x} onChange={(p) => setX({ ...x, ...p })} target={target} project={project} />}
      </div>}
      <ExecFields crew={crew} value={x} onChange={setX} errors={errors} targets={targets} repositories={repositories} repositoryId={task.repository_id ?? undefined} workspaceId={task.workspace_id} projectId={task.project_id ?? undefined} defaultMode={workspace?.settings.default_permission_mode} />
    </Dialog>
  );
}
