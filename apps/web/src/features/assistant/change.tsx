import { CircleAlert, FilePlus2, LoaderCircle, Pencil, Play, Trash2, TriangleAlert } from "lucide-react";
import { useState, type ReactNode } from "react";
import { Link } from "react-router";
import type { ApprovalChange } from "@/api/approval-change";
import { useExecutionTargets, useFactory } from "@/api/queries";
import { TextBlock } from "@/components/layout";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { PRIORITIES } from "@/lib/format";
import { tr, tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { statusMeta } from "@/lib/status";
import { wordDiff, type Part } from "@/lib/word-diff";
import { allModels, effortName, modelName } from "../factory/models";

type Row = ApprovalChange["rows"][number];
type Type = ApprovalChange["target"]["type"];

const KINDS = {
  create: { label: tx("New"), icon: FilePlus2 }, update: { label: tx("Will be changed"), icon: Pencil },
  delete: { label: tx("Will be deleted"), icon: Trash2 }, action: { label: tx("Action"), icon: Play },
};
const TYPES: Record<string, string> = {
  workflow: tx("Workflow"), role: tx("Role"), settings: tx("Settings"), workspace: tx("Workspace"), project: tx("Project"), repository: tx("Repository"), machine: tx("Machine"),
  task: tx("Task"), session: tx("Session"), file: tx("File"), message: tx("Message"), inbox: tx("Inbox"), knowledge: tx("Document"), stage: tx("Stage"),
};
/** Where a thing can be looked at. A type without a page is only named. */
const PAGES: Record<string, (id: string) => string> = {
  task: (id) => `/tasks/${id}`, session: (id) => `/sessions/${id}`, role: (id) => `/library?role=${id}`, workspace: (id) => `/overview?workspace=${id}`,
  workflow: () => "/workflows", project: () => "/projects", repository: () => "/repositories", machine: () => "/settings/machines", settings: () => "/settings",
  knowledge: () => "/knowledge", file: () => "/files", inbox: () => "/inbox",
};

/** The words of the page where a person edits the same thing. */
const FIELDS: Record<string, string> = {
  key: tx("Key"), name: tx("Name"), description: tx("Description"), instructions: tx("Instructions"), role: tx("Role"), model: tx("Model"), effort: tx("Effort"),
  gate: tx("I approve the result before the next stage"), verdict: tx("Go on only after a clear PASS"), waits_for: tx("Waits for"), position: tx("Position"),
  read_only: tx("Does not edit files"), subagent: tx("Offer as a sub-agent"), tools: tx("Tools"), skills: tx("Skills"),
  retention_days: tx("Keep events, days"), raw_retention_days: tx("Keep raw provider data, days"), max_concurrent_executions: tx("Executions at the same time"),
  approval_timeout_sec: tx("Approval timeout, seconds"), stale_after_min: tx("Mark sessions as stale after, minutes"), attachment_days: tx("Keep files, days"),
  "notify.approval": tx("Notify: approval requested"), "notify.task_failed": tx("Notify: task failed"), "notify.task_waiting": tx("Notify: task waits for you"), "notify.machine_offline": tx("Notify: machine offline"),
  title: tx("Title"), priority: tx("Priority"), tags: tx("Tags"), acceptance_criteria: tx("Acceptance criteria"), status: tx("Status"), rules: tx("Rules"), knowledge: tx("Knowledge"),
  root: tx("Folder"), project: tx("Project"), workspace: tx("Workspace"), subagent_model: tx("One model for all workers"), default_permission_mode: tx("Default permission mode"),
  execution_enabled: tx("Allow running tasks"), depends_on: tx("Depends on"), stage: tx("Stage"), message: tx("Message"), session: tx("Session"), into_task: tx("Merged into"),
  folder: tx("Folder"), provider: tx("Provider"), permission_mode: tx("Permission mode"), team: tx("Team"), files: tx("Files"), reason: tx("Reason"),
};
function fieldName(field: string, type: Type): ReactNode {
  if (type === "role" && field === "description") return tx("When to use it");
  if (type === "role" && field === "instructions") return tx("How it works");
  if (type === "task" && field === "description") return tx("Request");
  if (type === "workflow" && field === "instructions") return tx("What to do in this stage");
  if (type === "workflow" && field === "role") return tx("Who does it");
  return Object.hasOwn(FIELDS, field) ? FIELDS[field] : <span className="mono">{field}</span>;
}

type Names = { role: (key: string) => string; model: (id: string) => string; mode: (id: string) => string };
function useNamesOfValues(): Names {
  const roles = useFactory().data?.roles;
  const targets = useExecutionTargets().data;
  return {
    role: (key) => { const r = roles?.find((x) => x.key === key); return r ? tr(r.name) : key; },
    model: (id) => modelName(id, allModels(targets)),
    mode: (id) => { const m = targets?.flatMap((t) => t.execution_modes).find((x) => x.id === id); return m ? tr(m.name) : id; },
  };
}

/** What an absent or empty value means where the person edits it. Nothing is guessed: else it is "not set" or "empty". */
function absent(field: string, value: null | "", type: Type): string {
  if (field === "model") return type === "workflow" ? tx("As its role says") : type === "role" ? tx("That of the run") : tx("The usual model");
  if (field === "effort") return type === "workflow" ? tx("As its role says") : tx("The usual effort");
  if (field === "subagent_model") return tx("As their roles say");
  if (field === "max_concurrent_executions") return tx("Not set: the global limit applies");
  if (field === "default_permission_mode") return tx("Ask each time");
  return value === null ? tx("Not set") : tx("Empty");
}

const show = (v: unknown) => (typeof v === "string" ? v : (JSON.stringify(v) ?? "null"));
/** One entry of a list as a line: a criterion, a document of the knowledge, or anything else as it is. */
function entry(v: unknown): string {
  if (v && typeof v === "object") {
    const { path, text, name, about, ...rest } = v as Record<string, unknown>;
    const first = path ?? text ?? name;
    if (typeof first === "string" && Object.keys(rest).every((k) => k === "met" && !rest[k])) return typeof about === "string" && about ? `${first}: ${about}` : first;
  }
  return show(v);
}
const isLong = (v: unknown): v is string => typeof v === "string" && (v.length > 160 || v.includes("\n"));
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

/** `other` is the value of the other side, to say in words what a list gained or lost. */
function Value({ field, value, other, side, type, names }: { field: string; value: unknown; other?: unknown; side: "before" | "after"; type: Type; names: Names }) {
  const word = (text: ReactNode) => <span className="text-ink-2 italic">{text}</span>;
  if (value === null || value === undefined || value === "") return word(absent(field, value === "" ? "" : null, type));
  if (typeof value === "boolean") return field.startsWith("notify.") || field === "execution_enabled" ? (value ? tx("On") : tx("Off")) : value ? tx("Yes") : tx("No");
  if (Array.isArray(value)) {
    if (!value.length) return word(field === "waits_for" ? tx("Nothing: it starts at once") : field === "tools" && type === "role" ? tx("Nothing chosen: every tool of the run") : tx("None"));
    const there = Array.isArray(other) ? new Set(other.map(entry)) : null;
    return (
      <ul className="list-disc space-y-0.5 pl-4">
        {value.map(entry).map((x, i) => (
          <li key={i} className="whitespace-pre-wrap">
            {field === "waits_for" ? tr(x) : x}
            {there && !there.has(x) && <span className="ml-1 font-medium">{side === "after" ? tx("(added)") : tx("(removed)")}</span>}
          </li>
        ))}
      </ul>
    );
  }
  if (typeof value === "number") return (field === "retention_days" || field === "attachment_days") && value === 0 ? tx("0: kept forever") : field === "priority" ? (PRIORITIES[value] ?? value) : value;
  if (typeof value !== "string") return <TextBlock mono text={JSON.stringify(value, null, 2)} max={600} />;
  if (isLong(value)) return <TextBlock text={value} max={400} />;
  if (field === "role") return names.role(value);
  if (field === "model" || field === "subagent_model") return names.model(value);
  if (field === "effort") return effortName(value);
  if (field === "default_permission_mode" || field === "permission_mode") return names.mode(value);
  if (field === "status") return statusMeta(value).exact;
  return <span className="whitespace-pre-wrap">{value}</span>;
}

/** The whole of a long text, which can be scrolled with the keyboard. */
function Full({ title, text }: { title: string; text: string }) {
  return (
    <div>
      <p className="text-xs text-ink-3">{title}</p>
      <pre tabIndex={0} role="group" aria-label={title} className="max-h-80 overflow-auto rounded-md border bg-bg px-2.5 py-2 font-sans whitespace-pre-wrap [overflow-wrap:anywhere]">{text}</pre>
    </div>
  );
}

const CONTEXT = 80;
/** Long stretches without a change are left out; the full texts are one press away. */
function Changed({ part, first, last }: { part: Part; first: boolean; last: boolean }) {
  if (part.type === "add") return <ins className="rounded-sm bg-ok-soft underline decoration-2 underline-offset-2"><span className="sr-only">{tx("added:")} </span>{part.text}</ins>;
  if (part.type === "del") return <del className="rounded-sm bg-err-soft line-through decoration-2"><span className="sr-only">{tx("removed:")} </span>{part.text}</del>;
  const t = part.text;
  if (t.length <= (first ? 0 : CONTEXT) + (last ? 0 : CONTEXT) + 40) return <span>{t}</span>;
  // Cut between words, unless there is no space to cut at.
  let head = first ? 0 : CONTEXT, tail = last ? t.length : t.length - CONTEXT;
  if (head && t.lastIndexOf(" ", head) > 0) head = t.lastIndexOf(" ", head);
  if (!last && t.indexOf(" ", tail) > 0) tail = t.indexOf(" ", tail) + 1;
  return (
    <span>
      {t.slice(0, head)}
      <span className="mx-1 text-xs text-ink-3">{tx("[{0} characters unchanged]", tail - head)}</span>
      {t.slice(tail)}
    </span>
  );
}
function LongChange({ name, before, after }: { name: ReactNode; before: string; after: string }) {
  const [full, setFull] = useState(false);
  const parts = wordDiff(before, after);
  return (
    <div className="space-y-1">
      <p className="text-xs text-ink-3">{tx("What changes: struck through is removed, underlined is added.")}</p>
      <div tabIndex={0} role="group" aria-label={typeof name === "string" ? tx("Changes in {0}", name) : tx("What changes")} className="max-h-80 overflow-auto rounded-md border bg-bg px-2.5 py-2 whitespace-pre-wrap [overflow-wrap:anywhere]">
        {parts.map((p, i) => <Changed key={i} part={p} first={i === 0} last={i === parts.length - 1} />)}
      </div>
      <Button variant="link" size="sm" aria-expanded={full} onClick={() => setFull(!full)}>{full ? tx("Hide the full texts") : tx("Show the full texts, before and after")}</Button>
      {full && <><Full title={tx("Before")} text={before} /><Full title={tx("After")} text={after} /></>}
    </div>
  );
}

const Side = ({ title, children }: { title: string; children: ReactNode }) => (
  <div className="min-w-0"><p className="text-xs text-ink-3">{title}</p><div className="[overflow-wrap:anywhere]">{children}</div></div>
);

function Fields({ c, kind, rows, names }: { c: ApprovalChange; /** Of these rows: a stage can be new or go away inside a change. */ kind: ApprovalChange["kind"]; rows: Row[]; names: Names }) {
  const { type } = c.target;
  return (
    <dl className="divide-y">
      {rows.map((r, i) => {
        const name = fieldName(r.field, type);
        const unchanged = kind !== "create" && kind !== "delete" && same(r.before, r.after);
        // Something new has nothing before, and something deleted nothing after.
        const before = kind !== "create" && !(kind === "action" && r.before === null);
        const after = kind !== "delete";
        const value = (side: "before" | "after") => <Value field={r.field} side={side} type={type} names={names} value={r[side]} other={before && after ? r[side === "before" ? "after" : "before"] : undefined} />;
        return (
          <div key={`${r.field}:${i}`} className="space-y-1 py-1.5">
            <dt className="font-medium [overflow-wrap:anywhere]">{name}</dt>
            <dd>
              {unchanged ? <Side title={tx("Not changed")}>{value("after")}</Side>
                : before && after && typeof r.before === "string" && typeof r.after === "string" && r.before && r.after && (isLong(r.before) || isLong(r.after)) ? <LongChange name={name} before={r.before} after={r.after} />
                : (
                  <div className={cn("grid gap-x-3 gap-y-1", before && after && "@min-[460px]:grid-cols-2")}>
                    {before && <Side title={tx("Before")}>{value("before")}</Side>}
                    {after && <Side title={tx("After")}>{value("after")}</Side>}
                  </div>
                )}
            </dd>
          </div>
        );
      })}
    </dl>
  );
}

const FIRST = 10;
function UsedBy({ c }: { c: ApprovalChange }) {
  const to = useTo();
  const [all, setAll] = useState(false);
  const deletes = c.kind === "delete";
  if (!c.used_by.length) return deletes ? <p className="text-ink-2">{tx("Nothing that uses it was found.")}</p> : null;
  return (
    <section aria-label={tx("Used by")} className={cn("rounded-md border px-2.5 py-2", deletes ? "border-err/60 bg-err-soft" : "bg-bg")}>
      <h4 className="flex items-start gap-2 font-semibold">{deletes && <TriangleAlert className="mt-0.5 size-3.5 shrink-0 text-err" aria-hidden />}{deletes ? tx("Still in use by:") : tx("Used by")}</h4>
      <ul className="mt-1 list-disc pl-5">
        {(all ? c.used_by : c.used_by.slice(0, FIRST)).map((u, i) => {
          const page = u.id && Object.hasOwn(PAGES, u.type) ? PAGES[u.type]?.(encodeURIComponent(u.id)) : undefined;
          return <li key={i} className="[overflow-wrap:anywhere]">{TYPES[u.type] ?? u.type}: {page ? <Link to={to(page)} className="text-accent underline">{tr(u.name)}</Link> : <span className="font-medium">{tr(u.name)}</span>}</li>;
        })}
      </ul>
      {c.used_by.length > FIRST && <Button variant="link" size="sm" aria-expanded={all} onClick={() => setAll(!all)}>{all ? tx("Show less") : tx("Show all {0}", c.used_by.length)}</Button>}
    </section>
  );
}

/** What a yes changes, before and after. Everything the server names is text and nothing else. */
export function ChangeView({ change: c }: { change: ApprovalChange }) {
  const names = useNamesOfValues();
  const kind = KINDS[c.kind] ?? KINDS.action;
  const groups = [...new Set(c.rows.map((r) => r.group))].sort((a, b) => Number(a !== null) - Number(b !== null));
  return (
    <div className="@container space-y-2">
      <p className="flex flex-wrap items-center gap-x-2 gap-y-1 [overflow-wrap:anywhere]">
        <span className={cn("inline-flex items-center gap-1 rounded-md px-1.5 text-xs font-medium", c.kind === "delete" ? "bg-err-soft text-ink" : "bg-hover text-ink")}><kind.icon className="size-3" aria-hidden />{kind.label}</span>
        <span className="min-w-0">{TYPES[c.target.type] ?? c.target.type}{c.target.name && c.target.type !== "settings" && <>: <span className="font-semibold">{tr(c.target.name)}</span></>}</span>
      </p>
      {c.problem && (
        <p role="alert" className="flex items-start gap-2 rounded-md border border-warn/60 bg-warn-soft px-2.5 py-2">
          <TriangleAlert className="mt-0.5 size-3.5 shrink-0 text-warn" aria-hidden />
          <span className="min-w-0 [overflow-wrap:anywhere]"><span className="font-semibold">{tx("A yes would be refused.")}</span> {tr(c.problem)}</span>
        </p>
      )}
      <UsedBy c={c} />
      {c.notes.length > 0 && <ul aria-label={tx("Notes")} className="space-y-1">{c.notes.map((n, i) => <li key={i} className="flex items-start gap-2"><CircleAlert className="mt-0.5 size-3.5 shrink-0 text-ink-3" aria-hidden /><span className="min-w-0 [overflow-wrap:anywhere]">{tr(n)}</span></li>)}</ul>}
      {!c.rows.length && !c.notes.length && !c.problem && c.kind !== "delete" && <p className="text-ink-2">{tx("No single change is listed. Look at the full input before you answer.")}</p>}
      {groups.map((g) => {
        const rows = c.rows.filter((r) => r.group === g);
        const only = g === null || c.kind !== "update" ? undefined : rows.every((r) => r.before === null) ? "create" : rows.every((r) => r.after === null) ? "delete" : undefined;
        const fields = <Fields c={c} kind={only ?? c.kind} names={names} rows={rows} />;
        if (g === null) return <div key="">{fields}</div>;
        return (
          <section key={g} aria-label={tx("Stage {0}", tr(g))} className="rounded-md border px-2.5 pt-1.5">
            <h4 className="font-semibold [overflow-wrap:anywhere]">{tx("Stage {0}", tr(g))}{only && <span className="font-normal"> · {only === "create" ? tx("new stage") : tx("removed stage")}</span>}</h4>
            {fields}
          </section>
        );
      })}
    </div>
  );
}

export const ChangeLoading = () => (
  <p role="status" className="flex items-center gap-2 text-ink-2"><LoaderCircle className="size-3.5 shrink-0 animate-spin motion-reduce:animate-none" aria-hidden />{tx("Reading what would change…")}</p>
);
