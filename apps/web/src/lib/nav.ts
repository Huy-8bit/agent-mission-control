import {
  Activity, ArrowLeftRight, BookOpen, Bot, Cable, ChartGantt, ChartLine, FileDiff, FolderGit2, FolderKanban, History, Inbox, Layers, ListChecks, SlidersHorizontal, type LucideIcon, Paperclip, Plug, Puzzle, Settings2, ShieldQuestionMark, SquareTerminal, Sun, Users, Waypoints, Workflow,
} from "lucide-react";
import { useCallback, useMemo } from "react";
import { useSearchParams } from "react-router";
import { create } from "zustand";
import { useMachines, useProviders, useRepositories, useWorkspaces } from "@/api/queries";
import { shortId } from "./format";
import { tx } from "@/lib/i18n";

export type NavItem = { path: string; label: string; icon: LucideIcon; key: string };
const item = (path: string, label: string, icon: LucideIcon, key: string): NavItem => ({ path, label, icon, key });
/** The places of daily work. */
export const NAV: NavItem[] = [
  item("/overview", tx("Today"), Sun, "o"),
  item("/tasks", tx("Tasks"), ListChecks, "t"),
  item("/projects", tx("Projects"), FolderKanban, "p"),
];
/** Who does the work, and in which steps. */
export const NAV_TEAM: NavItem[] = [
  item("/library", tx("Agents and models"), Users, "l"),
  item("/workflows", tx("Workflows"), Workflow, "f"),
  item("/plugins", tx("Plugins & skills"), Puzzle, "u"),
  item("/config", tx("Config"), Cable, "d"),
];
/** Needed now and then: at the bottom and quieter. */
export const NAV_MORE: NavItem[] = [
  item("/agents", tx("Monitoring"), Activity, "a"),
  item("/settings", tx("Settings"), Settings2, ","),
];
/** The entries of the sidebar under their headings. The last group has none. */
export const NAV_GROUPS: { label?: string; items: NavItem[] }[] = [{ label: tx("Work"), items: NAV }, { label: tx("AI team"), items: NAV_TEAM }, { items: NAV_MORE }];
export const PLACES = NAV_GROUPS.flatMap((g) => g.items);
const inside = {
  inbox: item("/inbox", tx("Inbox"), Inbox, "i"),
  repositories: item("/repositories", tx("Repositories"), FolderGit2, "r"), knowledge: item("/knowledge", tx("Documents"), BookOpen, "k"),
  activity: item("/activity", tx("Activity"), History, "v"), sessions: item("/sessions", tx("Sessions"), SquareTerminal, "s"), timeline: item("/timeline", tx("Timeline"), ChartGantt, "x"),
  changes: item("/changes", tx("Changes"), FileDiff, "c"), analytics: item("/analytics", tx("Analytics"), ChartLine, "n"), live: item("/live", tx("Raw events"), Waypoints, "e"),
  integrations: item("/integrations", tx("Integrations"), Plug, "g"), workspaces: item("/workspaces", tx("Workspaces"), Layers, "w"), workspace: item("/workspace", tx("This workspace"), SlidersHorizontal, "b"),
  transfer: item("/transfer", tx("Export and import"), ArrowLeftRight, "m"),
  approvals: item("/approvals", tx("Permission requests"), ShieldQuestionMark, "q"), files: item("/files", tx("Files"), Paperclip, "h"),
};
type Area = { label: string; tabs: NavItem[]; more: NavItem[]; /** Reached from a page of the area, without a tab. */ also?: string[] };
export const AREAS: Record<string, Area> = {
  "/projects": { label: tx("Projects"), tabs: [item("/projects", tx("Projects"), FolderKanban, "p"), inside.repositories, inside.knowledge], more: [], also: ["/files"] },
  "/agents": { label: tx("Monitoring"), tabs: [item("/agents", tx("Monitor"), Bot, "a"), inside.activity, inside.sessions], more: [inside.timeline, inside.changes, inside.analytics, inside.live] },
};
const PARENT: Record<string, string> = {
  ...Object.fromEntries(Object.entries(AREAS).flatMap(([home, a]) => [...a.tabs, ...a.more].map((i) => [i.path, home]).concat((a.also ?? []).map((p) => [p, home])))),
  "/inbox": "/overview", "/approvals": "/overview", "/integrations": "/settings", "/workspaces": "/settings", "/workspace": "/settings", "/transfer": "/settings",
};
/** The entry of the sidebar that a page belongs to. */
export const areaOf = (pathname: string): string | undefined => { const root = `/${pathname.split("/")[1] ?? ""}`; return PARENT[root] ?? PLACES.find((i) => i.path === root)?.path; };
export const NAV_ITEMS = [...PLACES, ...Object.values(inside)];

