import { useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { patchPlugin, type ConfigField, type ConfigValues, type Plugin } from "@/api/plugins";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/controls";
import { Field, Input } from "@/components/ui/input";
import { ChooseFolder } from "@/features/tasks/exec-fields";
import { tx } from "@/lib/i18n";
import { Tag, Warn } from "./parts";
import { problemText } from "./words";

/** What was typed. A field that is not in here keeps its stored value. */
export type Draft = { values: Record<string, string>; secrets: Record<string, string | null> };
export const emptyDraft: Draft = { values: {}, secrets: {} };

const stored = (p: Plugin, name: string) => (p.config[name] === undefined ? "" : String(p.config[name]));
const changed = (p: Plugin, d: Draft) => Object.entries(d.values).some(([k, v]) => v !== stored(p, k));
export const isDirty = (p: Plugin, d: Draft) => changed(p, d) || Object.values(d.secrets).some((v) => v !== "");

/** The whole configuration, as the server replaces it. */
function toConfig(p: Plugin, d: Draft): ConfigValues {
  const out: ConfigValues = {};
  for (const f of p.manifest.user_config) {
    if (f.sensitive) continue;
    const v = d.values[f.name] ?? stored(p, f.name);
    if (v === "") continue;
    out[f.name] = f.type === "number" ? Number(v) : f.type === "boolean" ? v === "true" : v;
  }
  return out;
}

export const missingFields = (p: Plugin) => p.manifest.user_config.filter((f) => f.required && (f.sensitive ? !p.secrets.some((s) => s.name === f.name && s.set) : p.config[f.name] === undefined && f.default === undefined));

export function ConfigForm({ plugin: p, online, draft, setDraft }: { plugin: Plugin; online: boolean; draft: Draft; setDraft: (d: Draft) => void }) {
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [saved, setSaved] = useState(false);
  const fields = p.manifest.user_config;
  const edit = (d: Draft) => { setSaved(false); setError(null); setDraft(d); };
  const set = (name: string, v: string) => edit({ ...draft, values: { ...draft.values, [name]: v } });
  const secret = (name: string, v: string | null | undefined) => {
    const { [name]: _, ...secrets } = draft.secrets;
    if (v !== undefined) secrets[name] = v;
    edit({ ...draft, secrets });
  };
  const save = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const secrets = Object.fromEntries(Object.entries(draft.secrets).filter(([, v]) => v !== ""));
    try {
      await patchPlugin(p.id, { ...(changed(p, draft) ? { config: toConfig(p, draft) } : {}), ...(Object.keys(secrets).length ? { secrets } : {}) });
      await qc.invalidateQueries({ queryKey: ["plugins"] });
      setDraft(emptyDraft);
      setSaved(true);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };
  if (!fields.length) return <p className="text-sm text-ink-3">{tx("This plugin has nothing to set.")}</p>;
  return (
    <form onSubmit={(e) => void save(e)} autoComplete="off" className="space-y-4">
      {fields.map((f) => f.sensitive
        ? <SecretField key={f.name} field={f} set={p.secrets.some((s) => s.name === f.name && s.set)} value={draft.secrets[f.name]} onChange={(v) => secret(f.name, v)} />
        : <PlainField key={f.name} field={f} machine={p.machine_id} online={online} value={draft.values[f.name] ?? stored(p, f.name)} onChange={(v) => set(f.name, v)} />)}
      {changed(p, draft) && p.status === "APPROVED" && <Warn>{tx("Saving these settings takes the approval away. The plugin stops until you approve it again. A change of a secret alone keeps the approval.")}</Warn>}
      {!!error && <Warn alert>{problemText(error)}</Warn>}
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" variant="primary" disabled={busy || !online || !isDirty(p, draft)}>{busy ? tx("Saving…") : tx("Save settings")}</Button>
        {isDirty(p, draft) && !busy && <Button onClick={() => edit(emptyDraft)}>{tx("Discard")}</Button>}
        {saved && <span role="status" className="text-sm text-ok">{tx("Saved.")}</span>}
      </div>
    </form>
  );
}

const label = (f: ConfigField) => f.title || f.name;

function PlainField({ field: f, value, onChange, machine, online }: { field: ConfigField; value: string; onChange: (v: string) => void; machine: string; online: boolean }) {
  const fallback = f.default === undefined ? undefined : tx("Default: {0}", typeof f.default === "boolean" ? (f.default ? tx("Yes") : tx("No")) : String(f.default));
  const help = [f.description, fallback].filter(Boolean).join(" · ");
  const choices = f.type === "boolean" ? [{ value: "true", label: tx("Yes") }, { value: "false", label: tx("No") }] : f.options?.map((o) => ({ value: o, label: o }));
  return (
    <Field label={label(f)} help={help} required={f.required}>
      {(a) => choices ? (
        <Select {...a} label={label(f)} value={value || undefined} clearable={!f.required || f.default !== undefined} placeholder={fallback ?? tx("Not set")} onChange={(v) => onChange(v ?? "")} options={choices} />
      ) : (
        <div className="flex flex-wrap items-center gap-2">
          <Input {...a} className="min-w-0 flex-1 basis-48" type={f.type === "number" ? "number" : "text"} step="any" min={f.min} max={f.max} value={value} required={f.required && f.default === undefined}
            placeholder={f.type === "directory" || f.type === "file" ? tx("Full path on the machine") : ""} spellCheck={false} autoCapitalize="off" autoComplete="off" onChange={(e) => onChange(e.target.value)} />
          {f.type === "directory" && online && <ChooseFolder machineId={machine} onChosen={onChange} />}
        </div>
      )}
    </Field>
  );
}

/** A secret is only written. The stored value never reaches the page. */
function SecretField({ field: f, set, value, onChange }: { field: ConfigField; set: boolean; value: string | null | undefined; onChange: (v: string | null | undefined) => void }) {
  const typing = typeof value === "string";
  return (
    <div role="group" aria-label={label(f)} className="space-y-1">
      <p className="flex flex-wrap items-center gap-2 text-sm font-medium text-ink-2">
        {label(f)}{f.required && <span className="text-err" aria-hidden>*</span>}
        <Tag className={set ? "bg-ok-soft" : f.required ? "bg-warn-soft" : undefined}>{set ? tx("Set") : tx("Not set")}</Tag>
      </p>
      {f.description && <p className="text-xs text-ink-3">{f.description}</p>}
      {typing && <Input type="password" aria-label={tx("New value for {0}", label(f))} autoFocus autoComplete="off" spellCheck={false} value={value} onChange={(e) => onChange(e.target.value)} />}
      {value === null && <p role="status" className="text-sm text-warn">{tx("The stored value is removed when you save.")}</p>}
      <div className="flex flex-wrap gap-2">
        {value === undefined && <Button size="sm" aria-label={set ? tx("Replace {0}", label(f)) : tx("Set {0}", label(f))} onClick={() => onChange("")}>{set ? tx("Replace") : tx("Enter value")}</Button>}
        {value === undefined && set && <Button size="sm" variant="danger" aria-label={tx("Clear {0}", label(f))} onClick={() => onChange(null)}>{tx("Delete value")}</Button>}
        {value !== undefined && <Button size="sm" onClick={() => onChange(undefined)}>{tx("Keep as it was")}</Button>}
      </div>
      <p className="text-xs text-ink-3">{tx("A stored secret is never shown again.")}</p>
    </div>
  );
}
