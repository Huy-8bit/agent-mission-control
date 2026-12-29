import { BookOpen, FolderOpen, Plus, RefreshCw, Search, ShieldCheck } from "lucide-react";
import { useState, type FormEvent, type ReactNode } from "react";
import { useMutation } from "@tanstack/react-query";
import { chooseFolder, findSkills, installSkill, setScope, usePluginAction, usePluginDocs, useSkillSearch, type Directory, type Imported, type Plugin } from "@/api/plugins";
import type { Machine } from "@/api/types";
import { Gate } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Segmented, Select, Switch } from "@/components/ui/controls";
import { Field, Input, Textarea } from "@/components/ui/input";
import { Dialog } from "@/components/ui/overlay";
import { lang, tr, tx } from "@/lib/i18n";
import { inFolder, nameOf } from "./machines";
import { StatusTag, Tag, Warn } from "./parts";
import { onEverywhere, useWhere } from "./scopes";
import { issueText, problemText, STATUS } from "./words";

const PAGE = "page";

/** Where a skill comes from, in words. */
export function Origin({ plugin: p, folder }: { plugin: Plugin; folder?: string }) {
  if (folder) return <>{tx("From the plugin folder: {0}", folder)}</>;
  if (p.source === PAGE) return <>{tx("Written here")}</>;
  if (p.source.startsWith("https://github.com/")) return <a href={p.source} target="_blank" rel="noreferrer noopener" className="text-accent hover:underline">{p.source.replace("https://", "")}</a>;
  return <>{tx("From a folder on the machine")}</>;
}

/** Every skill with what a person does with it from day to day. */
export function SkillRows({ rows, machine, admin, read, open }: { rows: Plugin[]; machine: Machine | undefined; admin: boolean; read: (p: Plugin) => void; open: (id: string) => void }) {
  const where = useWhere();
  const save = usePluginAction(setScope);
  return (
    <div className="space-y-2">
      <ul aria-label={tx("Skills")} className="divide-y rounded-xl border bg-surface shadow-card">
        {rows.map((p) => {
          const approved = p.status === "APPROVED", on = onEverywhere(p);
          return (
            <li key={p.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
              <div className="min-w-0 flex-1 basis-72 space-y-0.5 [overflow-wrap:anywhere]">
                <p className="flex flex-wrap items-center gap-2"><button type="button" onClick={() => open(p.id)} className="mono rounded-sm text-left font-semibold hover:underline">{p.key}</button><StatusTag status={p.status} /></p>
                <p className="line-clamp-2 text-sm text-ink-2">{p.manifest.description}</p>
                <p className="text-xs text-ink-3"><Origin plugin={p} folder={inFolder(machine, p)} /> · {approved ? where(p) : p.reason ? tr(p.reason) : STATUS[p.status].help}</p>
              </div>
              <div className="flex items-center gap-2">
                <Button size="sm" aria-label={tx("Read {0}", p.key)} onClick={() => read(p)}><BookOpen />{tx("Read the skill")}</Button>
                {approved
                  ? <Switch aria-label={tx("{0}: on everywhere", p.key)} title={tx("On everywhere")} checked={on} disabled={!admin || save.isPending} onCheckedChange={(v) => save.mutate({ id: p.id, body: { workspace_id: null, project_id: null, enabled: v } })} />
                  : admin && <Button size="sm" variant="primary" aria-label={tx("Approve {0}", p.key)} onClick={() => open(p.id)}><ShieldCheck />{tx("Approve")}</Button>}
              </div>
            </li>
          );
        })}
      </ul>
      {save.error && <Warn alert>{problemText(save.error)}</Warn>}
    </div>
  );
}

type Way = "search" | "github" | "write" | "folder";

export function InstallDialog({ machines, installed, onClose, onOpen }: { machines: Machine[]; installed: Plugin[]; onClose: () => void; onOpen: (p: Plugin) => void }) {
  const connected = machines.filter((m) => m.connected);
  const [picked, setPicked] = useState<string>();
  const [way, setWay] = useState<Way>("search");
  const at = connected.find((m) => m.id === picked) ?? (connected.length === 1 ? connected[0] : undefined);
  const install = usePluginAction(installSkill);
  const folder = usePluginAction(chooseFolder);
  const busy = install.isPending || folder.isPending;
  const clear = () => { install.reset(); folder.reset(); };
  const last = way === "folder" ? folder : install;
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()} className="w-[min(94vw,720px)]" title={tx("Install a skill")} description={tx("It stays off until you read it and approve it on the machine.")}
      footer={(busy || !!last.error || !!last.data) && ( // below the part that scrolls, so that it is always seen
        <div className="w-full">
          {busy
            ? <p role="status" className="text-sm text-ink-2">{way === "folder" ? tx("A window is open on {0}. Choose the folder there. This page waits.", nameOf(at, "")) : tx("Installing…")}</p>
            : <Outcome error={last.error} result={last.data} onOpen={onOpen} />}
        </div>
      )}>
      <div className="space-y-4">
        {connected.length > 1 && (
          <Select label={tx("Machine")} value={at?.id} placeholder={tx("Choose a machine")} disabled={busy} onChange={(id) => { clear(); setPicked(id); }} options={connected.map((m) => ({ value: m.id, label: nameOf(m, m.id) }))} />
        )}
        {!connected.length && <Warn>{tx("No machine is connected. Start the collector, then try again.")}</Warn>}
        <Segmented<Way> label={tx("Where the skill comes from")} value={way} onChange={(v) => { if (!busy) { clear(); setWay(v); } }}
          options={[{ value: "search", label: tx("Search") }, { value: "github", label: tx("From GitHub") }, { value: "write", label: tx("Write one") }, { value: "folder", label: tx("Folder on the machine") }]} />
        {way === "search" && <FromDirectory machine={at} installed={installed} busy={busy} install={(url) => at && install.mutate({ machine_id: at.id, url })} />}
        {way === "github" && <FromGitHub machine={at} installed={installed} busy={busy} install={(url) => at && install.mutate({ machine_id: at.id, url })} />}
        {way === "write" && <WriteForm disabled={!at || busy} onSave={(v) => at && install.mutate({ machine_id: at.id, ...v })} />}
        {way === "folder" && (
          <div className="space-y-2">
            <p className="text-sm text-ink-2">{tx("Choose the folder that has the SKILL.md. A window opens on the machine.")}</p>
            <Button variant="primary" disabled={!at || busy} onClick={() => at && folder.mutate({ machine_id: at.id })}><FolderOpen />{tx("Choose a folder")}</Button>
          </div>
        )}
      </div>
    </Dialog>
  );
}