/** Pages that can show one project. The others are about the workspace or about everything. */
const PROJECT_PAGES = ["/overview", "/inbox", "/tasks", "/agents", "/analytics", "/activity", "/sessions", "/timeline", "/changes", "/approvals"];
export const showsProject = (pathname: string) => PROJECT_PAGES.includes(`/${pathname.split("/")[1] ?? ""}`);

/** Pages that look the same in every workspace. */
export const SHARED_PAGES = ["/library", "/workflows", "/plugins", "/config", "/integrations", "/settings", "/workspaces", "/assistant", "/transfer"];

/** In the address, for the view of everything. A workspace is open unless a person asks for this. */
export const ALL_WORKSPACES = "all";
const LAST = "amc.workspace";
const readLast = () => { try { return localStorage.getItem(LAST) ?? undefined; } catch { return undefined; } };
export const useLastWorkspace = create<{ id: string | undefined; remember: (id: string) => void }>()((set) => ({
  id: readLast(),
  remember: (id) => {
    set({ id });
    try { localStorage.setItem(LAST, id); } catch { /* remembered for this page only */ }
  },
}));

/** The open workspace is part of the URL and is carried from page to page, so two tabs can show two of them. */
function useOpen(): string | undefined {
  const [p] = useSearchParams();
  const last = useLastWorkspace((s) => s.id);
  return p.get("workspace") ?? last;
}
/** The open workspace. Undefined: all together. */
export function useWorkspaceFilter(): string | undefined {
  const id = useOpen();
  return id === ALL_WORKSPACES ? undefined : id;
}
/** The project that the work is narrowed to. Undefined: the whole workspace. */
export function useProjectFilter(): string | undefined {
  return useSearchParams()[0].get("project") ?? undefined;
}
/** What the lists of a page ask the server for. */
export function useWhere() {
  const workspace_id = useWorkspaceFilter(), project_id = useProjectFilter();
  return useMemo(() => ({ workspace_id, project_id }), [workspace_id, project_id]);
}
export function useTo() {
  const workspace = useOpen(), project = useProjectFilter();
  return useCallback(
    (path: string, extra: Record<string, string | undefined> = {}) => {
      const [base = path, qs] = path.split("?");
      const q = new URLSearchParams(qs);
      for (const [k, v] of Object.entries(extra)) if (v) q.set(k, v);
      if (workspace && !q.has("workspace")) q.set("workspace", workspace);
      if (project && !q.has("project") && q.get("workspace") === workspace) q.set("project", project);
      const s = q.toString();
      return s ? `${base}?${s}` : base;
    },
    [workspace, project],
  );
}

/** The built-in workspace is called like the page with the open questions. Here it gets a name of its own. */
export const workspaceName = (w: { name: string; is_inbox: boolean }) => (w.is_inbox && w.name === "Inbox" ? tx("Not sorted yet") : w.name);

/** Names for the ids that the API returns without one. */
export function useNames() {
  const ws = useWorkspaces().data;
  const repos = useRepositories().data;
  const machines = useMachines().data;
  const providers = useProviders().data;
  return useMemo(() => {
    const w = new Map(ws?.map((x) => [x.id, workspaceName(x)]));
    const r = new Map(repos?.map((x) => [x.id, x.name]));
    const m = new Map(machines?.map((x) => [x.id, x.display_name || x.hostname]));
    const p = new Map(providers?.map((x) => [x.descriptor.id, x.descriptor.name]));
    const look = (map: Map<string, string>) => (id: string | null | undefined) => (id ? (map.get(id) ?? shortId(id)) : null);
    return { workspace: look(w), repository: look(r), machine: look(m), provider: (id: string | null | undefined) => (id ? (p.get(id) ?? id) : null) };
  }, [ws, repos, machines, providers]);
}
