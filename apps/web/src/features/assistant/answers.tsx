import { Check, LoaderCircle, ShieldQuestionMark, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import { useTask, useWorkspaces } from "@/api/queries";
import type { Approval, ToolCall } from "@/api/types";
import { Json, TextBlock } from "@/components/layout";
import { tr, tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { ApprovalActions, Countdown } from "../panels/approvals";

const TOOLS: Record<string, string> = {
  get_overview: tx("Look at what runs now"), get_setup: tx("Look at machines, projects and workflows"), list_tasks: tx("Look through the tasks"), get_task: tx("Read a task"),
  get_activity: tx("Read the latest steps"), list_sessions: tx("Look through the sessions"),
  create_task: tx("Create a task"), run_task: tx("Run a task"), send_message: tx("Write to the agent of a task"), stop_task: tx("Stop the agent of a task"),
  set_task_status: tx("Set the status of a task"), update_task: tx("Change a task"), set_project: tx("Create or change a project"), delete_project: tx("Delete a project"),
  create_workspace: tx("Create a workspace"), update_workspace: tx("Change a workspace"), send_page_picture: tx("Send a picture of a page to Telegram"),
};
const FIELDS: Record<string, string> = {
  title: tx("Title"), description: tx("Request"), text: tx("Message"), folder: tx("Folder"), root: tx("Folder"), workflow: tx("Workflow"), model: tx("Model"), effort: tx("Effort"),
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
      {c.error && <p className="ml-4.5 line-clamp-2 [overflow-wrap:anywhere]">{tr(c.error)}</p>}
    </li>
  );
}

function TaskLink({ id }: { id: string }) {
  const to = useTo();
  return <Link to={to(`/tasks/${id}`)} className="text-accent hover:underline">{useTask(id).data?.title ?? id}</Link>;
}

/** A change that waits for a yes, with everything it will do. */
export function Ask({ a }: { a: Approval }) {
  const { task_id, workspace_id, ...rest } = a.input ?? {};
  const workspaces = useWorkspaces().data;
  const rows: [string, ReactNode][] = typeof task_id === "string" ? [[tx("Task"), <TaskLink key="t" id={task_id} />]] : [];
  if (typeof workspace_id === "string") rows.push([tx("Workspace"), workspaces?.find((w) => w.id === workspace_id)?.name ?? workspace_id]);
  const other: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(rest)) {
    const name = FIELDS[k];
    if (name && typeof v === "string") rows.push([name, <TextBlock key={k} text={v} max={400} />]);
    else if (name && Array.isArray(v) && v.every((x) => typeof x === "string")) rows.push([name, <ul key={k} className="list-disc pl-4">{v.map((x) => <li key={x}>{x}</li>)}</ul>]);
    else if (k === "run") rows.push([tx("Start"), v === false ? tx("Later") : tx("At once")]);
    else other[k] = v;
  }
  return (
    <article aria-label={label(a.tool_name)} className="rounded-xl border border-line-strong bg-surface">
      <header className="flex items-center gap-2 border-b px-3 py-2 [&_svg]:shrink-0"><ShieldQuestionMark className="size-4 text-warn" aria-hidden /><span className="flex-1 font-medium">{label(a.tool_name)}</span>{a.expires_at && <Countdown at={a.expires_at} />}</header>
      <dl className="space-y-2 px-3 py-2.5 text-sm">
        {rows.map(([k, v]) => <div key={k}><dt className="text-xs text-ink-3">{k}</dt><dd className="[overflow-wrap:anywhere]">{v}</dd></div>)}
        {Object.keys(other).length > 0 && <div><dt className="text-xs text-ink-3">{tx("Other information")}</dt><dd><Json value={other} /></dd></div>}
      </dl>
      <footer className="flex justify-end border-t px-3 py-2"><ApprovalActions a={a} size="sm" /></footer>
    </article>
  );
}
