import type { Tidy } from "@/api/knowledge";
import { Disclosure } from "@/components/layout";
import { DiffView } from "@/features/panels/diff-view";
import { tx } from "@/lib/i18n";
import { Tag } from "./parts";

type P = NonNullable<Tidy["proposal"]>;
const OP: Record<P["operations"][number]["kind"], string> = { move: tx("Move or rename"), merge: tx("Merge"), split: tx("Split") };
const ACTION: Record<P["changes"][number]["action"], string> = { create: tx("new file"), modify: tx("changed"), delete: tx("deleted"), rename: tx("renamed") };

export function Proposal({ p, model }: { p: P; model: string | null }) {
  return (
    <div className="space-y-4">
      <section aria-label={tx("Summary")}>
        <p className="[overflow-wrap:anywhere]">{p.summary}</p>
        <p className="mt-1 text-sm text-ink-3">{model ? tx("Proposed by {0}", model) : tx("Model: unknown")}</p>
        {(p.source.title || p.source.about || p.source.group) && <p className="mt-1 text-sm text-ink-2 [overflow-wrap:anywhere]">{tx("The source would be described as")}: {[p.source.title, p.source.about, p.source.group].filter(Boolean).join(" · ")}</p>}
      </section>
      <section aria-label={tx("Operations")} className="rounded-md border">
        <h3 className="border-b bg-bg px-3 py-1.5 text-sm font-semibold">{tx("Operations")}</h3>
        {!p.operations.length && <p className="px-3 py-2 text-sm text-ink-3">{tx("No file is moved, merged or split.")}</p>}
        <ul className="divide-y">
          {p.operations.map((o, i) => (
            <li key={i} className="space-y-0.5 px-3 py-1.5 text-sm [overflow-wrap:anywhere]">
              <p className="flex flex-wrap items-center gap-2"><Tag>{OP[o.kind]}</Tag><span className="mono min-w-0">{o.from.join(", ")} → {o.to.join(", ")}</span></p>
              <p className="text-ink-2">{o.why}</p>
            </li>
          ))}
        </ul>
      </section>
      <section aria-label={tx("New list of contents")} className="rounded-md border">
        <h3 className="border-b bg-bg px-3 py-1.5 text-sm font-semibold">{tx("New list of contents")}</h3>
        <ul className="max-h-[40vh] divide-y overflow-y-auto">
          {p.documents.map((d) => (
            <li key={d.path} className="px-3 py-1.5 text-sm [overflow-wrap:anywhere]">
              <p><span className="font-medium">{d.title}</span> <span className="mono text-ink-3">{d.path}</span>{d.group && <> <Tag>{d.group}</Tag></>}</p>
              <p className="text-ink-2">{d.about}</p>
            </li>
          ))}
        </ul>
      </section>
      <section aria-label={tx("Changes of each file")} className="space-y-2">
        <h3 className="text-sm font-semibold">{tx("Changes of each file")} ({p.changes.length})</h3>
        {p.changes.map((c, i) => (
          <Disclosure key={c.path} defaultOpen={i === 0 && p.changes.length === 1} summary={<span className="flex min-w-0 flex-1 basis-0 flex-wrap items-center gap-2 text-left"><Tag>{ACTION[c.action]}</Tag><span className="mono min-w-0 [overflow-wrap:anywhere]">{c.before && c.before !== c.path ? `${c.before} → ${c.path}` : c.path}</span></span>}>
            {c.diff ? <DiffView patch={c.diff} hideFileNames /> : <p className="text-sm text-ink-3">{c.truncated ? tx("The difference is no longer kept.") : tx("The text stays the same.")}</p>}
            {c.truncated && c.diff && <p className="mt-1 text-xs text-ink-3">{tx("The difference is long. Only its beginning is shown.")}</p>}
          </Disclosure>
        ))}
      </section>
    </div>
  );
}
