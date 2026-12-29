import { BookOpen, KeyRound, Plus, SlidersHorizontal } from "lucide-react";
import { useState, type FormEvent } from "react";
import { Link, type To } from "react-router";
import { copyPlugin, usePluginAction, type Plugin } from "@/api/plugins";
import { Section } from "@/components/layout";
import { Button } from "@/components/ui/button";
import { Field, Input } from "@/components/ui/input";
import { Dialog } from "@/components/ui/overlay";
import { tr, tx } from "@/lib/i18n";
import { missingFields } from "./config-form";
import { StatusTag, Warn } from "./parts";
import { useWhere } from "./scopes";
import { problemText, STATUS, titleOf } from "./words";

type Open = (id: string) => void;

/** One plugin with its connections. */
export type Group = { name: string; all: [Plugin, ...Plugin[]] };
export function groups(list: Plugin[]): Group[] {
  const by = new Map<string, [Plugin, ...Plugin[]]>();
  for (const p of [...list].sort((a, b) => a.key.localeCompare(b.key))) {
    const g = by.get(p.name);
    if (g) g.push(p); else by.set(p.name, [p]);
  }
  return [...by].map(([name, all]) => ({ name, all })).sort((a, b) => titleOf(a.all[0]).localeCompare(titleOf(b.all[0])));
}

/** What is installed. The rest is behind two buttons. */
export function PluginRows({ list, guide, config }: { list: Plugin[]; guide: (p: Plugin) => void; config: (g: Group) => To }) {
  return (
    <ul aria-label={tx("Plugins")} className="divide-y rounded-xl border bg-surface shadow-card">
      {groups(list).map((g) => {
        const p = g.all[0], ready = g.all.filter((x) => x.status === "APPROVED").length;
        return (
          <li key={g.name} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
            <div className="min-w-0 flex-1 basis-72 [overflow-wrap:anywhere]">
              <p className="font-semibold">{titleOf(p)} <span className="mono text-xs font-normal text-ink-3">{p.version}</span></p>
              <p className="line-clamp-2 text-sm text-ink-2">{p.manifest.description}</p>
              <p className="text-sm text-ink-3">{tx("Connections: {0} · approved: {1}", g.all.length, ready)}</p>
            </div>
            <div className="flex gap-2">
              <Button size="sm" aria-label={tx("Guide of {0}", titleOf(p))} onClick={() => guide(p)}><BookOpen />{tx("Guide")}</Button>
              <Button asChild size="sm" variant={ready ? undefined : "primary"}><Link to={config(g)} aria-label={tx("Config of {0}", titleOf(p))}><SlidersHorizontal />{tx("Config")}</Link></Button>
            </div>
          </li>
        );
      })}
    </ul>
  );
}

/** The connections of each plugin: address, login and where agents may use it. */
export function Connections({ list, online, admin, open }: { list: Plugin[]; online: boolean; admin: boolean; open: Open }) {
  const [adding, setAdding] = useState<Plugin>();
  return (
    <div className="space-y-4">
      {groups(list).map((g) => (
        <Section key={g.name} flush title={titleOf(g.all[0])} count={g.all.length}
          actions={admin && <Button size="sm" disabled={!online} aria-label={tx("Add a connection of {0}", titleOf(g.all[0]))} onClick={() => setAdding(g.all[0])}><Plus />{tx("Add connection")}</Button>}>
          <Rows rows={g.all} label={tx("Connections of {0}", titleOf(g.all[0]))} open={open} />
        </Section>
      ))}
      {adding && <AddConnection from={adding} onClose={() => setAdding(undefined)} onAdded={(id) => { setAdding(undefined); open(id); }} />}
    </div>
  );
}

function Rows({ rows, label, open }: { rows: Plugin[]; label: string; open: Open }) {
  const where = useWhere();
  return (
    <ul aria-label={label} className="divide-y">
      {rows.map((p) => {
        const missing = missingFields(p).map((f) => f.title || f.name).join(", ");
        return (
          <li key={p.id} className="relative flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-2.5 hover:bg-hover">
            <button type="button" onClick={() => open(p.id)} className="mono min-w-0 basis-56 rounded-sm text-left font-medium [overflow-wrap:anywhere] after:absolute after:inset-0">{p.key}</button>
            <StatusTag status={p.status} />
            <span className="min-w-0 flex-1 basis-64 text-sm text-ink-2 [overflow-wrap:anywhere]">
              {missing ? <><KeyRound aria-hidden className="mr-1 inline size-3.5 text-warn" />{tx("Missing: {0}", missing)}</> : p.status === "APPROVED" ? where(p) : p.reason ? tr(p.reason) : STATUS[p.status].help}
            </span>
          </li>
        );
      })}
    </ul>
  );
}

function AddConnection({ from: p, onClose, onAdded }: { from: Plugin; onClose: () => void; onAdded: Open }) {
  const copy = usePluginAction(copyPlugin);
  const [key, setKey] = useState("");
  const submit = (e: FormEvent) => { e.preventDefault(); copy.mutate({ id: p.id, key: key.trim() }, { onSuccess: (x) => onAdded(x.id) }); };
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()} title={tx("New connection of {0}", titleOf(p))} description={tx("For another environment or system. It has its own address, login and approval.")}
      footer={<><Button onClick={onClose}>{tx("Cancel")}</Button><Button type="submit" form="add-connection" variant="primary" disabled={copy.isPending || !key.trim()}>{copy.isPending ? tx("Adding…") : tx("Add connection")}</Button></>}>
      <form id="add-connection" onSubmit={submit} className="space-y-3">
        <Field label={tx("Name of the connection")} help={tx("Small letters, digits and dashes, for example {0}. Agents see it. The settings of {1} are filled in to start with, without its secrets.", `${p.name}-uat`.slice(0, 40), p.key)}>
          {(a) => <Input {...a} autoFocus className="mono" value={key} maxLength={40} pattern="[a-z0-9][a-z0-9\-]*" required spellCheck={false} autoCapitalize="off" autoComplete="off" onChange={(e) => { copy.reset(); setKey(e.target.value); }} />}
        </Field>
        {copy.error && <Warn alert>{problemText(copy.error)}</Warn>}
      </form>
    </Dialog>
  );
}
