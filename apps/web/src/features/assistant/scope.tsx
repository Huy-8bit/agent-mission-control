import { Bot, Check, ChevronDown, Focus as FocusIcon, FolderKanban, Layers, ListChecks, type LucideIcon, SquareTerminal, X } from "lucide-react";
import { useState } from "react";
import { useLocation } from "react-router";
import { useAgent, useProjects, useSession, useTask, useWorkspaces } from "@/api/queries";
import type { MessageScope } from "@/api/types";
import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/overlay";
import { shortId } from "@/lib/format";
import { tx } from "@/lib/i18n";
import { sessionTitle } from "@/pages/sessions";
import { ALL_WORKSPACES, showsProject } from "@/lib/nav";
import { agentLabel } from "../graph/agent-graph";
import { TaskPicker } from "../tasks/pickers";
import { useAssistant, type Focus } from "./store";

const KIND: Record<Focus["kind"], { icon: LucideIcon; label: string }> = {
  workspace: { icon: Layers, label: tx("Workspace") }, project: { icon: FolderKanban, label: tx("Project") }, task: { icon: ListChecks, label: tx("Task") }, session: { icon: SquareTerminal, label: tx("Session") }, agent: { icon: Bot, label: tx("Agent") },
};
const UUID = "[0-9a-f]{8}-[0-9a-f-]{27}";
const same = (a: Focus | null | undefined, b: Focus | null | undefined) => a?.id === b?.id && a?.kind === b?.kind;

/** What the open page is about. */
export function focusOf(pathname: string, search: string): Focus | undefined {
  const q = new URLSearchParams(search);
  const agent = q.get("agent"), id = q.get("id"), workspace = q.get("workspace");
  const m = new RegExp(`^/(tasks|sessions|agents|projects|workspaces)/(${UUID})$`).exec(pathname);
  if (m?.[2]) {
    if ((m[1] === "tasks" || m[1] === "sessions") && agent) return { kind: "agent", id: agent };
    return { kind: ({ tasks: "task", sessions: "session", agents: "agent", projects: "project", workspaces: "workspace" } as const)[m[1] as "tasks"], id: m[2] };
  }
  if (pathname === "/projects" && id) return { kind: "project", id };
  if (pathname === "/agents" && agent) return { kind: "agent", id: agent };
  const project = q.get("project");
  if (project && showsProject(pathname)) return { kind: "project", id: project };
  return workspace && workspace !== ALL_WORKSPACES ? { kind: "workspace", id: workspace } : undefined;
}

export type Scope = { focus: Focus | undefined; name: string; /** What the server gets. */ body: MessageScope | undefined; /** The same place, seen from further away. */ wider: Focus[] };

/** The present meaning of "this", with its name and everything it belongs to. */
export function useScope(): Scope & { page: Focus | undefined } {
  const { pathname, search } = useLocation();
  const own = useAssistant((s) => s.focus);
  const page = focusOf(pathname, search);
  const focus = own === undefined ? page : (own ?? undefined);
  const idOf = (k: Focus["kind"]) => (focus?.kind === k ? focus.id : undefined);
  const agent = useAgent(idOf("agent")).data;
  const session = useSession(idOf("session") ?? agent?.session_id).data;
  const task = useTask(idOf("task") ?? agent?.task_id ?? undefined).data;
  const projects = useProjects().data, workspaces = useWorkspaces().data;
  const project = projects?.find((p) => p.id === (idOf("project") ?? task?.project_id));
  const workspace_id = idOf("workspace") ?? project?.workspace_id ?? task?.workspace_id ?? session?.workspace.id;
  if (!focus) return { focus, page, name: "", wider: [], body: own === null ? undefined : { page: pathname } };
  const name = { agent: agent && agentLabel(agent), session: session && sessionTitle(session), task: task?.title, project: project?.name, workspace: workspaces?.find((w) => w.id === focus.id)?.name }[focus.kind] ?? shortId(focus.id);
  const ids = { agent: idOf("agent"), session: idOf("session") ?? agent?.session_id, task: idOf("task") ?? agent?.task_id ?? undefined, project: project?.id, workspace: workspace_id };
  return {
    focus, page, name,
    wider: (["session", "task", "project", "workspace"] as const).flatMap((kind) => { const id = ids[kind]; return id && kind !== focus.kind ? [{ kind, id }] : []; }),
    body: { agent_id: ids.agent, session_id: ids.session, task_id: ids.task, project_id: ids.project, workspace_id: ids.workspace, page: pathname },
  };
}

