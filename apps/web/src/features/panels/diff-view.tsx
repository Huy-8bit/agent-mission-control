import { useMemo, useState } from "react";
import { Button } from "@/components/ui/button";
import { TextBlock } from "@/components/layout";
import { cn } from "@/lib/cn";
import { parseDiff, type DiffLine } from "@/lib/diff";
import { tx } from "@/lib/i18n";

const LINE = { add: "bg-ok/12", del: "bg-err/12", ctx: "", note: "text-ink-3 italic" } as const;
const SIGN = { add: "+", del: "-", ctx: " ", note: " " } as const;
const FIRST = 600;

export function Counts({ added, removed }: { added: number | null; removed: number | null }) {
  if (added === null && removed === null) return null;
  return <span className="mono tnum shrink-0 whitespace-nowrap"><span className="text-ok">+{added ?? "?"}</span> <span className="text-err">-{removed ?? "?"}</span></span>;
}

/** Unified patch as a table of lines. Text only; nothing in a patch is interpreted. */
export function DiffView({ patch, hideFileNames }: { patch: string; hideFileNames?: boolean }) {
  const files = useMemo(() => parseDiff(patch), [patch]);
  const [all, setAll] = useState(false);
  if (!files.length || files.every((f) => !f.hunks.length && !f.binary)) return <TextBlock mono text={patch} />;
  let budget = all ? Infinity : FIRST;
  const total = files.reduce((n, f) => n + f.hunks.reduce((m, h) => m + h.lines.length, 0), 0);
  return (
    <div className="space-y-3">
      {files.map((f, i) => (
        <div key={i} className="overflow-hidden rounded-md border bg-bg">
          {!hideFileNames && (
            <div className="flex items-center gap-2 border-b bg-surface px-2.5 py-1">
              <span className="mono min-w-0 flex-1 break-all">{f.from && f.to && f.from !== f.to ? `${f.from} → ${f.to}` : (f.to ?? f.from ?? tx("Unnamed file"))}</span>
              {f.from === null && f.to && <span className="text-xs text-ok">{tx("new file")}</span>}
              {f.to === null && f.from && <span className="text-xs text-err">{tx("deleted")}</span>}
              <Counts added={f.added} removed={f.removed} />
            </div>
          )}
          {f.binary && <p className="px-2.5 py-2 text-sm text-ink-3">{tx("Binary file. No text diff.")}</p>}
          <div className="overflow-x-auto">
            <table className="mono w-full border-collapse leading-[18px]">
              <tbody>
                {f.hunks.map((h, j) => {
                  const lines = h.lines.slice(0, Math.max(0, budget));
                  budget -= h.lines.length;
                  return [
                    <tr key={`${j}h`} className="bg-hover text-ink-3"><td colSpan={2} className="px-2 text-right select-none">…</td><td className="px-2 whitespace-pre">{h.header}{h.section && `  ${h.section}`}</td></tr>,
                    ...lines.map((l, k) => <Row key={`${j}-${k}`} l={l} />),
                  ];
                })}
              </tbody>
            </table>
          </div>
        </div>
      ))}
      {!all && total > FIRST && <Button size="sm" onClick={() => setAll(true)}>{tx("Show all")} {total.toLocaleString("en-US")} {tx("lines")}</Button>}
    </div>
  );
}

function Row({ l }: { l: DiffLine }) {
  return (
    <tr className={LINE[l.type]}>
      <td className="tnum w-10 min-w-10 border-r px-1.5 text-right text-ink-3 select-none">{l.old}</td>
      <td className="tnum w-10 min-w-10 border-r px-1.5 text-right text-ink-3 select-none">{l.new}</td>
      <td className="px-2 whitespace-pre"><span aria-hidden className={cn("mr-1.5 inline-block w-2 select-none", l.type === "add" && "text-ok", l.type === "del" && "text-err")}>{SIGN[l.type]}</span>{l.type === "add" ? <span className="sr-only">{tx("added")} </span> : l.type === "del" ? <span className="sr-only">{tx("removed")} </span> : null}{l.text}</td>
    </tr>
  );
}
