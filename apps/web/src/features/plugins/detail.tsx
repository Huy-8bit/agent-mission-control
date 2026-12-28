import { ArrowLeft, FlaskConical, RefreshCw, ShieldCheck, Trash2 } from "lucide-react";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { approvePlugin, patchPlugin, removePlugin, testPlugin, usePluginAction, type Plugin } from "@/api/plugins";
import { CopyText, Section } from "@/components/layout";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/controls";
import { Field, Input } from "@/components/ui/input";
import { ConfirmDialog } from "@/components/ui/overlay";
import { lang, tr, tx } from "@/lib/i18n";
import { AddDialog } from "./add-dialog";
import { ConfigForm, emptyDraft, isDirty, missingFields, type Draft } from "./config-form";
import { Declared, differences } from "./manifest";
import { StatusTag, Tag, Warn } from "./parts";
import { Scopes } from "./scopes";
import { approveCommand, problemText, STATUS } from "./words";

export function PluginDetail({ plugin: p, machine, online, admin, onBack, onOpen }: { plugin: Plugin; machine: string; online: boolean; admin: boolean; onBack: () => void; onOpen: (id: string) => void }) {
  const [draft, setDraft] = useState<Draft>(emptyDraft);
  const [picked, setPicked] = useState<string[] | null>(null);
  const [updating, setUpdating] = useState(false);
  const [removing, setRemoving] = useState(false);
  const approve = usePluginAction(approvePlugin);
  const test = usePluginAction(testPlugin);
  const remove = usePluginAction(removePlugin);
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => heading.current?.focus(), []);
  // Another version: what was typed, ticked and answered belongs to the old one. The dialog of
  // an update stays, as it shows the result of exactly this change.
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
  const title = m.display_name || p.name;

  return (
    <div className="space-y-4">
      <Button variant="ghost" size="sm" onClick={onBack}><ArrowLeft />{tx("All plugins")}</Button>
      <div className="space-y-1">
        <h2 ref={heading} tabIndex={-1} className="flex flex-wrap items-center gap-2 text-lg font-semibold outline-none [overflow-wrap:anywhere]">{title} <span className="mono text-sm font-normal text-ink-3">{p.version}</span><StatusTag status={p.status} /></h2>
        <p className="max-w-[90ch] text-ink-2 [overflow-wrap:anywhere]">{m.description}</p>
        <p className="text-sm text-ink-3 [overflow-wrap:anywhere]">{tx("on {0}", machine)} · {tx("tool server name {0}", p.key)}</p>
        <p className="text-sm">{STATUS[p.status].help}{p.reason && <span className="text-ink-2"> {tr(p.reason)}</span>}</p>
      </div>
      {!online && <Warn>{tx("This machine is offline. What is shown is what it last reported. Settings, approval, test, update and removal need it connected.")}</Warn>}
      {diff.length > 0 && (
        <Section title={tx("Changed since your last approval")}>
          <ul className="list-disc space-y-1 pl-5 text-sm [overflow-wrap:anywhere]">{diff.map((d) => <li key={d}>{d}</li>)}</ul>
        </Section>
      )}
      <div className="grid items-start gap-4 @min-[1100px]:grid-cols-2">
        <div className="min-w-0 space-y-4">
          <Section title={tx("Settings")}>
            {admin ? <ConfigForm key={p.digest} plugin={p} online={online} draft={draft} setDraft={setDraft} /> : <p className="text-sm text-ink-3">{tx("Changing a plugin needs an administrator.")}</p>}
          </Section>
          <Section title={tx("What it declares")}>
            <Warn className="mb-3">{tx("This is what the author says. It is information, not a sandbox: the code runs with your rights on the machine.")}</Warn>
            <Declared manifest={m} />
          </Section>
        </div>
        <div className="min-w-0 space-y-4">
          <Section title={tx("Tools")} count={m.tools.length}>
            <p className="mb-2 text-sm text-ink-2">{tx("Tick a tool to let agents use it without asking. Only tools that the author calls read-only can be ticked. Nobody checked that claim.")} {tx("In the tool list of a role, write the name as {0}.", `mcp__amc-plugin-${p.key}__${m.tools[0]?.name ?? "TOOL"}`)}</p>
            <ul aria-label={tx("Tools")} className="max-h-[50vh] divide-y overflow-y-auto rounded-md border">
              {m.tools.map((t) => (
                <li key={t.name} className="flex items-start gap-2.5 px-3 py-2">
                  <Checkbox className="mt-0.5" aria-label={tx("Run {0} without asking", t.name)} disabled={!admin || !t.read_only} checked={allow.includes(t.name)}
                    onCheckedChange={(v) => { approve.reset(); setPicked(v === true ? [...allow, t.name] : allow.filter((x) => x !== t.name)); }} />
                  <div className="min-w-0 [overflow-wrap:anywhere]">
                    <p className="flex flex-wrap items-center gap-2"><code className="mono font-medium">{t.name}</code><Tag className={t.read_only ? undefined : "bg-warn-soft"}>{t.read_only ? tx("Read-only (author's claim)") : tx("Can change things")}</Tag></p>
                    <p className="text-sm text-ink-2">{t.description}</p>
                  </div>
                </li>
              ))}
            </ul>
          </Section>
          {admin && (
            <Section title={tx("Approval")}>
              <div className="space-y-2 text-sm">
                {approvable ? (
                  <>
                    <p>{tx("Approving lets this code run on {0} with your rights. A window on that machine shows what it declares and asks for the final yes. This page alone approves nothing.", machine)}</p>
                    {allowChanged && p.status === "APPROVED" && <p className="text-warn">{tx("The choice of tools that run without asking counts after you approve again.")}</p>}
                    <Button variant="primary" disabled={!!blocked || approve.isPending} onClick={() => approve.mutate({ id: p.id, body: { digest: p.digest, allow, language: lang } })}><ShieldCheck />{approve.isPending ? tx("Waiting for your answer…") : tx("Approve")}</Button>
                    {blocked && <p className="text-ink-3">{blocked}</p>}
                  </>
                ) : <p className="text-ink-2">{p.status === "CHANGED" ? tx("Import the plugin again before approving it.") : tx("This version is approved.")}</p>}
                {approve.isPending && <p role="status">{tx("A window is open on {0}. Press “Allow the plugin” there within three minutes. If there is much to read, more windows follow, and each one needs your yes.", machine)}</p>}
                {approve.error && (
                  <Warn alert>
                    <p>{problemText(approve.error)}</p>
                    {(code === "no_window" || code === "declined") && <p className="mt-1">{tx("You can also approve in a terminal on that machine:")} <CopyText text={approveCommand(p)} label={tx("Copy")} /></p>}
                  </Warn>
                )}
              </div>
            </Section>
          )}
          <Section title={tx("Where it is on")}><Scopes plugin={p} admin={admin} /></Section>
        </div>
      </div>
      {admin && (
        <Section title={tx("Maintain")}>
          <div className="space-y-3">
            <div className="flex flex-wrap gap-2">
              <Button disabled={!online || p.status !== "APPROVED" || test.isPending} onClick={() => test.mutate(p.id)}><FlaskConical />{test.isPending ? tx("Testing…") : tx("Test")}</Button>
              <Button disabled={!online} onClick={() => setUpdating(true)}><RefreshCw />{tx("Update")}</Button>
              <Button variant="danger" disabled={!online || remove.isPending} onClick={() => setRemoving(true)}><Trash2 />{tx("Remove")}</Button>
            </div>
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
            {remove.error && <Warn alert>{problemText(remove.error)}</Warn>}
            <Rename plugin={p} online={online} />
          </div>
        </Section>
      )}
      {updating && <AddDialog replace={p} onClose={() => setUpdating(false)} onOpen={(id) => { setUpdating(false); onOpen(id); }} />}
      <ConfirmDialog open={removing} onOpenChange={setRemoving} title={tx("Remove “{0}”?", p.key)} confirmLabel={tx("Remove plugin")} danger
        onConfirm={() => { setRemoving(false); remove.mutate(p.id, { onSuccess: onBack }); }}>
        {tx("Its files, settings and secrets are deleted from {0}. This cannot be undone.", machine)}
      </ConfirmDialog>
    </div>
  );
}

/** Another name makes room for a second copy with other settings. */
function Rename({ plugin: p, online }: { plugin: Plugin; online: boolean }) {
  const rename = usePluginAction((key: string) => patchPlugin(p.id, { key }));
  const [key, setKey] = useState(p.key);
  const submit = (e: FormEvent) => { e.preventDefault(); rename.mutate(key.trim()); };
  return (
    <form onSubmit={submit} className="flex flex-wrap items-end gap-2">
      <Field label={tx("Tool server name")} help={tx("Small letters, digits and dashes. To have a second copy with other settings, rename this one and add the plugin again.")} className="max-w-96 flex-1 basis-64">
        {(a) => <Input {...a} className="mono" value={key} maxLength={40} pattern="[a-z0-9][a-z0-9\-]*" required spellCheck={false} autoCapitalize="off" autoComplete="off" onChange={(e) => { rename.reset(); setKey(e.target.value); }} />}
      </Field>
      <Button type="submit" disabled={!online || rename.isPending || key.trim() === p.key}>{tx("Rename")}</Button>
      {rename.error && <Warn alert className="basis-full">{problemText(rename.error)}</Warn>}
    </form>
  );
}
