import { Check, LoaderCircle, ShieldQuestionMark, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import { useApprovalChange } from "@/api/approval-change";
import { ApiError } from "@/api/client";
import { usePlugins } from "@/api/plugins";
import { useExecutionTargets, useProjects, useTask, useWorkspaces } from "@/api/queries";
import type { Approval, ToolCall } from "@/api/types";
import { Disclosure, Json, TextBlock } from "@/components/layout";
import { Button } from "@/components/ui/button";
import { tr, tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { ApprovalActions, Countdown } from "../panels/approvals";
import { useStillOn } from "../plugins/scopes";
import { STATUS } from "../plugins/words";
import { PowerAsk, usePowerAsk } from "../power/ask";
import { effectText, LooserWarning } from "../tasks/permission";
import { modeName } from "../tasks/permission-log";
import { ChangeLoading, ChangeView } from "./change";

const TOOLS: Record<string, string> = {
  get_overview: tx("Look at what runs now"), get_setup: tx("Look at machines, projects and workflows"), list_tasks: tx("Look through the tasks"), get_task: tx("Read a task"),
  get_activity: tx("Read the latest steps"), list_sessions: tx("Look through the sessions"),
  create_task: tx("Create a task"), run_task: tx("Run a task"), send_message: tx("Write to the agent of a task"), stop_task: tx("Stop the agent of a task"),
  set_task_status: tx("Set the status of a task"), update_task: tx("Change a task"), set_project: tx("Create or change a project"), delete_project: tx("Delete a project"),
  create_workspace: tx("Create a workspace"), update_workspace: tx("Change a workspace"), send_page_picture: tx("Send a picture of a page to Telegram"),
  set_permission_mode: tx("Change the permission mode of a task"),
  list_knowledge: tx("Look at the knowledge"), read_knowledge: tx("Read a document of the knowledge"), add_knowledge: tx("Add a document to the knowledge"),
  list_plugins: tx("Look at the plugins"), set_plugin: tx("Switch a plugin on or off"),
  get_power: tx("Look at whether a computer can sleep or be shut down"), power_machine: tx("Sleep, restart or shut down a computer"),
  get_usage: tx("Look at the usage of the AI tools"), get_inbox: tx("Look at what waits for you"), list_files: tx("Look through the files"), search_knowledge: tx("Search the knowledge"),
  get_workflow: tx("Read a workflow"), get_role: tx("Read an agent role"), get_settings: tx("Read the settings"),
  create_workflow: tx("Create a workflow"), copy_workflow: tx("Copy a workflow"), update_workflow: tx("Change a workflow"), delete_workflow: tx("Delete a workflow"),
  create_role: tx("Create an agent role"), update_role: tx("Change an agent role"), delete_role: tx("Delete an agent role"), update_settings: tx("Change the settings"),
  archive_workspace: tx("Archive a workspace"), update_repository: tx("Change a repository"), rename_machine: tx("Rename a computer"),
  add_task_dependency: tx("Make a task wait for another"), remove_task_dependency: tx("Stop a task waiting for another"), send_back_stage: tx("Send a task back to an earlier stage"),
  merge_task: tx("Merge a task into another"), link_session: tx("Link a session to a task"), resume_session: tx("Continue a session"), remove_message: tx("Remove a waiting message"),
  link_file: tx("Attach a file"), unlink_file: tx("Detach a file"), delete_file: tx("Delete a file"), dismiss_inbox: tx("Put away entries of the inbox"),
  mark_notifications_read: tx("Mark notifications as read"), retry_event: tx("Try a rejected event again"), undo_knowledge_change: tx("Undo a change of the knowledge"),
};
const FIELDS: Record<string, string> = {
  about: tx("What it holds"), path: tx("Document"), title: tx("Title"), description: tx("Request"), text: tx("Message"), folder: tx("Folder"), root: tx("Folder"), workflow: tx("Workflow"), provider: tx("AI tool"), model: tx("Model"), effort: tx("Effort"),
  permission_mode: tx("Permission mode"), status: tx("Status"), reason: tx("Reason"), rules: tx("Rules"), name: tx("Name"), subagent_model: tx("One model for all workers"),
  acceptance_criteria: tx("Acceptance criteria"), tags: tx("Tags"), page: tx("Page"), caption: tx("Caption"),
};
const label = (tool: string) => TOOLS[tool.split("__").at(-1) ?? ""] ?? tool;

/** One line for each look at the app or change to it. */
export function Used({ c }: { c: ToolCall }) {
  const icon = c.status === "RUNNING" ? <LoaderCircle className="animate-spin motion-reduce:animate-none" /> : c.status === "FAILED" ? <TriangleAlert className="text-warn" /> : <Check />;
  return (
    <li className="text-xs text-ink-3">
      <span className="flex items-center gap-1.5 [&_svg]:size-3 [&_svg]:shrink-0">{icon}{label(c.name)}{c.status === "FAILED" && <span>· {tx("not done")}</span>}</span>
      {c.error && <p className="ml-4.5 [overflow-wrap:anywhere]">{tr(c.error)}</p>}
    </li>
  );
}

function TaskLink({ id }: { id: string }) {
  const to = useTo();
  return <Link to={to(`/tasks/${id}`)} className="text-accent hover:underline">{useTask(id).data?.title ?? id}</Link>;
}

/** The mode in words, and what a yes does to the agent that works. An ID that cannot be read is shown as it is. */
function NewMode({ taskId, mode }: { taskId: string | undefined; mode: string }) {
  const p = useTask(taskId).data?.permission;
  const m = p?.modes.find((x) => x.id === mode);
  if (!p || !m) return <span className="mono">{mode}</span>;
  return (
    <>
      <span className="font-medium">{tr(m.name)}</span>
      <span className="block text-ink-3">{tr(m.description)}</span>
      {p.mode && p.mode !== mode && <span className="block text-ink-2">{tx("Now: {0}", modeName(p.modes, p.mode))}</span>}
      <span className="mt-1 block text-ink-2">{effectText(p)}</span>
      <LooserWarning modes={p.modes} mode={mode} className="mt-1.5" />
    </>
  );
}

/** What a yes does to the agent that works: said below a change view too, where the mode itself is a row. */
function ModeWarning({ taskId, mode }: { taskId: string; mode: string }) {
  const p = useTask(taskId).data?.permission;
  if (!p) return null;
  return <div className="space-y-1.5"><p className="text-ink-2">{effectText(p)}</p><LooserWarning modes={p.modes} mode={mode} /></div>;
}

/** Off everywhere does not reach a place with an on of its own. */
function StaysOn({ id }: { id: string }) {
  const left = useStillOn(usePlugins().data?.find((x) => x.id === id));
  return left && <div><dt className="text-xs text-ink-3">{tx("Stays on in")}</dt><dd className="[overflow-wrap:anywhere]">{tx("{0} (each has a setting of its own)", left)}</dd></div>;
}

/** The plugin by name. The name and the version come from its author, so they are only text. */
function PluginName({ id }: { id: string }) {
  const p = usePlugins().data?.find((x) => x.id === id);
  if (!p) return <span className="mono">{id}</span>;
  return (
    <>
      <span className="font-medium">{p.key}</span> {p.version}
      <span className="block text-ink-3">{STATUS[p.status]?.label ?? p.status}</span>
      {p.status !== "APPROVED" && <span className="block text-ink-2">{tx("Only an approved plugin can be switched on.")}</span>}
    </>
  );
}

/** A change that waits for a yes, with everything it will do. */
export function Ask({ a }: { a: Approval }) {
  const asksPower = usePowerAsk(a);
  const power = asksPower.power;
  const preview = useApprovalChange(a.id, !power);
  // No preview for this request: the card says what the input says.
  const state = power || (preview.error instanceof ApiError && preview.error.status === 404) ? "input" : preview.data ? "change" : preview.isError ? "failed" : "loading";
  const { task_id, workspace_id, ...rest } = (power ? {} : a.input) ?? {};
  const workspaces = useWorkspaces().data;
  const targets = useExecutionTargets().data;
  const projects = useProjects().data;
  const adds = a.tool_name.endsWith("add_knowledge");
  const plugs = a.tool_name.endsWith("__set_plugin");
  const rows: [string, ReactNode][] = typeof task_id === "string" ? [[tx("Task"), <TaskLink key="t" id={task_id} />]] : [];
  if (typeof workspace_id === "string") rows.push([tx("Workspace"), workspaces?.find((w) => w.id === workspace_id)?.name ?? workspace_id]);
  else if (plugs && !rest.project_id) rows.push([tx("Where it counts"), tx("Everywhere")]);
  const other: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(rest)) {
    const name = adds && k === "text" ? tx("Text of the document") : FIELDS[k];
    if (plugs && k === "plugin_id" && typeof v === "string") rows.unshift([tx("Plugin"), <PluginName key={k} id={v} />]);
    else if (plugs && k === "enabled" && typeof v === "boolean") rows.push([tx("New state"), v ? tx("On") : tx("Off")]);
    else if ((adds || plugs) && k === "project_id" && typeof v === "string") rows.push([tx("Project"), projects?.find((p) => p.id === v)?.name ?? v]);
    else if (adds && k === "replace" && typeof v === "boolean") rows.push([tx("Replaces a document of the same name"), v ? tx("Yes") : tx("No")]);
    else if (k === "provider" && typeof v === "string") rows.push([tx("AI tool"), targets?.find((t) => t.provider === v)?.provider_name ?? v]);
    else if (k === "permission_mode" && typeof v === "string" && a.tool_name.endsWith("set_permission_mode")) rows.push([tx("New permission mode"), <NewMode key={k} taskId={typeof task_id === "string" ? task_id : undefined} mode={v} />]);
    else if (name && typeof v === "string") rows.push([name, <TextBlock key={k} text={v} max={400} />]);
    else if (name && Array.isArray(v) && v.every((x) => typeof x === "string")) rows.push([name, <ul key={k} className="list-disc pl-4">{v.map((x) => <li key={x}>{x}</li>)}</ul>]);
    else if (k === "run") rows.push([tx("Start"), v === false ? tx("Later") : tx("At once")]);
    else other[k] = v;
  }
  const stays = plugs && rest.enabled === false && typeof rest.plugin_id === "string" && typeof workspace_id !== "string" && !rest.project_id ? rest.plugin_id : undefined;
  const newMode = a.tool_name.endsWith("set_permission_mode") && typeof task_id === "string" && typeof rest.permission_mode === "string" ? { taskId: task_id, mode: rest.permission_mode } : undefined;
  const full = <><p className="mono text-xs [overflow-wrap:anywhere]">{a.tool_name}</p><Json value={a.input} /></>;
  return (
    <article aria-label={label(a.tool_name)} className="rounded-xl border border-line-strong bg-surface">
      <header className="flex flex-wrap items-center gap-2 border-b px-3 py-2 [&_svg]:shrink-0"><ShieldQuestionMark className="size-4 text-warn" aria-hidden /><span className="min-w-0 flex-1 font-medium">{label(a.tool_name)}</span>{a.expires_at && <Countdown at={a.expires_at} />}</header>
      <div className="space-y-2 px-3 py-2.5 text-sm">
        {power ? <><PowerAsk a={a} ask={asksPower} /><Disclosure summary={tx("Full input")}>{full}</Disclosure></> : state === "input" ? (
          <dl className="space-y-2">
            {rows.map(([k, v]) => <div key={k}><dt className="text-xs text-ink-3">{k}</dt><dd className="[overflow-wrap:anywhere]">{v}</dd></div>)}
            {stays && <StaysOn id={stays} />}
            {Object.keys(other).length > 0 && <div><dt className="text-xs text-ink-3">{tx("Other information")}</dt><dd><Json value={other} /></dd></div>}
          </dl>
        ) : (
          <>
            {state === "loading" && <ChangeLoading />}
            {(state === "failed" || (state === "change" && preview.isError)) && (
              <div role="alert" className="flex items-start gap-2 rounded-md border border-err/60 bg-err-soft px-2.5 py-2 [&_svg]:shrink-0">
                <TriangleAlert className="mt-0.5 size-3.5 text-err" aria-hidden />
                <div className="min-w-0">
                  <p>{state === "failed" ? tx("The change could not be shown. Refuse it, then ask the assistant again.") : tx("This could not be read again, so it may be out of date. Refuse it, then ask the assistant again.")}</p>
                  <Button size="sm" className="mt-1.5" disabled={preview.isFetching} onClick={() => void preview.refetch()}>{tx("Try again")}</Button>
                </div>
              </div>
            )}
            {state === "change" && preview.data && <ChangeView change={preview.data} />}
            {/* What the preview does not carry: when it starts, and what a yes does beyond the value itself. */}
            {rest.run !== undefined && <p><span className="text-ink-3">{tx("Start")}: </span>{rest.run === false ? tx("Later") : tx("At once")}</p>}
            {newMode && <ModeWarning {...newMode} />}
            {stays && <dl><StaysOn id={stays} /></dl>}
            {state === "failed" ? <div><p className="text-xs text-ink-3">{tx("Full input")}</p>{full}</div> : <Disclosure summary={tx("Full input")}>{full}</Disclosure>}
          </>
        )}
      </div>
      <footer className="flex flex-wrap justify-end border-t px-3 py-2"><ApprovalActions a={a} size="sm" hold={state === "loading"} /></footer>
    </article>
  );
}
