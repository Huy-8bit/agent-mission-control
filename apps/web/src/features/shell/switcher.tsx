import { ChevronsUpDown, Inbox, Layers, Plus, Settings2 } from "lucide-react";
import { useMemo, useState } from "react";
import { useNavigate } from "react-router";
import type { Workspace } from "@/api/types";
import { useInbox, useIsAdmin, useWorkspaces } from "@/api/queries";
import { StatusIcon } from "@/components/status";
import { Menu, MenuCheck, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";
import { ALL_WORKSPACES, useTo, useWorkspaceFilter, workspaceName } from "@/lib/nav";
import { needsYou } from "../inbox/kinds";
import { WorkspaceDialog } from "../workspaces/dialog";
import { useSwitchWorkspace } from "./tenant";

function Avatar({ w, className }: { w?: Workspace; className?: string }) {
  const Icon = w ? Inbox : Layers;
  return (
    <span aria-hidden className={cn("flex size-7 shrink-0 items-center justify-center rounded-md text-sm font-semibold uppercase", w && !w.is_inbox ? "bg-ink-2 text-bg" : "bg-hover text-ink-2", className)}>
      {w && !w.is_inbox ? [...w.name][0] : <Icon className="size-4" strokeWidth={1.75} />}
    </span>
  );
}

/** How many things wait for the person, by workspace. */
export function useWaiting() {
  const items = useInbox().data;
  return useMemo(() => {
    const m = new Map<string, number>();
    for (const i of needsYou(items ?? [])) if (i.workspace_id) m.set(i.workspace_id, (m.get(i.workspace_id) ?? 0) + 1);
    return m;
  }, [items]);
}

/** Which workspace is open, and the way to the others. The only place where it is chosen. */
export function WorkspaceSwitcher() {
  const all = useWorkspaces().data;
  const current = useWorkspaceFilter();
  const pick = useSwitchWorkspace();
  const navigate = useNavigate();
  const to = useTo();
  const admin = useIsAdmin();
  const waiting = useWaiting();
  const [create, setCreate] = useState(false);
  const chosen = all?.find((w) => w.id === current);
  const name = !current ? tx("All workspaces") : chosen ? workspaceName(chosen) : all ? tx("Unknown workspace") : "";
  const elsewhere = !!current && [...waiting.keys()].some((id) => id !== current);
  const rows = [...(all ?? [])].sort((a, b) => Number(a.is_inbox) - Number(b.is_inbox) || a.name.localeCompare(b.name));
  return (
    <>
      <Menu>
        <MenuTrigger asChild>
          <button type="button" aria-label={`${tx("Workspace: {0}", name)}${elsewhere ? `. ${tx("Something waits for you in another workspace")}` : ""}`} title={name}
            className="relative flex h-8 max-w-60 min-w-0 shrink max-sm:shrink-0 items-center gap-2 rounded-md pr-1.5 pl-1 text-left hover:bg-hover data-[state=open]:bg-hover">
            <Avatar w={chosen} className="size-6 text-xs" />
            {elsewhere && <span aria-hidden className="absolute top-0.5 left-6 size-2 rounded-full bg-warn ring-2 ring-surface" />}
            <span className="min-w-0 truncate font-semibold max-sm:sr-only">{name}</span>
            <ChevronsUpDown className="size-3.5 shrink-0 text-ink-3" aria-hidden />
          </button>
        </MenuTrigger>
        <MenuContent className="w-72">
          <MenuLabel>{tx("Workspaces")}</MenuLabel>
          {rows.map((w) => {
            const n = waiting.get(w.id) ?? 0;
            return (
              <MenuCheck key={w.id} checked={w.id === current} onSelect={() => pick(w.id)} className="py-1.5">
                <Avatar w={w} className="size-6 text-xs" />
                <span className="min-w-0 flex-1 truncate">{workspaceName(w)}</span>
                {w.stats.sessions_active > 0 && <span className="tnum flex items-center gap-1 text-xs text-ink-3"><StatusIcon status="ACTIVE" className="size-3" />{w.stats.sessions_active}<span className="sr-only"> {tx("active sessions")}</span></span>}
                {n > 0 && <span className="tnum flex h-4.5 min-w-4.5 items-center justify-center rounded-full bg-warn px-1 text-2xs font-semibold text-bg">{n}<span className="sr-only"> {tx("waiting for you")}</span></span>}
              </MenuCheck>
            );
          })}
          <MenuSeparator />
          <MenuCheck checked={!current} onSelect={() => pick(ALL_WORKSPACES)}><Layers />{tx("All workspaces")}</MenuCheck>
          <MenuSeparator />
          {admin && <MenuItem onSelect={() => setCreate(true)}><Plus />{tx("New workspace")}</MenuItem>}
          <MenuItem onSelect={() => void navigate(to("/workspaces"))}><Settings2 />{tx("Manage workspaces")}</MenuItem>
        </MenuContent>
      </Menu>
      {create && <WorkspaceDialog onClose={() => setCreate(false)} />}
    </>
  );
}
