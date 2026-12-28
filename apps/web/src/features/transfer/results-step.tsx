import { Link } from "react-router";
import type { ImportResult } from "@/api/transfer";
import { tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";

const STATES: Record<ImportResult["state"], string> = { created: tx("Newly created"), replaced: tx("Replaced"), same: tx("Already the same"), skipped: tx("Left out") };

function pageOf(r: ImportResult): [string, Record<string, string>?] | null {
  // The key of an entry starts with its kind.
  const kind = r.key.split(":")[0];
  if (kind === "settings") return ["/settings/execution"];
  if (!r.id) return null;
  if (kind === "role") return ["/library"];
  if (kind === "workflow") return ["/workflows", { id: r.id }];
  if (kind === "workspace") return ["/overview", { workspace: r.id }];
  if (kind === "project") return ["/projects", { id: r.id }];
  return null;
}

export function ResultsStep({ results }: { results: ImportResult[] }) {
  const to = useTo();
  return (
    <ul aria-label={tx("What happened")} className="divide-y rounded-lg border bg-surface">
      {results.map((r) => {
        const page = pageOf(r);
        return (
          <li key={r.key} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
            <span className="min-w-0 flex-1 basis-48 font-medium [overflow-wrap:anywhere]">{r.key.startsWith("settings") ? tx("Settings") : r.name}</span>
            <span className="text-sm text-ink-2">{STATES[r.state]}</span>
            {page && <Link className="text-sm text-accent hover:underline" aria-label={tx("Open {0}", r.name)} to={to(page[0], page[1])}>{tx("Open")}</Link>}
          </li>
        );
      })}
    </ul>
  );
}
