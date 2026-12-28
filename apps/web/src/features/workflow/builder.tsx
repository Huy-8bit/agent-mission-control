import { ArrowLeft, ChevronRight, Copy, List, Lock, Plus, TriangleAlert, Undo2, Waypoints, X } from "lucide-react";
import { useMemo, useRef, useState } from "react";
import { useBlocker } from "react-router";
import type { AgentRole, Workflow, WorkflowInput } from "@/api/types";
import { errorText, useDeleteWorkflow, useExecutionTargets, useSaveWorkflow } from "@/api/queries";
import { ApiError } from "@/api/client";
import { Banner, Page, PageHeader } from "@/components/layout";
import { Button } from "@/components/ui/button";
import { Segmented } from "@/components/ui/controls";
import { Field, Input, Textarea } from "@/components/ui/input";
import { ConfirmButton, ConfirmDialog, Drawer } from "@/components/ui/overlay";
import { Panel, PanelGroup, ResizeHandle } from "@/components/ui/resizable";
import { allModels } from "@/features/factory/models";
import { useWide } from "@/features/monitor/use-wide";
import { cn } from "@/lib/cn";
import { useFilters } from "@/lib/hooks";
import { tr, tx } from "@/lib/i18n";
import { WorkflowCanvas } from "./canvas";
import { addStage, hasProblems, MAX_STAGES, ordered, problemsOf, serverProblem, toDrafts, toStages, type Draft, type Problems } from "./model";
import { StageForm } from "./stage-form";

type Props = { id: string; from: WorkflowInput; old?: Workflow; roles: AgentRole[]; workflows: Workflow[]; admin: boolean; onClone: () => void; onClose: () => void };

