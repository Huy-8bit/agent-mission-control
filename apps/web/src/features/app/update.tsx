import { Hammer, LoaderCircle, Rocket, Sparkles } from "lucide-react";
import { useState } from "react";
import { useNavigate } from "react-router";
import type { AppInfo, TaskDetail } from "@/api/types";
import { useAppInfo, useImproveApp, useIsAdmin, useUpdateApp } from "@/api/queries";
import { Banner, Disclosure, Section } from "@/components/layout";
import { StatusIcon } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/input";
import { ConfirmButton } from "@/components/ui/overlay";
import { tr, tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";

const STEPS: Record<string, string> = {
  start: tx("Starting"), check: tx("Checking that nothing runs"), backup: tx("Backing up the data"), build: tx("Building the new version"),
  try: tx("Trying it on a copy of the data"), replace: tx("Replacing the running version"), collector: tx("Replacing the collector"),
};

function InstallButton({ task, busy }: { task?: string; busy: boolean }) {
  const update = useUpdateApp();
  return (
    <ConfirmButton variant="primary" size="sm" disabled={busy || update.isPending} title={tx("Install the new version?")} confirmLabel={tx("Install now")}
      body={tx("The data is backed up, and the new version is tried on a copy first. Only if that works is the running one replaced. The app is away for about a minute, and the old version comes back if the new one does not start.")}
      onConfirm={() => update.mutate(task)}><Rocket />{tx("Install the new version")}</ConfirmButton>
  );
}

function Progress({ update }: { update: NonNullable<AppInfo["update"]> }) {
  if (update.state === "running") return <p role="status" className="flex items-center gap-2"><LoaderCircle className="size-4 animate-spin text-ink-3" aria-hidden />{STEPS[update.step] ?? update.step} …</p>;
  const ok = update.state === "done";
  return (
    <div className="space-y-1">
      <p className="flex items-center gap-2"><StatusIcon status={ok ? "COMPLETED" : "FAILED"} />{ok ? tx("The last update went well") : tx("The last update failed")}<span className="text-sm text-ink-3"><RelTime at={update.ended_at} /></span></p>
      {!ok && update.error && <Disclosure summary={tx("Why")}><pre className="mono max-h-60 overflow-auto rounded-md border bg-bg p-2 text-xs whitespace-pre-wrap">{tr(update.error)}</pre></Disclosure>}
    </div>
  );
}

/** Lets Mission Control be changed by its own agents. */
export function AppUpdate() {
  const app = useAppInfo().data;
  const admin = useIsAdmin();
  const improve = useImproveApp();
  const navigate = useNavigate();
  const to = useTo();
  const [text, setText] = useState("");
  if (!app || !admin) return null;
  const running = app.update?.state === "running";
  return (
    <Section title={<span className="flex items-center gap-1.5"><Hammer className="size-4 text-ink-3" aria-hidden />{tx("Change Mission Control itself")}</span>}>
      {!app.directory ? <p className="text-ink-2">{tx("The source of Mission Control is not on a connected machine, or the collector there is an old version.")}</p> : (
        <div className="space-y-3">
          <p className="text-ink-2">{tx("Write what should be different. An agent changes the source. You look at the result and install it with one click.")}</p>
          <form className="space-y-2" onSubmit={(e) => { e.preventDefault(); if (text.trim()) improve.mutate(text, { onSuccess: (t) => void navigate(to(`/tasks/${t.id}`)) }); }}>
            <Textarea aria-label={tx("What should change")} rows={3} value={text} onChange={(e) => setText(e.target.value)} placeholder={tx("For example: add a button that copies the result of a task")} />
            <Button type="submit" variant="primary" disabled={!text.trim() || improve.isPending || running || !app.connected}><Sparkles />{tx("Start the task")}</Button>
          </form>
          <div className="flex flex-wrap items-center gap-3 border-t pt-3">
            <div className="min-w-0 flex-1">{app.update ? <Progress update={app.update} /> : <p className="text-sm text-ink-3">{tx("Nothing was installed this way yet.")}</p>}</div>
            <InstallButton busy={running || !app.connected} />
          </div>
        </div>
      )}
    </Section>
  );
}

/** On a finished task that changed the source of this app. */
export function UpdateBanner({ task }: { task: TaskDetail }) {
  const app = useAppInfo().data;
  const admin = useIsAdmin();
  const here = !!app?.directory && task.exec_config?.cwd === app.directory && !task.exec_config?.use_worktree && task.executions.length > 0;
  if (!here || !admin || task.active_execution_id || !["WAITING_FOR_USER", "COMPLETED"].includes(task.status)) return null;
  const running = app.update?.state === "running";
  return <Banner icon={<Hammer />} action={<InstallButton task={task.id} busy={running || !app.connected} />}>{running ? `${STEPS[app.update?.step ?? ""] ?? ""} …` : tx("This task changed Mission Control itself. The running app is still the old version.")}</Banner>;
}
