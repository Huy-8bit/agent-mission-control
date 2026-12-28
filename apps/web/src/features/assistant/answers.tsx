import { Check, LoaderCircle, ShieldQuestionMark, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import { usePlugins } from "@/api/plugins";
import { useExecutionTargets, useProjects, useTask, useWorkspaces } from "@/api/queries";
import type { Approval, ToolCall } from "@/api/types";
import { Disclosure, Json, TextBlock } from "@/components/layout";
import { tr, tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { ApprovalActions, Countdown } from "../panels/approvals";
import { useStillOn } from "../plugins/scopes";
import { STATUS } from "../plugins/words";
import { PowerAsk, usePowerAsk } from "../power/ask";
import { effectText, LooserWarning } from "../tasks/permission";
import { modeName } from "../tasks/permission-log";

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
  return (
    <article aria-label={label(a.tool_name)} className="rounded-xl border border-line-strong bg-surface">
      <header className="flex items-center gap-2 border-b px-3 py-2 [&_svg]:shrink-0"><ShieldQuestionMark className="size-4 text-warn" aria-hidden /><span className="flex-1 font-medium">{label(a.tool_name)}</span>{a.expires_at && <Countdown at={a.expires_at} />}</header>
      {power ? <div className="space-y-2 px-3 py-2.5 text-sm"><PowerAsk a={a} ask={asksPower} /><Disclosure summary={tx("Full input")}><p className="mono text-xs [overflow-wrap:anywhere]">{a.tool_name}</p><Json value={a.input} /></Disclosure></div> : <dl className="space-y-2 px-3 py-2.5 text-sm">
        {rows.map(([k, v]) => <div key={k}><dt className="text-xs text-ink-3">{k}</dt><dd className="[overflow-wrap:anywhere]">{v}</dd></div>)}
        {plugs && rest.enabled === false && typeof rest.plugin_id === "string" && typeof workspace_id !== "string" && !rest.project_id && <StaysOn id={rest.plugin_id} />}
        {Object.keys(other).length > 0 && <div><dt className="text-xs text-ink-3">{tx("Other information")}</dt><dd><Json value={other} /></dd></div>}
      </dl>}
      <footer className="flex justify-end border-t px-3 py-2"><ApprovalActions a={a} size="sm" /></footer>
    </article>
  );
}
