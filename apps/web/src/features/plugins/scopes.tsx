import { useState } from "react";
import { setScope, usePluginAction, type Plugin } from "@/api/plugins";
import { useProjects, useWorkspaces } from "@/api/queries";
import { RowSkeleton, ErrorState } from "@/components/states";
import { Select, SwitchRow } from "@/components/ui/controls";
import { SearchInput } from "@/components/ui/input";
import { shortId } from "@/lib/format";
import { tx } from "@/lib/i18n";
import { workspaceName } from "@/lib/nav";
import { Warn } from "./parts";
import { problemText } from "./words";

const find = (p: Plugin, workspace: string | null, project: string | null) => p.scopes.find((s) => s.workspace_id === workspace && s.project_id === project);
export const onEverywhere = (p: Plugin) => find(p, null, null)?.enabled === true;

/** The places that stay on when a plugin is switched off everywhere, by name. */
export function useStillOn(p: Plugin | undefined): string {
  const workspaces = useWorkspaces().data ?? [];
  const projects = useProjects().data ?? [];
  return (p?.scopes ?? []).filter((s) => s.enabled && (s.workspace_id || s.project_id)).map((s) => {
    if (s.project_id) return tx("Project {0}", projects.find((x) => x.id === s.project_id)?.name ?? shortId(s.project_id));
    const w = workspaces.find((x) => x.id === s.workspace_id);
    return w ? workspaceName(w) : shortId(s.workspace_id ?? "");
  }).join(", ");
}

/** Where a plugin is on, in one line. */
export function useWhere(): (p: Plugin) => string {
  const workspaces = useWorkspaces().data ?? [];
  const projects = useProjects().data ?? [];
  return (p) => {
    const names = (on: boolean) => p.scopes.filter((s) => s.enabled === on && (s.workspace_id || s.project_id)).map((s) => {
      if (s.project_id) return tx("Project {0}", projects.find((x) => x.id === s.project_id)?.name ?? shortId(s.project_id));
      const w = workspaces.find((x) => x.id === s.workspace_id);
      return w ? workspaceName(w) : shortId(s.workspace_id ?? "");
    }).join(", ");
    const on = names(true), off = names(false);
    if (onEverywhere(p)) return off ? tx("On everywhere, except: {0}", off) : tx("On everywhere");
    return on ? tx("On in: {0}", on) : tx("Off");
  };
}

export function Scopes({ plugin: p, admin }: { plugin: Plugin; admin: boolean }) {
  const workspaces = useWorkspaces();
  const projects = useProjects();
  const save = usePluginAction(setScope);
  const [text, setText] = useState("");
  const approved = p.status === "APPROVED";
  const everywhere = onEverywhere(p);
  const left = useStillOn(p);
  const hit = (s: string) => s.toLowerCase().includes(text.trim().toLowerCase());
  const spaces = workspaces.data ?? [];
  const list = projects.data ?? [];
  const many = spaces.length + list.length > 8;

  const row = (key: string, name: string, workspace: string | null, project: string | null, wider: boolean) => {
    const own = find(p, workspace, project);
    const on = own ? own.enabled : wider;
    return (
      <li key={key} className="flex flex-wrap items-center gap-2 px-3 py-1.5">
        <span className="min-w-0 flex-1 basis-40 [overflow-wrap:anywhere]">{name}<span className="block text-xs text-ink-3">{on ? tx("Now on") : tx("Now off")}</span></span>
        <Select label={tx("Setting for {0}", name)} size="sm" className="w-44" disabled={!admin || save.isPending}
          value={own ? (own.enabled ? "on" : "off") : "inherit"}
          onChange={(v) => save.mutate({ id: p.id, body: { workspace_id: workspace, project_id: project, enabled: v === "inherit" ? null : v === "on" } })}
          options={[{ value: "inherit", label: tx("As above") }, { value: "on", label: tx("On"), disabled: !approved }, { value: "off", label: tx("Off") }]} />
      </li>
    );
  };
  return (
    <div className="space-y-3">
      <p className="text-sm text-ink-2">{tx("A project goes before its workspace, a workspace before everywhere. A change counts from the next start of an agent.")}</p>
      {!approved && <p className="text-sm text-warn">{tx("It can be switched on only after it is approved.")}</p>}
      <SwitchRow label={tx("On everywhere")} checked={everywhere} disabled={!admin || save.isPending || (!approved && !everywhere)}
        onCheckedChange={(v) => save.mutate({ id: p.id, body: { workspace_id: null, project_id: null, enabled: v } })} />
      <div role="status">{!everywhere && left && <Warn>{tx("It is off everywhere else, but still on in: {0}. Each of these has a setting of its own. Switch them off below.", left)}</Warn>}</div>
      {save.error && <Warn alert>{problemText(save.error)}</Warn>}
      {(workspaces.error && !workspaces.data) || (projects.error && !projects.data)
        ? <ErrorState error={workspaces.error ?? projects.error} retry={() => { void workspaces.refetch(); void projects.refetch(); }} />
        : !workspaces.data || !projects.data ? <RowSkeleton rows={3} /> : (
          <>
            {many && <SearchInput value={text} onChange={setText} placeholder={tx("Find a workspace or project")} className="w-full max-w-80" />}
            <ul aria-label={tx("Workspaces and projects")} className="max-h-[50vh] divide-y overflow-y-auto rounded-md border">
              {spaces.map((w) => {
                const inside = list.filter((x) => x.workspace_id === w.id);
                const wsOn = find(p, w.id, null)?.enabled ?? everywhere;
                const shown = inside.filter((x) => hit(x.name) || hit(workspaceName(w)));
                if (!hit(workspaceName(w)) && !shown.length) return null;
                return [
                  row(w.id, workspaceName(w), w.id, null, everywhere),
                  ...shown.map((x) => row(x.id, tx("Project {0}", x.name), null, x.id, wsOn)),
                ];
              })}
            </ul>
          </>
        )}
    </div>
  );
}