const isThere = (installed: Plugin[], m: Machine | undefined, name: string) => installed.some((p) => p.machine_id === m?.id && (p.name === name || p.key === name));

const Offers = ({ label, children }: { label: string; children: ReactNode }) => <ul aria-label={label} className="max-h-[40vh] divide-y overflow-y-auto rounded-md border">{children}</ul>;

/** One skill that can be installed. */
function Offer({ name, from, description, problem, there, disabled, install }: { name: string; from?: ReactNode; description?: string | null; problem?: string | null; there: boolean; disabled: boolean; install: () => void }) {
  return (
    <li className="flex flex-wrap items-center gap-3 px-3 py-2">
      <div className="min-w-0 flex-1 basis-60 [overflow-wrap:anywhere]">
        <p className="mono font-medium">{name}</p>
        {description && <p className="line-clamp-2 text-sm text-ink-2">{description}</p>}
        {from && <p className="text-xs text-ink-3">{from}</p>}
        {problem && <p className="text-sm text-warn">{tr(problem)}</p>}
      </div>
      {there ? <Tag>{tx("Installed")}</Tag> : <Button size="sm" disabled={disabled || !!problem} aria-label={tx("Install {0}", name)} onClick={install}><Plus />{tx("Install")}</Button>}
    </li>
  );
}

const Trust = () => <p className="text-sm text-ink-2">{tx("Somebody else wrote these texts, and your agents will follow them. Install only what you trust.")}</p>;

function FromDirectory({ machine, installed, busy, install }: { machine: Machine | undefined; installed: Plugin[]; busy: boolean; install: (url: string) => void }) {
  const [directory, setDirectory] = useState<Directory>("skills.sh");
  const [words, setWords] = useState(""), [query, setQuery] = useState("");
  const q = useSkillSearch(directory, query);
  const submit = (e: FormEvent) => { e.preventDefault(); if (q.error && query === words.trim()) void q.refetch(); setQuery(words.trim()); };
  return (
    <div className="space-y-3">
      <Segmented<Directory> label={tx("Directory of skills")} value={directory} onChange={setDirectory} options={[{ value: "skills.sh", label: "skills.sh" }, { value: "skillsmp", label: "SkillsMP" }]} />
      <form onSubmit={submit} className="flex flex-wrap items-end gap-2">
        <Field label={tx("What the skill is about")} help={directory === "skillsmp" ? tx("Your words are sent to SkillsMP. It allows 50 searches a day.") : tx("Your words are sent to skills.sh.")} className="flex-1 basis-80">
          {(a) => <Input {...a} autoFocus required minLength={2} maxLength={200} value={words} onChange={(e) => setWords(e.target.value)} />}
        </Field>
        <Button type="submit" className="mb-5" disabled={q.isFetching || words.trim().length < 2}><Search />{q.isFetching ? tx("Searching…") : tx("Find skills")}</Button>
      </form>
      {q.error && <Warn alert>{problemText(q.error)}</Warn>}
      {q.data && !q.data.length && <p role="status" className="text-sm text-ink-2">{tx("Nothing was found. Try other words, best in English.")}</p>}
      {!!q.data?.length && (
        <>
          <Trust />
          <Offers label={tx("Skills that were found")}>
            {q.data.map((x) => (
              <Offer key={x.url} name={x.name} description={x.description} there={isThere(installed, machine, x.name)} disabled={!machine || busy} install={() => install(x.url)}
                from={<>
                  {x.page ? <a href={x.page} target="_blank" rel="noreferrer noopener" className="text-accent hover:underline">{x.repository}</a> : x.repository}
                  {x.installs !== null && <> · {tx("{0} installs", x.installs.toLocaleString(lang))}</>}
                  {x.stars !== null && <> · {tx("{0} stars on GitHub", x.stars.toLocaleString(lang))}</>}
                </>} />
            ))}
          </Offers>
        </>
      )}
    </div>
  );
}

