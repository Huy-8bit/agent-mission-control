import { Plus, Puzzle, RefreshCw } from "lucide-react";
import { useState } from "react";
import { useSearchParams } from "react-router";
import { checkMachine, usePluginAction, usePlugins, type Plugin } from "@/api/plugins";
import { useIsAdmin, useMachines, useMe, useProjects, useWorkspaces } from "@/api/queries";
import type { Machine } from "@/api/types";
import { Body, Page, PageHeader } from "@/components/layout";
import { Empty, Gate } from "@/components/states";
import { Button } from "@/components/ui/button";
import { SearchInput } from "@/components/ui/input";
import { AddDialog } from "@/features/plugins/add-dialog";
import { PluginDetail } from "@/features/plugins/detail";
import { StatusTag, Tag, Warn } from "@/features/plugins/parts";
import { problemText, STATUS } from "@/features/plugins/words";
import { shortId } from "@/lib/format";
import { tr, tx } from "@/lib/i18n";
import { workspaceName } from "@/lib/nav";

export default function PluginsPage() {
  const admin = useIsAdmin();
  const me = useMe();
  const plugins = usePlugins();
  const machines = useMachines();
  const [params, setParams] = useSearchParams();
  const [adding, setAdding] = useState(false);
  const chosen = params.get("plugin");
  const open = (id: string | null) => {
    const next = new URLSearchParams(params);
    if (id) next.set("plugin", id); else next.delete("plugin");
    setParams(next);
  };
  const add = admin && <Button variant="primary" onClick={() => setAdding(true)}><Plus />{tx("Add plugin")}</Button>;
  return (
    <Page>
      <PageHeader title={tx("Plugins")} intro={tx("Tools that other people or an AI wrote for your agents. Each one is installed on a machine and runs only after you approve it.")} actions={!chosen && add} />
      <Body className="space-y-4">
        {me.data?.login_required === false && <Warn>{tx("Sign-in is off: any program on this computer can call the page's API. That is why an approval always happens in a window on the machine.")}</Warn>}
        <Gate q={plugins}>
          {(list) => {
            const one = chosen ? list.find((p) => p.id === chosen) : undefined;
            const machine = (id: string) => machines.data?.find((m) => m.id === id);
            if (chosen) {
              if (!one) return <Empty icon={Puzzle} title={tx("This plugin is not there any more")} action={<Button onClick={() => open(null)}>{tx("All plugins")}</Button>} />;
              const at = machine(one.machine_id);
              return <PluginDetail key={one.id} plugin={one} machine={at ? at.display_name || at.hostname : shortId(one.machine_id)} online={at?.connected === true} admin={admin} onBack={() => open(null)} onOpen={open} />;
            }
            return <List list={list} machines={machines.data ?? []} admin={admin} add={add} open={open} />;
          }}
        </Gate>
        {machines.error && !machines.data && <Warn alert>{tx("The list of machines could not be loaded.")}</Warn>}
      </Body>
      {adding && <AddDialog onClose={() => setAdding(false)} onOpen={(id) => { setAdding(false); open(id); }} />}
    </Page>
  );
}

function List({ list, machines, admin, add, open }: { list: Plugin[]; machines: Machine[]; admin: boolean; add: React.ReactNode; open: (id: string) => void }) {
  const [text, setText] = useState("");
  const hit = (p: Plugin) => [p.name, p.key, p.manifest.display_name, p.manifest.description].some((s) => s?.toLowerCase().includes(text.trim().toLowerCase()));
  const shown = list.filter(hit);
  const ids = [...new Set([...machines.map((m) => m.id), ...list.map((p) => p.machine_id)])];
  return (
    <div className="space-y-5">
      {!list.length && (
        <Empty icon={Puzzle} title={tx("No plugins yet")} action={add}>
          <p>{tx("A plugin adds tools to your agents, for example reading Jira or a database. It is a folder or zip with a description of its tools, settings and permissions.")}</p>
          <p className="mt-1">{tx("Samples are in the plugins/ folder of the repository. The standard is described in docs/plugins.md.")}</p>
        </Empty>
      )}
      {list.length > 8 && <SearchInput main value={text} onChange={setText} placeholder={tx("Find a plugin")} className="w-full max-w-80" />}
      {list.length > 0 && !shown.length && <p role="status" className="text-sm text-ink-3">{tx("Nothing matches “{0}”", text)}</p>}
      {ids.map((id) => {
        const m = machines.find((x) => x.id === id);
        const rows = shown.filter((p) => p.machine_id === id);
        if (!rows.length && (list.length > 0 && !m?.connected)) return null;
        return m ? <MachineBlock key={id} machine={m} rows={rows} admin={admin} open={open} none={!list.some((p) => p.machine_id === id)} />
          : rows.length > 0 && <section key={id}><h2 className="mb-2 font-semibold">{shortId(id)}</h2><Cards rows={rows} open={open} /></section>;
      })}
    </div>
  );
}

