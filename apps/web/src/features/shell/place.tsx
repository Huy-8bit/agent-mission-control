import { useMemo } from "react";
import { useProjects } from "@/api/queries";
import { cn } from "@/lib/cn";
import { useNames, useWhere } from "@/lib/nav";

export { workspaceName } from "@/lib/nav";

export function usePlaces() {
  const names = useNames();
  const projects = useProjects().data;
  return useMemo(() => {
    const p = new Map(projects?.map((x) => [x.id, x.name]));
    return {
      ...names,
      project: (id: string | null | undefined) => (id ? (p.get(id) ?? null) : null),
    };
  }, [names, projects]);
}

/** Workspace, project, repository and branch in one quiet line. */
export function Place({ of, branch, className }: { of: { workspace_id: string | null; project_id?: string | null; repository_id?: string | null }; branch?: string | null; className?: string }) {
  const places = usePlaces();
  const { workspace_id, project_id } = useWhere();
  // Where the whole page is about one place, its name on every line says nothing.
  const parts = [workspace_id !== of.workspace_id && places.workspace(of.workspace_id), project_id !== of.project_id && places.project(of.project_id), places.repository(of.repository_id)].filter((x): x is string => !!x);
  // A project often has the name of its folder; the same word twice says nothing.
  const text = parts.filter((x, i) => parts.indexOf(x) === i).join(" / ");
  return (
    <span className={cn("flex min-w-0 items-center gap-1.5 text-xs text-ink-3", className)} title={branch ? `${text} · ${branch}` : text}>
      <span className="truncate">{text}</span>
      {branch && <span className="mono max-w-40 shrink-0 truncate rounded-sm bg-hover px-1 text-2xs text-ink-2">{branch}</span>}
    </span>
  );
}