function FromGitHub({ machine, installed, busy, install }: { machine: Machine | undefined; installed: Plugin[]; busy: boolean; install: (url: string) => void }) {
  const [url, setUrl] = useState("");
  const find = useMutation({ mutationFn: findSkills, networkMode: "always" });
  const submit = (e: FormEvent) => { e.preventDefault(); find.mutate(url.trim()); };
  return (
    <div className="space-y-3">
      <form onSubmit={submit} className="flex flex-wrap items-end gap-2">
        <Field label={tx("Address on GitHub")} help={tx("A public repository, or one folder of it, such as https://github.com/anthropics/skills")} className="flex-1 basis-80">
          {(a) => <Input {...a} autoFocus required value={url} spellCheck={false} autoCapitalize="off" autoComplete="off" onChange={(e) => { find.reset(); setUrl(e.target.value); }} />}
        </Field>
        <Button type="submit" className="mb-5" disabled={find.isPending || !url.trim()}><Search />{find.isPending ? tx("Looking…") : tx("Find skills")}</Button>
      </form>
      {find.error && <Warn alert>{problemText(find.error)}</Warn>}
      {find.data && !find.data.items.length && <p role="status" className="text-sm text-ink-2">{tx("There is no SKILL.md at this address.")}</p>}
      {!!find.data?.items.length && (
        <>
          <Trust />
          <Offers label={tx("Skills at this address")}>
            {find.data.items.map((x) => <Offer key={x.url} name={x.name} description={x.description} problem={x.problem} there={isThere(installed, machine, x.name)} disabled={!machine || busy} install={() => install(x.url)} />)}
          </Offers>
          {find.data.truncated && <p className="text-sm text-ink-3">{tx("There are more. Give the address of a folder to see its skills.")}</p>}
        </>
      )}
    </div>
  );
}

function WriteForm({ disabled, onSave }: { disabled: boolean; onSave: (v: { name: string; description: string; text: string }) => void }) {
  const [name, setName] = useState(""), [description, setDescription] = useState(""), [text, setText] = useState("");
  const whole = text.trimStart().startsWith("---"); // a pasted SKILL.md with its own head
  const submit = (e: FormEvent) => { e.preventDefault(); onSave({ name: name.trim(), description: description.trim(), text: whole ? text.trimStart() : text }); };
  return (
    <form onSubmit={submit} className="space-y-3">
      {!whole && (
        <>
          <Field label={tx("Name")} required help={tx("Small letters, digits and dashes.")}>
            {(a) => <Input {...a} required className="mono" maxLength={40} pattern="[a-z0-9][a-z0-9\-]*" spellCheck={false} autoCapitalize="off" autoComplete="off" value={name} onChange={(e) => setName(e.target.value)} />}
          </Field>
          <Field label={tx("When to use it")} required help={tx("One or two sentences. By this an agent decides whether to open the skill.")}>
            {(a) => <Textarea {...a} required rows={2} maxLength={1000} value={description} onChange={(e) => setDescription(e.target.value)} />}
          </Field>
        </>
      )}
      <Field label={tx("What the agent shall do")} required help={whole ? tx("The name and the description come from the head of this text.") : tx("Markdown. You can also paste a whole SKILL.md.")}>
        {(a) => <Textarea {...a} required rows={12} className="mono text-sm" spellCheck={false} value={text} onChange={(e) => setText(e.target.value)} />}
      </Field>
      <Button type="submit" variant="primary" disabled={disabled}><Plus />{tx("Install")}</Button>
    </form>
  );
}

