import { Check, CircleCheck, ExternalLink, Hand, Undo2 } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router";
import type { StageTask, TaskDetail } from "@/api/types";
import { useFactory, useIsAdmin, useSendBack, useSetTaskStatus, useTask } from "@/api/queries";
import { RichText } from "@/components/markdown";
import { Empty, Gate } from "@/components/states";
import { Status, StatusIcon } from "@/components/status";
import { Button } from "@/components/ui/button";
import { Segmented, Select } from "@/components/ui/controls";
import { Field, Textarea } from "@/components/ui/input";
import { Dialog, Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { useStored } from "@/lib/hooks";
import { tr, tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { statusMeta, TONE_SOFT } from "@/lib/status";
import { modelName } from "../factory/models";
import { AssignmentsPanel } from "../panels/assignments";
import { StepsPanel } from "../panels/steps";
import { TeamPanel } from "../team/team-panel";
import { RunButton, StopButton } from "./actions";
import { stageLog } from "./permission-log";
import { phaseOf } from "./phase";
import { stageColumns, stagesBefore } from "./place";
import { RetryBanner, stoppedRun } from "./retry";

/** Says that the reviewed result is good. For a stage this opens the way to the next one. */
export function ApproveButton({ task, label }: { task: TaskDetail; label?: string }) {
  const set = useSetTaskStatus();
  const admin = useIsAdmin();
  if (!admin || task.status !== "WAITING_FOR_USER" || task.active_execution_id || !task.allowed_transitions.includes("COMPLETED")) return null;
  return <Button variant="primary" disabled={set.isPending} onClick={() => set.mutate({ id: task.id, status: "COMPLETED" })}><CircleCheck />{label ?? tx("Approve the result")}</Button>;
}

type View = "order" | "result" | "steps" | "assignments" | "team";

/** The stages of a task, those that work at the same time below each other, and one of them in full. */
export function StagesPanel({ t, chosen, asks, onChoose, onAgent }: { t: TaskDetail; /** The questions of the agent are not in view elsewhere. */ asks: boolean; chosen: StageTask | undefined; onChoose: (id: string) => void; onAgent: (id: string) => void }) {
  const roles = useFactory().data?.roles;
  if (!chosen) return <Empty title={tx("This task has no stages")} />;
  return (
    <div className="flex h-full min-h-0 flex-col">
      <ol aria-label={tx("Stages")} className="flex shrink-0 items-stretch overflow-x-auto border-b bg-surface px-4 py-2">
        {stageColumns(t.stages).map((column, i) => (
          <li key={column[0]?.id} className="flex min-w-44 flex-1 items-center">
            {i > 0 && <span className={cn("mx-1 h-0.5 w-5 shrink-0 rounded-full", column.every((s) => s.status === "BLOCKED" || s.status === "READY") ? "bg-line-strong" : "bg-ok")} aria-hidden />}
            <ul aria-label={column.length > 1 ? tx("At the same time") : undefined} className="min-w-0 flex-1 space-y-1">
              {column.map((s) => (
                <li key={s.id}>
                  <button type="button" aria-current={s.id === chosen.id ? "step" : undefined} onClick={() => onChoose(s.id)} className={cn("flex w-full items-start gap-2 rounded-lg border px-2.5 py-1.5 text-left hover:bg-hover", s.id === chosen.id && "border-ink bg-selected")}>
                    <span className={cn("tnum flex size-6 shrink-0 items-center justify-center rounded-full text-xs font-semibold", TONE_SOFT[statusMeta(s.status).tone])} aria-hidden>{s.status === "COMPLETED" ? <Check className="size-3.5" /> : s.stage?.index}</span>
                    <span className="min-w-0 flex-1">
                      <span className="flex items-center gap-1.5 font-medium"><span className="min-w-0 [overflow-wrap:anywhere]">{tr(s.stage?.name)}</span>{s.stage?.gate && <Tip content={tx("You approve the result of this stage")}><Hand className="ml-auto size-3.5 shrink-0 text-ink-3" aria-label={tx("You approve the result of this stage")} /></Tip>}</span>
                      <span className="flex items-center gap-1 text-xs text-ink-2"><StatusIcon status={s.status} className="size-3" /><span className="min-w-0">{statusMeta(s.status).label}</span></span>
                      <span className="block text-xs [overflow-wrap:anywhere] text-ink-3">{tr(roles?.find((r) => r.key === s.stage?.role)?.name ?? s.stage?.role)}{s.stage?.model && ` · ${modelName(s.stage.model)}`}</span>
                    </span>
                  </button>
                </li>
              ))}
            </ul>
          </li>
        ))}
      </ol>
      <div className="min-h-0 flex-1"><Stage key={chosen.id} s={chosen} whole={t} asks={asks} onAgent={onAgent} earlier={stagesBefore(chosen, t.stages)} last={!t.stages.some((x) => stagesBefore(x, t.stages).includes(chosen))} /></div>
    </div>
  );
}

function Stage({ s, whole, asks, earlier, last, onAgent }: { s: StageTask; whole: TaskDetail; asks: boolean; earlier: StageTask[]; last: boolean; onAgent: (id: string) => void }) {
  const q = useTask(s.id);
  const to = useTo();
  const admin = useIsAdmin();
  const [view, setView] = useStored<View | null>("amc.stages.view", null); // null: what the stage has to show
  const [agent, setAgent] = useState<string>();
  const [back, setBack] = useState(false);
  return (
    <Gate q={q}>
      {(t) => {
        const started = t.executions.length > 0 && t.sessions.length > 0;
        const shown = view ?? (t.status === "WAITING_FOR_USER" && t.result ? "result" : started ? "steps" : "order");
        const active = t.executions.find((x) => x.id === t.active_execution_id);
        const scope = { task_id: t.id };
        return (
          <div className="flex h-full min-h-0 flex-col">
            <div className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1.5 border-b px-4 py-1.5">
              <Status status={t.status} basis={t.status_basis} reason={t.status_reason} />
              {t.status_reason && <span className="min-w-0 text-sm [overflow-wrap:anywhere] text-ink-2">{tr(t.status_reason)}</span>}
              <span className="ml-auto flex min-w-0 flex-wrap items-center gap-2">
                <span className="max-w-full overflow-x-auto"><Segmented<View> label={tx("Show")} value={shown} onChange={(v) => { setView(v); setAgent(undefined); }} options={[{ value: "order", label: tx("What it should do") }, { value: "steps", label: tx("Steps") }, { value: "assignments", label: tx("Assignments") }, { value: "team", label: tx("Team") }, { value: "result", label: tx("Result") }]} /></span>
                {active && <StopButton execution={active} />}
                {t.status !== "BLOCKED" && !active && t.status !== "WAITING_FOR_USER" && t.status !== "COMPLETED" && !stoppedRun(t) && <RunButton task={t} label={tx("Run this stage")} />}
                {admin && t.status === "WAITING_FOR_USER" && !active && earlier.length > 0 && <Button onClick={() => setBack(true)}><Undo2 />{tx("Send back")}</Button>}
                <ApproveButton task={t} label={last ? undefined : tx("Approve, next stage")} />
                <Button asChild variant="ghost" size="icon"><Link to={to(`/tasks/${t.id}`)} aria-label={tx("Open this stage as a page")}><ExternalLink /></Link></Button>
              </span>
            </div>
            <RetryBanner task={t} />
            <div className="min-h-0 flex-1">
              {shown === "steps" ? <StepsPanel scope={scope} phase={phaseOf(t)} agent={agent} onAgent={setAgent} asks={asks} permissions={stageLog(whole, t)} />
                : shown === "assignments" ? <AssignmentsPanel scope={scope} plan={t.plan} steps={t.children} onSteps={(a) => { setAgent(a); setView("steps"); }} />
                : shown === "team" ? <div className="h-full overflow-y-auto px-5 py-4"><div className="max-w-400"><TeamPanel t={t} onAgent={onAgent} /></div></div>
                : <div className="h-full overflow-y-auto px-5 py-4"><div className="max-w-280 [--md-width:104ch]">
                    {shown === "order" ? <RichText text={s.instructions || tx("No extra instructions. The role says how to work.")} />
                      : t.result ? <RichText text={t.result} /> : <Empty icon={Check} title={tx("No result yet")}>{tx("The last message of this stage appears here. The next stage gets it too.")}</Empty>}
                  </div></div>}
            </div>
            {back && <SendBackDialog from={t} stages={earlier} onClose={() => setBack(false)} />}
          </div>
        );
      }}
    </Gate>
  );
}

function SendBackDialog({ from, stages, onClose }: { from: TaskDetail; stages: StageTask[]; onClose: () => void }) {
  const send = useSendBack();
  // The stage that changes things is normally the one before the checks.
  const [target, setTarget] = useState([...stages].reverse().find((s) => !s.stage?.verdict)?.id ?? stages.at(-1)?.id ?? "");
  const [text, setText] = useState("");
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()} title={tx("Send back to an earlier stage")} description={tx("That agent gets the result of “{0}” in its own conversation. The stages after it run again.", tr(from.stage?.name))}
      footer={<><Button onClick={onClose}>{tx("Cancel")}</Button><Button variant="primary" disabled={!target || send.isPending} onClick={() => send.mutate({ id: from.id, to_task_id: target, text: text.trim() }, { onSuccess: onClose })}>{tx("Send back")}</Button></>}>
      <div className="space-y-3">
        <Field label={tx("To stage")}>{(p) => <Select {...p} value={target} onChange={(v) => setTarget(v ?? "")} options={stages.map((s) => ({ value: s.id, label: `${s.stage?.index ?? ""}. ${tr(s.stage?.name) ?? ""}` }))} />}</Field>
        <Field label={tx("What should change")} help={tx("Optional. The result of this stage is sent along.")}>{(p) => <Textarea {...p} autoFocus className="min-h-24" value={text} onChange={(e) => setText(e.target.value)} />}</Field>
      </div>
    </Dialog>
  );
}
