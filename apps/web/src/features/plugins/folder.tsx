import { RefreshCw } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { checkMachine, usePluginAction, type PluginFolder } from "@/api/plugins";
import type { Machine } from "@/api/types";
import { CopyText } from "@/components/layout";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { tr, tx } from "@/lib/i18n";
import { Warn } from "./parts";
import { issueText, problemText } from "./words";

/** Where plugins and skills go in, and what was refused there. */
export function Folder({ machine: m, admin, named }: { machine: Machine; admin: boolean; named: boolean }) {
  const name = m.display_name || m.hostname;
  const qc = useQueryClient();
  const look = usePluginAction((id: string) => checkMachine(id).finally(() => qc.invalidateQueries({ queryKey: ["machines"] })));
  const f = m.health.plugin_folder;
  return (
    <section aria-label={tx("Plugin folder of {0}", name)} className="space-y-3 rounded-xl border bg-surface p-4 shadow-card">
      <div className="flex flex-wrap items-start gap-3">
        <div className="min-w-0 flex-1 basis-72 space-y-1">
          <h2 className="font-semibold">{named ? tx("Plugin folder of {0}", name) : tx("Plugin folder")}</h2>
          {f ? <CopyText text={f.path} label={tx("Copy the path")} className="text-sm" /> : <p className="text-sm text-ink-3">{m.connected ? tx("This machine has not reported its plugin folder. Update its collector.") : tx("This machine is offline and has not reported its plugin folder.")}</p>}
          <p className="text-sm text-ink-2">{tx("Copy the folder of a plugin or skill in here. Then restart the tool, or press Look again.")}</p>
        </div>
        {admin && (
          <div className="flex flex-col items-end gap-1">
            <Button disabled={!m.connected || look.isPending} aria-label={tx("Look again at the plugin folder of {0}", name)} onClick={() => look.mutate(m.id)}><RefreshCw />{look.isPending ? tx("Looking…") : tx("Look again")}</Button>
            {f && <p className="text-xs text-ink-3">{tx("Last look:")} <RelTime at={f.scanned_at} /></p>}
          </div>
        )}
      </div>
      {!m.connected && f && <p className="text-sm text-ink-3">{tx("This machine is offline. Shown as it last reported it.")}</p>}
      {look.error && <Warn alert>{problemText(look.error)}</Warn>}
      {f && <Refused folder={f} />}
    </section>
  );
}

function Refused({ folder: f }: { folder: PluginFolder }) {
  return (
    <>
      {f.error && <Warn alert>{tr(f.error)}</Warn>}
      {f.problems.length > 0 && (
        <ul aria-label={tx("Not taken from the folder")} className="space-y-2">
          {f.problems.map((p) => (
            <li key={`${p.folder}/${p.issues[0]?.path}`}>
              <Warn>
                <p className="font-medium">{tx("“{0}” was not taken:", p.folder)}</p>
                <ul className="list-disc pl-4">
                  {p.issues.map((x, i) => <li key={i}>{issueText(x.code)}{x.path && <> (<code className="mono">{x.path}</code>)</>}: {tr(x.message)}</li>)}
                </ul>
              </Warn>
            </li>
          ))}
        </ul>
      )}
      {f.skipped.length > 0 && <p className="text-xs text-ink-3">{tx("No plugin and no skill: {0}", f.skipped.join(", "))}</p>}
    </>
  );
}