function Name({ f }: { f: Focus }) {
  const task = useTask(f.kind === "task" ? f.id : undefined).data;
  const session = useSession(f.kind === "session" ? f.id : undefined).data;
  const agent = useAgent(f.kind === "agent" ? f.id : undefined).data;
  const project = useProjects().data?.find((x) => x.id === f.id), workspace = useWorkspaces().data?.find((x) => x.id === f.id);
  return <>{task?.title ?? (session ? sessionTitle(session) : agent ? agentLabel(agent) : (project?.name ?? workspace?.name ?? shortId(f.id)))}</>;
}

/** Shows what "this" means in a message, and lets the person choose something else or nothing. */
export function ScopeChip({ scope: s }: { scope: ReturnType<typeof useScope> }) {
  const [open, setOpen] = useState(false);
  const { focus: own, setFocus } = useAssistant();
  const Icon = s.focus ? KIND[s.focus.kind].icon : FocusIcon;
  const pick = (f: Focus | null | undefined) => { setFocus(f); setOpen(false); };
  const choices = [...(s.page && !same(s.page, s.focus) ? [s.page] : []), ...(s.focus ? [s.focus] : []), ...s.wider].filter((x, i, all) => all.findIndex((y) => same(x, y)) === i);
  return (
    <span className="inline-flex h-6 max-w-full min-w-0 items-center rounded-full border border-line-strong bg-surface text-xs">
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger asChild>
          <button type="button" title={s.focus ? `${KIND[s.focus.kind].label}: ${s.name}` : undefined} aria-label={s.focus ? tx("“This” means: {0} {1}. Change", KIND[s.focus.kind].label, s.name) : tx("“This” means nothing in particular. Change")} className="flex h-full min-w-0 items-center gap-1 rounded-full pr-1.5 pl-2 text-ink-2 hover:text-ink">
            <Icon className="size-3 shrink-0" aria-hidden /><span className="truncate">{s.focus ? s.name : tx("Everything")}</span><ChevronDown className="size-3 shrink-0 text-ink-3" aria-hidden />
          </button>
        </PopoverTrigger>
        <PopoverContent className="z-60 w-[min(92vw,320px)] p-1" aria-label={tx("What “this” means")}>
          <p className="px-2 py-1 text-xs text-ink-3">{tx("What “this” means in your messages")}</p>
          <ul>
            {choices.map((f) => {
              const I = KIND[f.kind].icon, on = same(f, s.focus);
              return <li key={f.kind + f.id}><button type="button" aria-pressed={on} onClick={() => pick(same(f, s.page) ? undefined : f)} className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-hover"><I className="size-3.5 shrink-0 text-ink-3" aria-hidden /><span className="min-w-0 flex-1"><span className="block [overflow-wrap:anywhere]"><Name f={f} /></span><span className="block text-xs text-ink-3">{KIND[f.kind].label}{same(f, s.page) && ` · ${tx("the open page")}`}</span></span>{on && <Check className="size-3.5 text-accent" aria-hidden />}</button></li>;
            })}
            <li><button type="button" aria-pressed={!s.focus} onClick={() => pick(s.page ? null : undefined)} className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-hover"><FocusIcon className="size-3.5 text-ink-3" aria-hidden /><span className="flex-1">{tx("Nothing in particular")}</span>{!s.focus && <Check className="size-3.5 text-accent" aria-hidden />}</button></li>
          </ul>
          <div className="mt-1 border-t pt-1"><TaskPicker onPick={(id) => pick({ kind: "task", id })} trigger={<Button variant="ghost" size="sm" className="w-full justify-start"><ListChecks />{tx("Another task…")}</Button>} /></div>
        </PopoverContent>
      </Popover>
      {s.focus && <button type="button" aria-label={tx("Remove “{0}” from the message", s.name)} onClick={() => setFocus(own === undefined ? null : s.page && !same(s.page, own) ? undefined : null)} className="mr-1 rounded-full p-0.5 text-ink-3 hover:bg-hover hover:text-ink"><X className="size-3" /></button>}
    </span>
  );
}
