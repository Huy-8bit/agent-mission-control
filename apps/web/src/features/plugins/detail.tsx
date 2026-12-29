import { ArrowLeft, BookOpen, FlaskConical, ShieldCheck, Trash2 } from "lucide-react";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { approvePlugin, patchPlugin, removePlugin, testPlugin, usePluginAction, type Plugin } from "@/api/plugins";
import { CopyText, Disclosure, Section } from "@/components/layout";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/controls";
import { Field, Input } from "@/components/ui/input";
import { ConfirmDialog } from "@/components/ui/overlay";
import { lang, tr, tx } from "@/lib/i18n";
import { ConfigForm, emptyDraft, isDirty, missingFields, type Draft } from "./config-form";
import { Guide } from "./guide";
import { Declared, differences } from "./manifest";
import { StatusTag, ToolTag, Warn } from "./parts";
import { Scopes } from "./scopes";
import { Origin, Renew } from "./skills";
import { approveCommand, isSkill, problemText, STATUS, titleOf } from "./words";

/** One connection, or one skill, in the order in which it is set up. */
export function ConnectionDetail({ plugin: p, machine, online, folder, admin, onBack }: { plugin: Plugin; machine: string; online: boolean; folder?: string; admin: boolean; onBack: () => void }) {
  const [draft, setDraft] = useState<Draft>(emptyDraft);
  const [picked, setPicked] = useState<string[] | null>(null);
  const [guide, setGuide] = useState(false);
  const [removing, setRemoving] = useState(false);
  const approve = usePluginAction(approvePlugin);
  const test = usePluginAction(testPlugin);
  const remove = usePluginAction(removePlugin);
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => heading.current?.focus(), []);
  // Another version: what was typed, ticked and answered belongs to the old one.
  const [seen, setSeen] = useState(p.digest);
  if (seen !== p.digest) {
    setSeen(p.digest);
    setDraft(emptyDraft);
    setPicked(null);
  }
  const { reset: forgetApproval } = approve;
  const { reset: forgetTest } = test;
  useEffect(() => { forgetApproval(); forgetTest(); }, [p.digest, forgetApproval, forgetTest]);

  const m = p.manifest;
  const readOnly = m.tools.filter((t) => t.read_only).map((t) => t.name);
  const allow = (picked ?? p.allow).filter((n) => readOnly.includes(n));
  const allowChanged = [...allow].sort().join() !== p.allow.filter((n) => readOnly.includes(n)).sort().join();
  const missing = missingFields(p);
  const approvable = p.status === "PENDING" || p.status === "NEEDS_CONFIG" || (p.status === "APPROVED" && allowChanged);
  const blocked = !online ? tx("The machine is offline") : missing.length || p.status === "NEEDS_CONFIG" ? tx("Fill in and save first: {0}", missing.map((f) => f.title || f.name).join(", ") || tx("the required settings")) : isDirty(p, draft) ? tx("Save or discard the settings first.") : "";
  const diff = p.approved_manifest && p.status !== "APPROVED" ? differences(p.approved_manifest, m) : [];
  const code = approve.error && "code" in approve.error ? approve.error.code : "";
  const skill = isSkill(p);
  const steps = [...(m.user_config.length ? ["settings"] : []), "approval", "where"];
  const step = (id: string, title: string) => `${steps.indexOf(id) + 1}. ${title}`;

  return (
    <div className="max-w-[960px] space-y-4">
      <Button variant="ghost" size="sm" onClick={onBack}><ArrowLeft />{skill ? tx("All skills") : tx("All connections")}</Button>
      <div className="flex flex-wrap items-start gap-3">
        <div className="min-w-0 flex-1 basis-80 space-y-1">
          <h2 ref={heading} tabIndex={-1} className="flex flex-wrap items-center gap-2 text-lg font-semibold outline-none [overflow-wrap:anywhere]"><span className="mono">{p.key}</span><StatusTag status={p.status} /></h2>
          <p className="text-sm text-ink-3 [overflow-wrap:anywhere]">{titleOf(p)} {p.version} · {tx("on {0}", machine)}{skill && <> · <Origin plugin={p} folder={folder} /></>}</p>
          <p className="text-ink-2 [overflow-wrap:anywhere]">{m.description}</p>
          <p className="text-sm">{STATUS[p.status].help}{p.reason && <span className="text-ink-2"> {tr(p.reason)}</span>}</p>
        </div>
        <Button onClick={() => setGuide(true)}><BookOpen />{skill ? tx("Read the skill") : tx("Guide")}</Button>
      </div>
      {!online && <Warn>{tx("This machine is offline. What is shown is what it last reported. A change needs it connected.")}</Warn>}
      {!admin && <Warn>{tx("Changing a plugin needs an administrator.")}</Warn>}
      {m.user_config.length > 0 && admin && (
        <Section title={step("settings", tx("Settings"))}><ConfigForm key={p.digest} plugin={p} online={online} draft={draft} setDraft={setDraft} /></Section>
      )}
      <Section title={step("approval", tx("Approval"))}>
        <div className="space-y-3 text-sm">
          {diff.length > 0 && (
            <div>
              <h3 className="font-medium">{tx("Changed since your last approval")}</h3>
              <ul className="list-disc space-y-1 pl-5 [overflow-wrap:anywhere]">{diff.map((d) => <li key={d}>{d}</li>)}</ul>
            </div>
          )}
          {!skill && (
            <div className="space-y-2">
              <p className="text-ink-2">{tx("Tick a tool to let agents use it without asking. Only tools that the author calls read-only can be ticked. Nobody checked that claim.")}</p>
              <ul aria-label={tx("Tools")} className="max-h-[40vh] divide-y overflow-y-auto rounded-md border">
                {m.tools.map((t) => (
                  <li key={t.name} className="flex items-start gap-2.5 px-3 py-2">
                    <Checkbox className="mt-0.5" aria-label={tx("Run {0} without asking", t.name)} disabled={!admin || !t.read_only} checked={allow.includes(t.name)}
                      onCheckedChange={(v) => { approve.reset(); setPicked(v === true ? [...allow, t.name] : allow.filter((x) => x !== t.name)); }} />
                    <div className="min-w-0 [overflow-wrap:anywhere]">
                      <p className="flex flex-wrap items-center gap-2"><code className="mono font-medium">{t.name}</code><ToolTag readOnly={t.read_only} /></p>
                      <p className="text-ink-2">{t.description}</p>
                    </div>
                  </li>
                ))}
              </ul>
            </div>
          )}
          {!approvable ? <p className="text-ink-2">{p.status === "CHANGED" ? tx("The files must be right before you can approve.") : tx("This version is approved.")}</p> : admin && (
            <>
              <p>{skill
                ? tx("Approving lets your agents follow this text and use the files beside it. Read it first. A window on {0} asks for the final yes. This page alone approves nothing.", machine)
                : tx("Approving lets this code run on {0} with your rights. A window on that machine shows what it declares and asks for the final yes. This page alone approves nothing.", machine)}</p>
              {allowChanged && p.status === "APPROVED" && <p className="text-warn">{tx("The choice of tools that run without asking counts after you approve again.")}</p>}
              <Button variant="primary" disabled={!!blocked || approve.isPending} onClick={() => approve.mutate({ id: p.id, body: { digest: p.digest, allow, language: lang } })}><ShieldCheck />{approve.isPending ? tx("Waiting for your answer…") : tx("Approve")}</Button>
              {blocked && <p className="text-ink-3">{blocked}</p>}
            </>
          )}
          {approve.isPending && <p role="status">{tx("A window is open on {0}. Press “Allow the plugin” there within three minutes. If there is much to read, more windows follow, and each one needs your yes.", machine)}</p>}
          {approve.error && (
            <Warn alert>
              <p>{problemText(approve.error)}</p>
              {(code === "no_window" || code === "declined") && <p className="mt-1">{tx("You can also approve in a terminal on that machine:")} <CopyText text={approveCommand(p)} label={tx("Copy")} /></p>}
            </Warn>
          )}
        </div>
      </Section>
      <Section title={step("where", tx("Where it is on"))}><Scopes plugin={p} admin={admin} /></Section>
      {skill && admin && <Section title={tx("Change or update")}><Renew plugin={p} folder={folder} online={online} /></Section>}
      <Disclosure summary={skill ? tx("More: remove") : tx("More: what it declares, test, rename, remove")}>
        <div className="space-y-5 rounded-xl border bg-surface p-4 shadow-card">
          {!skill && (
            <div className="space-y-2">
              <p className="text-sm text-ink-2">{tx("This is what the author says. It is information, not a sandbox: the code runs with your rights on the machine.")}</p>
              <Declared manifest={m} />
              <p className="text-sm text-ink-2">{tx("In the tool list of a role, write the name as {0}.", `mcp__amc-plugin-${p.key}__${m.tools[0]?.name ?? "TOOL"}`)}</p>
            </div>
          )}
          {admin && !skill && (
            <div className="space-y-2">
              <Button disabled={!online || p.status !== "APPROVED" || test.isPending} onClick={() => test.mutate(p.id)}><FlaskConical />{test.isPending ? tx("Testing…") : tx("Test")}</Button>
              <p className="text-sm text-ink-3">{tx("The test starts the tool server once and compares its tools with the declared ones. It calls no tool. It needs an approved plugin.")}</p>
              {test.error && <Warn alert>{problemText(test.error)}</Warn>}
              {test.data && (test.data.error
                ? <Warn alert>{tx("The tool server did not start: {0}", tr(test.data.error))}</Warn>
                : (
                  <div role="status" className="space-y-1 text-sm [overflow-wrap:anywhere]">
                    <p>{tx("The server offers: {0}", test.data.tools.join(", ") || tx("no tools"))}</p>
                    {test.data.undeclared.length > 0 && <p className="text-warn">{tx("Offered but not declared: {0}", test.data.undeclared.join(", "))}</p>}
                    {test.data.missing.length > 0 && <p className="text-warn">{tx("Declared but not offered: {0}", test.data.missing.join(", "))}</p>}
                    {!test.data.undeclared.length && !test.data.missing.length && <p className="text-ok">{tx("The tools match what is declared.")}</p>}
                  </div>
                ))}
            </div>
          )}
          {admin && !skill && <Rename plugin={p} online={online} />}
          {admin && (
            <div className="space-y-2">
              <Button variant="danger" disabled={!online || remove.isPending} onClick={() => setRemoving(true)}><Trash2 />{tx("Remove")}</Button>
              {remove.error && <Warn alert>{problemText(remove.error)}</Warn>}
            </div>
          )}
        </div>
      </Disclosure>
      {guide && <Guide plugin={p} onClose={() => setGuide(false)} />}
      <ConfirmDialog open={removing} onOpenChange={setRemoving} title={tx("Remove “{0}”?", p.key)} confirmLabel={tx("Remove it")} danger
        onConfirm={() => { setRemoving(false); remove.mutate(p.id, { onSuccess: onBack }); }}>
        {!skill
          ? tx("Its settings and secrets are deleted from {0}. This cannot be undone. While its folder is in the plugin folder, an empty one takes the place of the last connection. To be rid of a plugin or skill, delete its folder there first.", machine)
          : folder
            ? tx("It comes from the folder {0} of the plugin folder and would be installed again from there. Delete that folder first.", folder)
            : tx("Its files are deleted from {0}, and agents no longer get it. This cannot be undone.", machine)}
      </ConfirmDialog>
    </div>
  );
}

/** The name under which agents see the tools of this connection. */
function Rename({ plugin: p, online }: { plugin: Plugin; online: boolean }) {
  const rename = usePluginAction((key: string) => patchPlugin(p.id, { key }));
  const [key, setKey] = useState(p.key);
  const submit = (e: FormEvent) => { e.preventDefault(); rename.mutate(key.trim()); };
  return (
    <form onSubmit={submit} className="flex flex-wrap items-end gap-2">
      <Field label={tx("Name of the connection")} help={tx("Small letters, digits and dashes. Agents see the tools under this name.")} className="max-w-96 flex-1 basis-64">
        {(a) => <Input {...a} className="mono" value={key} maxLength={40} pattern="[a-z0-9][a-z0-9\-]*" required spellCheck={false} autoCapitalize="off" autoComplete="off" onChange={(e) => { rename.reset(); setKey(e.target.value); }} />}
      </Field>
      <Button type="submit" disabled={!online || rename.isPending || key.trim() === p.key}>{tx("Rename")}</Button>
      {rename.error && <Warn alert className="basis-full">{problemText(rename.error)}</Warn>}
    </form>
  );
}
