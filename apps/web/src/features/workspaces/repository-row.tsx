import { Folder, FolderGit2, GitBranch } from "lucide-react";
import { Link } from "react-router";
import type { Repository } from "@/api/types";
import { useIsAdmin, usePatchRepository, useProjects, useWorkspaces } from "@/api/queries";
import { CARD } from "@/components/layout";
import { PathText } from "@/components/path";
import { StatusIcon } from "@/components/status";
import { RelTime } from "@/components/time";
import { Select } from "@/components/ui/controls";
import { plural } from "@/lib/format";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";
import { useManyMachines } from "../shell/machines";
import { workspaceName } from "../shell/place";

/** A repository with every folder it lives in, and where it belongs. */
export function RepositoryRow({ r }: { r: Repository }) {
  const admin = useIsAdmin();
  const patch = usePatchRepository();
  const workspaces = useWorkspaces().data ?? [];
  const projects = (useProjects().data ?? []).filter((p) => p.workspace_id === r.workspace_id);
  const many = useManyMachines();
  const Icon = r.kind === "git" ? FolderGit2 : Folder;
  return (
    <li className={cn(CARD, "flex min-w-0 flex-wrap items-start gap-x-4 gap-y-2 px-4 py-3")}>
      <Icon className="mt-0.5 size-4 text-ink-3" strokeWidth={1.75} aria-label={r.kind === "git" ? tx("Git repository") : tx("Directory")} />
      <div className="min-w-0 flex-1 basis-72">
        <p className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-0.5">
          <span className="min-w-0 font-medium [overflow-wrap:anywhere]">{r.name}</span>
          {r.sessions_active > 0 && <span className="tnum flex items-center gap-1 text-xs text-ink-2"><StatusIcon status="ACTIVE" className="size-3" />{tx("{0} active sessions", r.sessions_active)}</span>}
          <Link to={`/sessions?workspace=${r.workspace_id}&repository=${r.id}`} className="tnum text-xs text-ink-3 hover:text-ink hover:underline">{plural(r.sessions_total, "session")}</Link>
          <span className="text-xs text-ink-3"><RelTime at={r.last_activity_at} className="tnum" /></span>
        </p>
        {r.remote && <p className="mono mt-0.5 text-ink-3 [overflow-wrap:anywhere]">{r.remote}</p>}
        <ul className="mt-1 space-y-0.5">
          {r.locations.map((l) => (
            <li key={`${l.machine_id}${l.root}`} className="flex min-w-0 flex-wrap items-center gap-x-2 text-xs text-ink-3">
              <PathText path={l.root} />
              {l.branch && <span className="mono flex min-w-0 items-center gap-1 text-ink-2"><GitBranch className="size-3 shrink-0" aria-label={tx("Branch")} /><span className="min-w-0 [overflow-wrap:anywhere]">{l.branch}</span></span>}
              {l.is_worktree && <span className="shrink-0 rounded-sm border px-1 text-2xs">{tx("worktree")}</span>}
              {many && <span className="shrink-0">{l.machine_name}</span>}
            </li>
          ))}
          {!r.locations.length && <li className="text-xs text-ink-3">{tx("No folder of it is known.")}</li>}
        </ul>
      </div>
      {admin && (
        <div className="flex flex-wrap gap-1.5">
          <Select size="sm" className="w-48" label={tx("Workspace of {0}", r.name)} value={r.workspace_id} disabled={patch.isPending} onChange={(v) => { if (v && v !== r.workspace_id) patch.mutate({ id: r.id, body: { workspace_id: v } }); }} options={workspaces.map((x) => ({ value: x.id, label: workspaceName(x) }))} />
          <Select size="sm" className="w-48" label={tx("Project of {0}", r.name)} clearable placeholder={tx("No project")} value={r.project_id ?? undefined} disabled={patch.isPending} onChange={(v) => patch.mutate({ id: r.id, body: { project_id: v ?? null } })} options={projects.map((x) => ({ value: x.id, label: x.name }))} />
        </div>
      )}
    </li>
  );
}