function Outcome({ error, result: r, onOpen }: { error: unknown; result: Imported | undefined; onOpen?: (p: Plugin) => void }) {
  if (error) return <Warn alert>{error instanceof Error && "code" in error && error.code === "key_taken" ? tx("A plugin or skill with this name is installed already. Open it in the list to change it.") : problemText(error)}</Warn>;
  if (!r) return null;
  const p = r.plugin;
  if (r.cancelled) return <p role="status" className="text-sm text-ink-2">{tx("No folder was chosen. Nothing changed.")}</p>;
  if (!p) {
    return (
      <Warn alert>
        <p className="font-medium">{tx("It was not installed:")}</p>
        <ul className="list-disc pl-4">{r.issues.map((x, i) => <li key={i}>{issueText(x.code)}{x.path && <> (<code className="mono">{x.path}</code>)</>}: {tr(x.message)}</li>)}</ul>
      </Warn>
    );
  }
  if (r.same) return <p role="status" className="text-sm text-ok">{tx("This is the newest version already. Nothing changed.")}</p>;
  return (
    <div role="status" className="flex flex-wrap items-center gap-3 rounded-md bg-ok-soft px-3 py-2 text-sm">
      <span className="min-w-0 flex-1">{tx("“{0}” is installed. It waits for your approval.", p.key)}</span>
      {onOpen && <Button size="sm" variant="primary" onClick={() => onOpen(p)}><ShieldCheck />{tx("Read and approve")}</Button>}
    </div>
  );
}

/** A new version, from where this one came from. */
export function Renew({ plugin: p, folder, online }: { plugin: Plugin; folder?: string; online: boolean }) {
  const [editing, setEditing] = useState(false);
  const install = usePluginAction(installSkill);
  const choose = usePluginAction(chooseFolder);
  const where = { machine_id: p.machine_id, replace: p.id };
  const written = p.source === PAGE, github = p.source.startsWith("https://");
  const busy = install.isPending || choose.isPending;
  if (folder) return <p className="text-sm text-ink-2">{tx("Its files are in the folder {0} of the plugin folder. Change them there, then press Look again on the page Plugins & skills.", folder)}</p>;
  return (
    <div className="space-y-2">
      <p className="text-sm text-ink-2">{tx("A new version needs your approval again.")}</p>
      {written && <Button disabled={!online || busy} onClick={() => setEditing(true)}><BookOpen />{tx("Edit the text")}</Button>}
      {github && <Button disabled={!online || busy} onClick={() => install.mutate({ ...where, url: p.source })}><RefreshCw />{busy ? tx("Looking…") : tx("Get the newest version")}</Button>}
      {!written && !github && <Button disabled={!online || busy} onClick={() => choose.mutate(where)}><FolderOpen />{tx("Take the folder again")}</Button>}
      {!editing && <Outcome error={install.error ?? choose.error} result={install.data ?? choose.data} />}
      {editing && <EditDialog plugin={p} busy={busy} error={install.error} result={install.data} onClose={() => setEditing(false)}
        onSave={(text) => install.mutate({ ...where, text }, { onSuccess: (r) => r.plugin && setEditing(false) })} />}
    </div>
  );
}

function EditDialog({ plugin: p, busy, error, result, onClose, onSave }: { plugin: Plugin; busy: boolean; error: unknown; result: Imported | undefined; onClose: () => void; onSave: (text: string) => void }) {
  const q = usePluginDocs(p.id, p.digest);
  const [text, setText] = useState<string>();
  const old = q.data?.find((d) => d.path === "SKILL.md")?.text;
  const now = text ?? old ?? "";
  return (
    <Dialog open onOpenChange={(v) => !v && !busy && onClose()} className="w-[min(94vw,860px)]" title={tx("Edit {0}", p.key)} description={tx("After saving it stays off until you approve it again.")}
      footer={<><Button disabled={busy} onClick={onClose}>{tx("Cancel")}</Button><Button variant="primary" disabled={busy || old === undefined || now === old || !now.trim()} onClick={() => onSave(now)}>{busy ? tx("Saving…") : tx("Save")}</Button></>}>
      <div className="space-y-3">
        {q.error && !q.data ? <Warn alert>{problemText(q.error)}</Warn> : (
          <Gate q={q}>
            {() => (
              <Field label="SKILL.md" help={tx("Keep the head between the two lines of ---. The name in it must stay; the description says when an agent uses the skill.")}>
                {(a) => <Textarea {...a} rows={20} className="mono text-sm" spellCheck={false} value={now} onChange={(e) => setText(e.target.value)} />}
              </Field>
            )}
          </Gate>
        )}
        <Outcome error={error} result={result} />
      </div>
    </Dialog>
  );
}
