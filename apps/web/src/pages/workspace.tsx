import { Archive, BookOpen, FolderGit2, FolderKanban, Pencil } from "lucide-react";
import { useState } from "react";
import { Link, Navigate, useNavigate } from "react-router";
import type { Workspace } from "@/api/types";
import { useArchiveWorkspace, useIsAdmin, useMachines, useProjects, useRepositories, useWorkspaces } from "@/api/queries";
import { Body, CARD, PageHeader, Section } from "@/components/layout";
import { SettingsFrame } from "@/features/settings/frame";
import { Gate, RowSkeleton } from "@/components/states";
import { StatusIcon } from "@/components/status";
import { Button } from "@/components/ui/button";
import { ConfirmButton } from "@/components/ui/overlay";
import { WorkspaceDialog } from "@/features/workspaces/dialog";
import { SettingsForm } from "@/features/workspaces/settings-form";
import { cn } from "@/lib/cn";
import { formatInt } from "@/lib/format";
import { tx } from "@/lib/i18n";
import { useTo, useWorkspaceFilter, workspaceName } from "@/lib/nav";

/** The definition of the open workspace: its name, what it holds, and how its tasks may run. */
export default function WorkspacePage() {
  const q = useWorkspaces();
  const id = useWorkspaceFilter();
  if (!id) return <Navigate to="/workspaces?workspace=all" replace />;
  return (
    <SettingsFrame>
      <Gate q={q} skeleton={<RowSkeleton rows={10} />}>{(all) => { const w = all.find((x) => x.id === id); return w && <General key={w.id} w={w} />; }}</Gate>
    </SettingsFrame>
  );
}

function General({ w }: { w: Workspace }) {
  const admin = useIsAdmin();
  const to = useTo();
  const navigate = useNavigate();
  const archive = useArchiveWorkspace();
  const [edit, setEdit] = useState(false);
  const projects = useProjects().data?.filter((p) => p.workspace_id === w.id).length ?? 0;
  const holds = [
    { path: "/projects", icon: FolderKanban, n: projects, label: tx("Projects"), text: tx("Each has a folder, and documents and rules of its own.") },
    { path: "/knowledge", icon: BookOpen, n: w.knowledge.length, label: tx("Shared documents"), text: tx("Every project of this workspace uses them. No other workspace does.") },
    { path: "/repositories", icon: FolderGit2, n: w.stats.repositories, label: tx("Repositories"), text: tx("Sessions in these folders belong to this workspace.") },
  ];
  return (
    <>
      <PageHeader title={workspaceName(w)} docTitle={tx("Workspace setup")} intro={w.is_inbox ? tx("Everything that is not assigned yet arrives here. Move a repository to a workspace and its sessions and inferred tasks go with it.") : w.description || tx("No description")}
        actions={admin && <Button onClick={() => setEdit(true)}><Pencil />{tx("Edit")}</Button>} />
      <Body>
        <div className="space-y-6">
          <ul className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,280px),1fr))] gap-3">{holds.map(({ path, icon: Icon, n, label, text }) => (
            <li key={path}><Link to={to(path)} className={cn(CARD, "block h-full p-3.5 hover:border-line-strong")}>
              <span className="flex items-center gap-2 font-semibold"><Icon className="size-4 text-ink-3" strokeWidth={1.75} aria-hidden />{label}<span className="tnum ml-auto text-ink-2">{formatInt(n)}</span></span>
              <span className="mt-1 block text-sm text-ink-3">{text}</span>
            </Link></li>
          ))}</ul>
          <div className="grid items-start gap-6 @min-[1100px]:grid-cols-2">
          <SettingsForm w={w} />
          <Machines w={w} />
          {admin && !w.is_inbox && (
            <Section title={tx("Archive this workspace")}>
              <div className="flex flex-wrap items-center justify-between gap-3">
                <p className="text-sm text-ink-2">{tx("Its repositories go back to those that are not sorted yet. Sessions, tasks and events are kept.")}</p>
                <ConfirmButton danger confirmLabel={tx("Archive")} title={tx("Archive {0}?", w.name)} body={tx("Its repositories go back to those that are not sorted yet. Sessions, tasks and events are kept.")} disabled={archive.isPending}
                  onConfirm={() => archive.mutate(w.id, { onSuccess: () => void navigate("/overview", { replace: true }) })}><Archive />{tx("Archive")}</ConfirmButton>
              </div>
            </Section>
          )}
          </div>
        </div>
      </Body>
      {edit && <WorkspaceDialog w={w} onClose={() => setEdit(false)} />}
    </>
  );
}

function Machines({ w }: { w: Workspace }) {
  const repositories = useRepositories(w.id).data ?? [];
  const ids = new Set(repositories.flatMap((r) => r.locations.map((l) => l.machine_id)));
  const rows = (useMachines().data ?? []).filter((m) => ids.has(m.id));
  if (!rows.length) return null;
  return (
    <Section title={tx("Machines")} flush>
      <ul className="divide-y">{rows.map((m) => <li key={m.id} className="flex items-center gap-2 px-3 py-2"><StatusIcon status={m.connected ? "COMPLETED" : "STALE"} /><span className="min-w-0 flex-1 [overflow-wrap:anywhere]">{m.display_name || m.hostname}</span><span className="text-xs text-ink-3">{m.connected ? tx("Connected") : tx("Offline")}</span></li>)}</ul>
    </Section>
  );
}