function MachineBlock({ machine: m, rows, admin, open, none }: { machine: Machine; rows: Plugin[]; admin: boolean; open: (id: string) => void; none: boolean }) {
  const name = m.display_name || m.hostname;
  const check = usePluginAction(checkMachine);
  return (
    <section aria-label={name} className="space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="min-w-0 font-semibold [overflow-wrap:anywhere]">{name}</h2>
        {!m.connected && <Tag className="bg-warn-soft">{tx("Offline")}</Tag>}
        {admin && m.connected && <Button size="sm" variant="ghost" disabled={check.isPending} aria-label={tx("Check the plugins of {0}", name)} onClick={() => check.mutate(m.id)}><RefreshCw />{check.isPending ? tx("Checking…") : tx("Check again")}</Button>}
      </div>
      {!m.connected && rows.length > 0 && <p className="text-sm text-ink-3">{tx("Shown as the machine last reported it.")}</p>}
      {check.error && <Warn alert>{problemText(check.error)}</Warn>}
      {rows.length ? <Cards rows={rows} open={open} /> : none && <p className="text-sm text-ink-3">{tx("No plugin is reported for this machine.")}</p>}
    </section>
  );
}

function Cards({ rows, open }: { rows: Plugin[]; open: (id: string) => void }) {
  const workspaces = useWorkspaces().data ?? [];
  const projects = useProjects().data ?? [];
  const where = (p: Plugin) => {
    const names = (on: boolean) => p.scopes.filter((s) => s.enabled === on && (s.workspace_id || s.project_id)).map((s) => {
      if (s.project_id) return tx("Project {0}", projects.find((x) => x.id === s.project_id)?.name ?? shortId(s.project_id));
      const w = workspaces.find((x) => x.id === s.workspace_id);
      return w ? workspaceName(w) : shortId(s.workspace_id ?? "");
    }).join(", ");
    const all = p.scopes.some((s) => s.enabled && !s.workspace_id && !s.project_id);
    const on = names(true), off = names(false);
    if (all) return off ? tx("On everywhere, except: {0}", off) : tx("On everywhere");
    return on ? tx("On in: {0}", on) : tx("Off");
  };
  return (
    <ul className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,340px),1fr))] gap-3">
      {rows.map((p) => (
        <li key={p.id} className="relative min-w-0 space-y-1.5 rounded-xl border bg-surface p-3 shadow-card hover:bg-hover">
          <div className="flex flex-wrap items-center gap-2">
            <button type="button" onClick={() => open(p.id)} className="min-w-0 rounded-sm text-left font-semibold [overflow-wrap:anywhere] after:absolute after:inset-0 after:rounded-xl">{p.manifest.display_name || p.name}</button>
            <span className="mono text-xs text-ink-3">{p.version}</span>
            <StatusTag status={p.status} />
          </div>
          {p.key !== p.name && <p className="mono text-xs text-ink-3">{p.key}</p>}
          <p className="line-clamp-2 text-sm text-ink-2 [overflow-wrap:anywhere]">{p.manifest.description}</p>
          <p className="text-sm">{p.reason ? tr(p.reason) : STATUS[p.status].help}</p>
          <p className="text-sm text-ink-3 [overflow-wrap:anywhere]">{p.status === "APPROVED" ? where(p) : tx("Not running: {0}", where(p))}</p>
        </li>
      ))}
    </ul>
  );
}
