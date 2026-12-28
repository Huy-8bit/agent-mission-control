import { TriangleAlert } from "lucide-react";
import type { ProfilePreview } from "@/api/transfer";
import { Section } from "@/components/layout";
import { Checkbox } from "@/components/ui/controls";
import { tr, tx } from "@/lib/i18n";
import { hasHidden, itemName, kindName, valueText, visible, whatName } from "./words";

/** Everything the file would tell agents or allow them, in full and as plain text. */
export function RulesStep({ preview, confirmed, onConfirm }: { preview: ProfilePreview; confirmed: boolean; onConfirm: (v: boolean) => void }) {
  const { permissions, warnings } = preview;
  const keys = [...new Set(permissions.map((p) => p.item))];
  return (
    <div className="space-y-3">
      {warnings.length > 0 && (
        <ul aria-label={tx("Warnings")} className="space-y-1 rounded-md bg-warn-soft px-3 py-2 text-sm">
          {warnings.map((w, i) => <li key={i} className="flex items-start gap-2"><TriangleAlert className="mt-0.5 size-3.5 shrink-0 text-warn" aria-hidden /><span className="min-w-0 [overflow-wrap:anywhere]">{tr(w)}</span></li>)}
        </ul>
      )}
      {!permissions.length ? <p className="text-sm text-ink-2">{tx("What you chose brings no rules, instructions or permissions.")}</p> : (
        <>
          <p className="text-sm text-ink-2">{tx("This text comes from the file. Read it: agents will follow it.")}</p>
          {permissions.some((p) => hasHidden(p.value) || hasHidden(p.detail ?? "")) && <p role="status" className="flex items-start gap-2 rounded-md bg-warn-soft px-3 py-2 text-sm"><TriangleAlert className="mt-0.5 size-3.5 shrink-0 text-warn" aria-hidden />{tx("Some text holds invisible characters. Each one is shown as its code, like ⟨U+200B⟩.")}</p>}
          {keys.map((key) => {
            const found = preview.items.find((i) => i.key === key);
            const name = found ? visible(itemName(found)) : key;
            return (
              <Section key={key} title={<span className="whitespace-normal [overflow-wrap:anywhere]">{found ? `${kindName(found.kind)}: ${name}` : name}</span>}>
                <dl className="space-y-3">
                  {permissions.filter((p) => p.item === key).map((p, i) => {
                    const what = p.detail ? tx("{0}, step {1}", whatName(p.what), visible(p.detail)) : whatName(p.what);
                    return (
                      <div key={i}>
                        <dt className="text-sm font-medium [overflow-wrap:anywhere]">{what}</dt>
                        <dd><pre tabIndex={0} aria-label={`${name}: ${what}`} className="max-h-80 overflow-auto rounded-md border bg-bg px-2.5 py-2 font-sans text-base whitespace-pre-wrap [overflow-wrap:anywhere]">{visible(valueText(p))}</pre></dd>
                      </div>
                    );
                  })}
                </dl>
              </Section>
            );
          })}
          <label className="flex cursor-pointer items-start gap-2.5 rounded-lg border bg-surface p-3">
            <Checkbox className="mt-0.5" checked={confirmed} onCheckedChange={(v) => onConfirm(v === true)} />
            <span>{tx("I have read what agents will be told and allowed to do, and I want it.")}</span>
          </label>
        </>
      )}
    </div>
  );
}