/** One workflow, as a graph or as a list. Both change the same draft, and nothing is kept until it is saved. */
export function WorkflowBuilder({ id, from, old, roles, workflows, admin, onClone, onClose }: Props) {
  const { get, set } = useFilters();
  const list = get("as") === "list";
  const [x, setX] = useState(() => ({ name: from.name, description: from.description, stages: toDrafts(from.stages) }));
  const [start] = useState(() => JSON.stringify(x));
  const [selected, setSelected] = useState<string>();
  const [tried, setTried] = useState(false);
  const sent = useRef<Draft[]>([]);
  const left = useRef(false);
  const save = useSaveWorkflow();
  const drop = useDeleteWorkflow();
  const targets = useExecutionTargets(admin).data;
  const models = useMemo(() => allModels(targets), [targets]);
  const efforts = useMemo(() => [...new Set((targets ?? []).flatMap((t) => t.efforts))], [targets]);
  const [box, wide] = useWide(860);

  const locked = !admin || !!old?.builtin;
  const dirty = !locked && JSON.stringify(x) !== start;
  const blocker = useBlocker(({ currentLocation: a, nextLocation: b }) => dirty && !left.current && a.pathname !== b.pathname);
  const [leave, setLeave] = useState(false);
  const close = () => { if (dirty) setLeave(true); else onClose(); };

  const mine = useMemo(() => problemsOf(x, roles, workflows.filter((w) => w.id !== id).map((w) => w.name)), [x, roles, workflows, id]);
  const shown = useMemo<Problems>(() => {
    // What is unfinished is not called a mistake before the person tries to save. A missing agent or a circle is.
    const p: Problems = tried || locked ? { ...mine, stages: { ...mine.stages } } : { general: mine.general, stages: Object.fromEntries(Object.entries(mine.stages).filter(([uid]) => !roles.some((r) => r.key === x.stages.find((s) => s.uid === uid)?.role))) };
    if (save.error) {
      const f = save.error instanceof ApiError ? save.error.fields : {};
      const at = f.stages ? serverProblem(f.stages, sent.current) : null;
      if (at?.uid && x.stages.some((s) => s.uid === at.uid)) p.stages[at.uid] = [...(p.stages[at.uid] ?? []), tr(at.message)];
      else if (f.name) p.name = f.name;
      else p.general = [...p.general, at ? at.message : errorText(save.error)];
    }
    return p;
  }, [mine, tried, locked, roles, save.error, x.stages]);

  const change = (p: Partial<typeof x>) => { setX((v) => ({ ...v, ...p })); if (save.error) save.reset(); };
  const onStages = locked ? undefined : (stages: Draft[]) => change({ stages });
  const stages = ordered(x.stages) ?? x.stages;
  const stage = x.stages.find((s) => s.uid === selected);
  const add = () => {
    const r = addStage(x.stages, stage?.uid ?? stages.at(-1)?.uid, roles.find((r) => r.key === "implementer")?.key ?? roles[0]?.key ?? "");
    change({ stages: r.stages });
    setSelected(r.uid);
  };
  const submit = () => {
    setTried(true);
    const out = toStages(x.stages);
    if (hasProblems(mine) || !out) {
      const first = Object.keys(mine.stages)[0];
      setSelected(mine.name ?? mine.description ? undefined : first);
      return;
    }
    sent.current = stages;
    save.mutate({ id, body: { name: x.name.trim(), description: x.description, stages: out } }, { onSuccess: () => { left.current = true; onClose(); } });
  };
  const form = (s: Draft) => <StageForm key={s.uid} s={s} stages={x.stages} roles={roles} models={models} efforts={efforts} problems={shown.stages[s.uid]} onChange={onStages} />;
  const about = (
    <div className="space-y-3">
      <Field label={tx("Name")} required error={shown.name}>{(p) => <Input {...p} disabled={locked} autoFocus={!old} value={locked ? tr(x.name) : x.name} onChange={(e) => change({ name: e.target.value })} />}</Field>
      <Field label={tx("Description")} error={shown.description}>{(p) => <Textarea {...p} disabled={locked} value={locked ? tr(x.description) : x.description} onChange={(e) => change({ description: e.target.value })} />}</Field>
      <Rules />
    </div>
  );
  const title = tr(x.name) || tx("New workflow");
  return (
    <Page>
      <PageHeader docTitle={title}
        title={<><Button variant="ghost" size="iconSm" aria-label={tx("Back to the workflows")} onClick={close}><ArrowLeft /></Button><span className="min-w-0 [overflow-wrap:anywhere]">{title}</span></>}
        meta={locked ? <span className="flex items-center gap-1"><Lock className="size-3" />{tx("read only")}</span> : dirty && <span>{tx("not saved")}</span>}
        actions={<>
          {!locked && <Button disabled={x.stages.length >= MAX_STAGES} onClick={add}><Plus />{tx("Add stage")}</Button>}
          {!locked && old && <ConfirmButton danger variant="ghost" title={tx("Delete this workflow?")} body={tx("Tasks that use it keep their stages.")} confirmLabel={tx("Delete")} onConfirm={() => drop.mutate(id, { onSuccess: () => { left.current = true; onClose(); } })}>{tx("Delete")}</ConfirmButton>}
          {admin && old && <Button variant={locked ? "primary" : "default"} onClick={onClone}><Copy />{locked ? tx("Clone to change") : tx("Clone")}</Button>}
          {!locked && <Button variant="primary" disabled={save.isPending} onClick={submit}>{tx("Save")}</Button>}
        </>}>
        <Segmented label={tx("Show as")} value={list ? "list" : "graph"} onChange={(v) => set({ as: v === "list" ? "list" : undefined })} options={[{ value: "graph", label: <><Waypoints />{tx("Graph")}</> }, { value: "list", label: <><List />{tx("List")}</> }]} />
      </PageHeader>
      {old?.builtin && <Banner icon={<Lock />}>{tx("This workflow comes with Mission Control and stays as it is. Clone it to make your own.")}</Banner>}
      {shown.general.length > 0 && <div role="alert" className="flex items-start gap-2 border-b bg-err/8 px-4 py-1.5 text-sm text-err"><TriangleAlert className="mt-0.5 size-3.5 shrink-0" /><span>{shown.general.join(" ")}</span></div>}
      <div ref={box} className="min-h-0 flex-1">
        {list ? (
          <div className="@container h-full overflow-y-auto p-4">
            <div className="grid items-start gap-5 @min-[1200px]:grid-cols-[minmax(0,28rem)_minmax(0,1fr)]">
              <div>{about}</div>
              <div className="min-w-0 space-y-3">
              <ol aria-label={tx("Stages")} className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,560px),1fr))] items-start gap-2">
                {stages.map((s, i) => <StageItem key={s.uid} n={i + 1} s={s} stages={x.stages} roles={roles} bad={!!shown.stages[s.uid]} open={selected === s.uid} onToggle={() => setSelected(selected === s.uid ? undefined : s.uid)}>{form(s)}</StageItem>)}
              </ol>
              {!locked && <Button disabled={x.stages.length >= MAX_STAGES} onClick={add}><Plus />{tx("Add stage")}</Button>}
              </div>
            </div>
          </div>
        ) : (
          <PanelGroup direction="horizontal" autoSaveId="amc.workflow">
            <Panel id="canvas" order={1} minSize={35} className="min-w-0"><WorkflowCanvas stages={x.stages} roles={roles} models={models} problems={shown} selected={selected} onSelect={setSelected} onChange={onStages} /></Panel>
            {wide && <ResizeHandle />}
            {wide && (
              <Panel id="stage" order={2} defaultSize={32} minSize={24} maxSize={55} className="min-w-0">
                <aside aria-label={stage ? tx("Stage") : tx("Workflow")} className="@container h-full overflow-y-auto bg-surface p-3">
                  <h2 className="mb-3 flex items-center gap-2 font-semibold"><span className="min-w-0 flex-1 [overflow-wrap:anywhere]">{stage ? tr(stage.name) || tx("New stage") : tx("About this workflow")}</span>{stage && <Button variant="ghost" size="iconSm" aria-label={tx("Close the stage")} onClick={() => setSelected(undefined)}><X /></Button>}</h2>
                  {stage ? form(stage) : about}
                </aside>
              </Panel>
            )}
          </PanelGroup>
        )}
      </div>
      {!wide && !list && <Drawer open={!!stage} onClose={() => setSelected(undefined)} title={stage && (tr(stage.name) || tx("New stage"))}>{stage && <div className="@container p-3">{form(stage)}</div>}</Drawer>}
      {!wide && !list && <div className="max-h-[45%] shrink-0 overflow-y-auto border-t bg-surface p-3">{about}</div>}
      <ConfirmDialog open={leave || blocker.state === "blocked"} danger title={tx("Leave without saving?")} confirmLabel={tx("Leave")}
        onOpenChange={(v) => { if (!v) { setLeave(false); if (blocker.state === "blocked") blocker.reset(); } }}
        onConfirm={() => { left.current = true; if (blocker.state === "blocked") blocker.proceed(); else onClose(); }}>{tx("Your changes to this workflow are lost.")}</ConfirmDialog>
    </Page>
  );
}

