import { CircleAlert, Info, TriangleAlert } from "lucide-react";
import type { Issue } from "@/api/knowledge";
import { Button } from "@/components/ui/button";
import { ConfirmButton } from "@/components/ui/overlay";
import { tx } from "@/lib/i18n";
import { ISSUE, notesText } from "./words";

const ICON = { error: [CircleAlert, "text-err", tx("Error")], warning: [TriangleAlert, "text-warn", tx("Warning")], hint: [Info, "text-ink-3", tx("Hint")] } as const;
const ORDER = { error: 0, warning: 1, hint: 2 };

export type IssueAction = { label: string; run: () => void; confirm?: string };

export function Issues({ issues, nameOf, actionsOf }: { issues: Issue[]; nameOf: (kind: Issue["scope_kind"], id: string) => string; actionsOf: (i: Issue) => IssueAction[] }) {
  if (!issues.length) return null;
  return (
    <section aria-label={tx("Problems")} className="rounded-xl border bg-surface shadow-card">
      <h3 className="border-b px-4 py-2 font-semibold">{tx("Problems")} <span className="tnum rounded-full bg-hover px-2 text-2xs font-medium text-ink-2">{issues.length}</span></h3>
      <ul className="divide-y">
        {[...issues].sort((a, b) => ORDER[a.severity] - ORDER[b.severity]).map((i) => {
          const [Icon, tone, word] = ICON[i.severity];
          return (
            <li key={`${i.kind}${i.scope_id}${i.path}${i.other?.scope_id ?? ""}${i.other?.path ?? ""}${i.detail ?? ""}`} className="flex flex-wrap items-start gap-x-2 gap-y-1 px-4 py-2">
              <Icon className={`mt-0.5 size-3.5 shrink-0 ${tone}`} aria-hidden /><span className="sr-only">{word}</span>
              <div className="min-w-0 flex-1 basis-60">
                <p className="text-sm font-medium">{ISSUE[i.kind]}</p>
                <p className="text-sm text-ink-2 [overflow-wrap:anywhere]">{nameOf(i.scope_kind, i.scope_id)}: <span className="mono">{i.path}</span></p>
                {i.other && <p className="text-sm text-ink-3 [overflow-wrap:anywhere]">{tx("Also in {0}", nameOf(i.other.scope_kind, i.other.scope_id))}: <span className="mono">{i.other.path}</span></p>}
                {i.detail && <p className="text-xs text-ink-3 [overflow-wrap:anywhere]">{i.detail.startsWith("On ") ? tx("On {0}", i.detail.slice(3)) : notesText(i.detail)}</p>}
              </div>
              <span className="ml-auto flex flex-wrap gap-1">
                {actionsOf(i).map((a) => {
                  const label = `${a.label}: ${i.path}`;
                  return a.confirm
                    ? <ConfirmButton key={a.label} size="sm" aria-label={label} title={tx("Remove this source?")} confirmLabel={a.label} onConfirm={a.run} body={<p className="[overflow-wrap:anywhere]">{a.confirm}</p>}>{a.label}</ConfirmButton>
                    : <Button key={a.label} size="sm" aria-label={label} onClick={a.run}>{a.label}</Button>;
                })}
              </span>
            </li>
          );
        })}
      </ul>
    </section>
  );
}
