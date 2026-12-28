import type { Choice, PreviewItem } from "@/api/transfer";
import { Disclosure, Section } from "@/components/layout";
import { Empty } from "@/components/states";
import { Select } from "@/components/ui/controls";
import { fieldName, itemName, visible } from "./words";
import { cn } from "@/lib/cn";
import { tr, tx } from "@/lib/i18n";

const GROUPS: { kind: PreviewItem["kind"]; label: string }[] = [
  { kind: "role", label: tx("Agents") },
  { kind: "workflow", label: tx("Workflows") },
  { kind: "workspace", label: tx("Workspaces") },
  { kind: "project", label: tx("Projects") },
  { kind: "settings", label: tx("Settings") },
];
const STATES: Record<PreviewItem["state"], { label: string; tone: string }> = {
  new: { label: tx("New"), tone: "bg-ok-soft" },
  same: { label: tx("Same as here"), tone: "bg-hover" },
  different: { label: tx("Different"), tone: "bg-warn-soft" },
  invalid: { label: tx("Not valid"), tone: "bg-err-soft" },
};
const LABELS: Record<Choice, string> = { add: tx("Add"), skip: tx("Leave as it is"), replace: tx("Replace mine"), copy: tx("Add as a copy") };
const ORDER: Choice[] = ["add", "skip", "replace", "copy"];

const shown = (v: string | null) => (v === null || v === "" ? tx("(empty)") : visible(v));

export function ItemsStep({ items, choices, onChoose }: { items: PreviewItem[]; choices: Record<string, Choice>; onChoose: (c: Record<string, Choice>) => void }) {
  if (!items.length) return <Empty title={tx("The file holds nothing to import")} />;
  return (
    <div className="space-y-3">
      <p className="text-sm text-ink-2">{tx("Nothing of yours is replaced unless you choose it.")}</p>
      <div className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,640px),1fr))] items-start gap-3">
        {GROUPS.map((g) => <Group key={g.kind} label={g.label} items={items.filter((i) => i.kind === g.kind)} choices={choices} onChoose={onChoose} />)}
      </div>
    </div>
  );
}

function Group({ label, items, choices, onChoose }: { label: string; items: PreviewItem[]; choices: Record<string, Choice>; onChoose: (c: Record<string, Choice>) => void }) {
  if (!items.length) return null;
  const offered = ORDER.filter((c) => items.some((i) => i.choices.includes(c)));
  const all = (c: Choice) => onChoose(Object.fromEntries(items.filter((i) => i.choices.includes(c)).map((i) => [i.key, c])));
  return (
    <Section title={label} count={items.length} flush
      actions={items.length > 1 && offered.length > 1 && <Select size="sm" className="w-44 max-sm:w-36" label={tx("Choose for all of {0}", label)} value={undefined} placeholder={tx("For all…")} onChange={(c) => c && all(c as Choice)} options={offered.map((c) => ({ value: c, label: LABELS[c] }))} />}>
      <ul aria-label={label} className="divide-y">
        {items.map((i) => <Item key={i.key} item={i} value={choices[i.key] ?? i.choice} onChoose={(c) => onChoose({ [i.key]: c })} />)}
      </ul>
    </Section>
  );
}

function Item({ item, value, onChoose }: { item: PreviewItem; value: Choice; onChoose: (c: Choice) => void }) {
  const state = STATES[item.state];
  return (
    <li aria-label={itemName(item)} className="flex flex-wrap items-start gap-x-3 gap-y-2 px-4 py-2.5">
      <div className="min-w-0 flex-1 basis-60 space-y-1">
        <p className="flex flex-wrap items-center gap-2"><span className="min-w-0 font-medium [overflow-wrap:anywhere]">{visible(itemName(item))}</span><span className={cn("rounded-full px-2 text-2xs font-medium", state.tone)}>{state.label}</span></p>
        {item.existing?.builtin && item.kind !== "settings" && !item.choices.includes("replace") && <p className="text-sm text-ink-3">{tx("A built-in one has this name. It stays as it is.")}</p>}
        {item.saved_as && <p className="text-sm text-ink-3 [overflow-wrap:anywhere]">{tx("It is saved as {0}", visible(item.saved_as))}</p>}
        {item.existing && item.kind !== "settings" && item.existing.name !== item.name && <p className="text-sm text-ink-3 [overflow-wrap:anywhere]">{tx("Here it is called {0}", visible(item.existing.name))}</p>}
        {item.problems.length > 0 && <ul className={cn("text-sm", item.state === "invalid" ? "text-err" : "text-warn")}>{item.problems.map((p, n) => <li key={n} className="[overflow-wrap:anywhere]">{tr(p)}</li>)}</ul>}
        {item.changes.length > 0 && (
          <Disclosure summary={<span className="text-left [overflow-wrap:anywhere]">{(item.state === "new" ? tx("What it holds: {0}", item.changes.map((c) => fieldName(c.field)).join(", ")) : tx("Differs in: {0}", item.changes.map((c) => fieldName(c.field)).join(", ")))}</span>}>
            <dl className="space-y-2">
              {item.changes.map((c) => (
                <div key={c.field}>
                  <dt className="text-sm font-medium">{fieldName(c.field)}</dt>
                  <dd className={cn("grid gap-2", item.state !== "new" && "sm:grid-cols-2")}>
                    {item.state !== "new" && <Side label={tx("Here now")} text={shown(c.before)} />}
                    <Side label={tx("From the file")} text={shown(c.after)} />
                  </dd>
                </div>
              ))}
            </dl>
          </Disclosure>
        )}
      </div>
      {item.choices.length > 1
        ? <Select size="sm" className="w-44 max-sm:w-full" label={tx("What to do with {0}", itemName(item))} value={value} onChange={(c) => c && onChoose(c as Choice)} options={ORDER.filter((c) => item.choices.includes(c)).map((c) => ({ value: c, label: LABELS[c] }))} />
        : <span className="text-sm text-ink-3">{LABELS[item.choices[0] ?? value]}</span>}
    </li>
  );
}

function Side({ label, text }: { label: string; text: string }) {
  return (
    <div className="min-w-0">
      <p className="text-xs text-ink-3">{label}</p>
      <pre tabIndex={0} aria-label={label} className="max-h-60 overflow-auto rounded-md border bg-bg px-2 py-1.5 font-sans text-sm whitespace-pre-wrap [overflow-wrap:anywhere]">{text}</pre>
    </div>
  );
}