function StageItem({ n, s, stages, roles, bad, open, onToggle, children }: { n: number; s: Draft; stages: Draft[]; roles: readonly AgentRole[]; bad: boolean; open: boolean; onToggle: () => void; children: React.ReactNode }) {
  const name = (uid: string) => { const o = stages.find((x) => x.uid === uid); return tr(o?.name) || o?.key || uid; };
  return (
    <li aria-label={tx("Stage {0}", n)} className={cn("@container rounded-lg border bg-surface", bad && "border-err")}>
      <button type="button" aria-expanded={open} onClick={onToggle} className="flex w-full items-start gap-2 px-3 py-2 text-left hover:bg-hover">
        <ChevronRight className={cn("mt-0.5 size-3.5 shrink-0 text-ink-3 transition-transform", open && "rotate-90")} aria-hidden />
        <span className="min-w-0 flex-1">
          <span className="font-semibold"><span className="tnum text-ink-3">{n}. </span>{tr(s.name) || tx("No name yet")}</span> <span className="text-sm text-ink-2">{tr(roles.find((r) => r.key === s.role)?.name) ?? s.role}</span>
          <span className="block text-sm text-ink-3">{s.after.length ? tx("waits for {0}", s.after.map(name).join(", ")) : tx("starts at once")}{s.gate && ` · ${tx("You approve")}`}{s.verdict && ` · ${tx("Needs a PASS")}`}</span>
        </span>
        {bad && <TriangleAlert className="mt-0.5 size-3.5 shrink-0 text-err" aria-label={tx("Needs a correction")} />}
      </button>
      {open && <div className="border-t p-3">{children}</div>}
    </li>
  );
}

/** What the lines mean, and what a workflow cannot do. */
function Rules() {
  return (
    <ul className="space-y-1.5 border-t pt-3 text-sm text-ink-3 [&_svg]:mt-0.5 [&_svg]:size-3.5 [&_svg]:shrink-0 [&>li]:flex [&>li]:gap-2">
      <li><Waypoints aria-hidden /><span>{tx("A stage starts when all stages before it on its lines are done. Stages that do not wait for each other work at the same time.")}</span></li>
      <li><Undo2 aria-hidden /><span>{tx("There is no line back. On the task you can send a result back to an earlier stage yourself; the stages after it then run again.")}</span></li>
      <li><Lock aria-hidden /><span>{tx("Tasks that exist already keep their stages.")}</span></li>
    </ul>
  );
}
