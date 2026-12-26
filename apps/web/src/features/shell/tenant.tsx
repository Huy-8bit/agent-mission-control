import { useEffect, type ReactNode } from "react";
import { Navigate, useLocation, useNavigate, useSearchParams } from "react-router";
import type { Workspace } from "@/api/types";
import { useProjects, useWorkspaces } from "@/api/queries";
import { RowSkeleton } from "@/components/states";
import { ALL_WORKSPACES, SHARED_PAGES, showsProject, useLastWorkspace } from "@/lib/nav";

/** The workspace for somebody who has not chosen one: where work happened last, and not the unsorted rest. */
export const firstWorkspace = (all: readonly Workspace[]) =>
  [...all].sort((a, b) => Number(a.is_inbox) - Number(b.is_inbox) || (b.stats.last_activity_at ?? "").localeCompare(a.stats.last_activity_at ?? ""))[0]?.id;

/**
 * Every page belongs to one workspace, and its address says which. An address without one, or with
 * one that is gone, gets the workspace that was open last. A project only counts in its own workspace.
 */
export function InWorkspace({ children }: { children: ReactNode }) {
  const { pathname, search, hash } = useLocation();
  const all = useWorkspaces();
  const projects = useProjects().data;
  const { id: last, remember } = useLastWorkspace();
  const params = new URLSearchParams(search);
  const here = params.get("workspace"), project = params.get("project");
  const exists = (id: string | null | undefined) => !!id && !!all.data?.some((w) => w.id === id);
  const known = exists(here);
  useEffect(() => { if (known && here) remember(here); }, [known, here, remember]);
  if (all.error) return children;
  if (!all.data) return here ? children : <RowSkeleton rows={14} />;
  let move = false;
  if (!known && here !== ALL_WORKSPACES) {
    const own = projects?.find((p) => p.id === project)?.workspace_id;
    const next = [own, last].find(exists) ?? firstWorkspace(all.data);
    if (!next) return children;
    params.set("workspace", next);
    move = true;
  }
  if (project && projects && projects.find((p) => p.id === project)?.workspace_id !== params.get("workspace")) {
    params.delete("project");
    move = true;
  }
  return move ? <Navigate to={{ pathname, search: `?${params}`, hash }} replace /> : children;
}

/** An opened task or session decides which workspace is open: a link to it can come from anywhere. */
export function useEnterWorkspace(id: string | null | undefined, project?: string | null) {
  const [params, setParams] = useSearchParams();
  const here = params.get("workspace"), narrowed = params.get("project");
  const move = !!id && !!here && here !== ALL_WORKSPACES && here !== id;
  const leave = !!narrowed && !!id && (move || project !== undefined && project !== narrowed);
  useEffect(() => {
    if (!move && !leave) return;
    setParams((p) => { const q = new URLSearchParams(p); if (move && id) q.set("workspace", id); if (leave) q.delete("project"); return q; }, { replace: true });
  }, [move, leave, id, setParams]);
}

/**
 * Opens the same kind of page in another workspace, or for one of its projects. What was selected or
 * filtered belongs to the old place and stays behind.
 */
export function useSwitchWorkspace() {
  const navigate = useNavigate();
  const { pathname, search } = useLocation();
  return (id: string, project?: string) => {
    const root = `/${pathname.split("/")[1] ?? ""}`;
    const old = new URLSearchParams(search);
    const q = new URLSearchParams();
    const stay = project === undefined ? SHARED_PAGES.includes(root) : showsProject(root);
    const view = old.get("view");
    if (view) q.set("view", view);
    q.set("workspace", id);
    if (project) q.set("project", project);
    const path = project === undefined && stay ? pathname : root === "/workspaces" || root === "/" || project !== undefined && !stay ? "/overview" : root;
    void navigate(`${path}?${q}`);
  };
}
