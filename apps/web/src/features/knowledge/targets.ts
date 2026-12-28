import type { Target } from "@/api/knowledge";
import type { Project, Workspace } from "@/api/types";
import { workspaceName } from "@/features/shell/place";
import { tx } from "@/lib/i18n";

export type Place = Target & { name: string; label: string; root: string | null; machine_id: string | null; workspace_id: string };

/** What documents can be added to: the common part, unless it is the unsorted workspace, and each project. */
export function placesOf(w: Workspace, projects: Project[]): Place[] {
  const common: Place[] = w.is_inbox ? [] : [{ kind: "workspace", id: w.id, name: workspaceName(w), label: tx("Shared by the whole workspace"), root: null, machine_id: null, workspace_id: w.id }];
  return [...common, ...projects.map((p): Place => ({ kind: "project", id: p.id, name: p.name, label: tx("Project {0}", p.name), root: p.root, machine_id: p.machine_id, workspace_id: w.id }))];
}
