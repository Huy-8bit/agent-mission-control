import { FolderGit2, Inbox, Layers, Plus } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router";
import type { Workspace } from "@/api/types";
import { useIsAdmin, useProjects, useWorkspaces } from "@/api/queries";
import { Body, CARD, PageHeader } from "@/components/layout";
import { SettingsFrame } from "@/features/settings/frame";
import { Empty, Gate, RowSkeleton } from "@/components/states";
import { StatusIcon } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { SearchInput } from "@/components/ui/input";
import { useWaiting } from "@/features/shell/switcher";
import { workspaceName } from "@/features/shell/place";
import { WorkspaceDialog } from "@/features/workspaces/dialog";
import { cn } from "@/lib/cn";
import { formatInt, plural } from "@/lib/format";
import { tx } from "@/lib/i18n";

export default function WorkspacesPage() {
  const q = useWorkspaces();
  const admin = useIsAdmin();
  const [text, setText] = useState("");
  const [create, setCreate] = useState(false);
  const projects = useProjects().data;
  const waiting = useWaiting();
  const rows = (q.data ?? []).filter((w) => workspaceName(w).toLowerCase().includes(text.trim().toLowerCase()))
    .sort((a, b) => Number(a.is_inbox) - Number(b.is_inbox) || (b.stats.last_activity_at ?? "").localeCompare(a.stats.last_activity_at ?? ""));
  return (
    <SettingsFrame>
      <PageHeader title={tx("Workspaces")} intro={tx("A workspace keeps its projects, their knowledge, tasks and sessions apart from the others.")} actions={admin && <Button onClick={() => setCreate(true)}><Plus />{tx("New workspace")}</Button>}><SearchInput main value={text} onChange={setText} placeholder={tx("Find a workspace")} /></PageHeader>
      <Body>
        <Gate q={q} skeleton={<RowSkeleton rows={8} />}>
          {() => rows.length ? <ul className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,320px),1fr))] gap-3">{rows.map((w) => <Card key={w.id} w={w} waiting={waiting.get(w.id) ?? 0} projects={projects?.filter((p) => p.workspace_id === w.id).length} />)}</ul> : <Empty icon={Layers} title={tx("No workspace matches")} />}
        </Gate>
      </Body>
      {create && <WorkspaceDialog onClose={() => setCreate(false)} />}
    </SettingsFrame>
  );
}

function Card({ w, waiting, projects }: { w: Workspace; waiting: number; projects?: number }) {
  const s = w.stats;
  const Icon = w.is_inbox ? Inbox : Layers;
  return (
    <li>
      <Link to={`/overview?workspace=${w.id}`} className={cn(CARD, "flex h-full min-w-0 flex-col gap-2 p-4 hover:border-line-strong")}>
        <span className="flex items-center gap-2"><Icon className="size-4 shrink-0 text-ink-3" strokeWidth={1.75} aria-hidden /><span className="min-w-0 flex-1 text-md font-semibold [overflow-wrap:anywhere]">{workspaceName(w)}</span><span className="shrink-0 text-xs text-ink-3"><RelTime at={s.last_activity_at} className="tnum" /></span></span>
        <span className="min-h-9 text-sm text-ink-3 [overflow-wrap:anywhere]">{w.is_inbox ? tx("Sessions and repositories that belong to no workspace yet.") : w.description || tx("No description")}</span>
        <span className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
          {s.sessions_active > 0 ? <span className="tnum flex items-center gap-1.5"><StatusIcon status="ACTIVE" />{tx("{0} active sessions", formatInt(s.sessions_active))}</span> : <span className="text-ink-3">{tx("Quiet")}</span>}
          {waiting > 0 && <span className="tnum flex items-center gap-1.5 text-warn"><StatusIcon status="WAITING_FOR_USER" />{tx("{0} things need you", formatInt(waiting))}</span>}
        </span>
        <span className="tnum mt-auto flex flex-wrap items-center gap-x-3 border-t pt-2 text-xs text-ink-3">
          {projects !== undefined && <span>{plural(projects, "project")}</span>}<span className="flex items-center gap-1"><FolderGit2 className="size-3" aria-hidden />{plural(s.repositories, "repository", "repositories")}</span><span>{plural(s.sessions_total, "session")}</span>
        </span>
      </Link>
    </li>
  );
}
