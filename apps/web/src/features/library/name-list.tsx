import { Plus, X } from "lucide-react";
import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";

/** A set of names: the usual ones as switches, any other one typed. */
export function NameList({ label, value, usual = [], placeholder, valid, onChange }: { label: string; value: readonly string[]; usual?: readonly string[]; placeholder: string; valid: RegExp; onChange: (v: string[]) => void }) {
  const [text, setText] = useState("");
  const name = text.trim();
  const add = () => { if (valid.test(name) && !value.includes(name)) onChange([...value, name]); if (valid.test(name)) setText(""); };
  const own = value.filter((x) => !usual.includes(x));
  return (
    <div role="group" aria-label={label} className="space-y-1.5">
      <div className="flex flex-wrap gap-1.5">
        {usual.map((x) => {
          const on = value.includes(x);
          return <button key={x} type="button" aria-pressed={on} onClick={() => onChange(on ? value.filter((y) => y !== x) : [...value, x])} className={cn("mono h-6 rounded-md border px-2 text-xs", on ? "border-ink bg-ink text-bg" : "border-line-strong bg-surface text-ink-2 hover:bg-hover")}>{x}</button>;
        })}
        {own.map((x) => <span key={x} className="mono inline-flex min-h-6 max-w-full items-center gap-1 rounded-md border border-ink bg-ink pr-1 pl-2 text-xs text-bg"><span className="min-w-0 [overflow-wrap:anywhere]">{x}</span><button type="button" aria-label={tx("Remove {0}", x)} onClick={() => onChange(value.filter((y) => y !== x))}><X className="size-3" /></button></span>)}
      </div>
      <div className="flex gap-1.5">
        <Input aria-label={tx("Add to {0}", label)} className="mono" placeholder={placeholder} value={text} spellCheck={false} aria-invalid={name && !valid.test(name) ? true : undefined}
          onChange={(e) => setText(e.target.value)} onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); add(); } }} />
        <Button disabled={!valid.test(name)} onClick={add}><Plus />{tx("Add")}</Button>
      </div>
    </div>
  );
}
