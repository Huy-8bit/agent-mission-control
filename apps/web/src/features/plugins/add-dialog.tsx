import { FileArchive, FolderOpen } from "lucide-react";
import { useRef, useState } from "react";
import { chooseFolder, sendZip, usePluginAction, type Imported, type Plugin } from "@/api/plugins";
import { useMachines } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/controls";
import { Dialog } from "@/components/ui/overlay";
import { lang, tr, tx } from "@/lib/i18n";
import { Warn } from "./parts";
import { issueText, problemText } from "./words";

/** Import a new plugin, or with `replace` a new version of one. */
export function AddDialog({ replace, onClose, onOpen }: { replace?: Plugin; onClose: () => void; onOpen: (id: string) => void }) {
  const machines = useMachines();
  const connected = (machines.data ?? []).filter((m) => m.connected);
  const [chosen, setChosen] = useState<string>();
  const machine = replace?.machine_id ?? chosen ?? (connected.length === 1 ? connected[0]?.id : undefined);
  const online = connected.find((m) => m.id === machine);
  const input = useRef<HTMLInputElement>(null);
  const zip = usePluginAction(sendZip);
  const folder = usePluginAction(chooseFolder);
  const [way, setWay] = useState<"zip" | "folder">("zip");
  const action = way === "zip" ? zip : folder;
  const busy = zip.isPending || folder.isPending;
  const name = online ? online.display_name || online.hostname : "";
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()} title={replace ? tx("Update “{0}”", replace.key) : tx("Add plugin")}
      description={tx("A new or updated plugin stays off until you approve it on the machine.")} className="w-[min(94vw,640px)]">
      <div className="space-y-3">
        {!replace && (
          <div>
            <p className="mb-1 text-sm font-medium text-ink-2" aria-hidden>{tx("Machine")}</p>
            <Select label={tx("Machine")} value={machine} placeholder={tx("Choose a machine")} onChange={setChosen} disabled={busy}
              options={(machines.data ?? []).map((m) => ({ value: m.id, label: m.connected ? m.display_name || m.hostname : tx("{0} (offline)", m.display_name || m.hostname), disabled: !m.connected }))} />
          </div>
        )}
        {machines.data && !online && <Warn>{connected.length ? tx("Choose a connected machine.") : tx("No machine is connected. Start the collector, then try again.")}</Warn>}
        {machines.error && !machines.data && <Warn alert>{tx("The list of machines could not be loaded.")}</Warn>}
        <input ref={input} type="file" accept=".zip,application/zip" aria-label={tx("Plugin zip file")} className="sr-only" tabIndex={-1}
          onChange={(e) => {
            const file = e.target.files?.[0];
            e.target.value = "";
            if (file && machine) { setWay("zip"); folder.reset(); zip.mutate({ machine_id: machine, file, replace: replace?.id }); }
          }} />
        <div className="flex flex-wrap gap-2">
          <Button variant="primary" disabled={!online || busy} onClick={() => input.current?.click()}><FileArchive />{tx("Upload a zip file")}</Button>
          <Button disabled={!online || busy} onClick={() => { if (!machine) return; setWay("folder"); zip.reset(); folder.mutate({ machine_id: machine, replace: replace?.id, language: lang }); }}><FolderOpen />{tx("Choose a folder on the machine")}</Button>
        </div>
        {busy && <p role="status" className="text-sm text-ink-2">{way === "folder" ? tx("A window is open on {0}. Choose the folder there. This page waits.", name) : tx("Sending and checking the plugin…")}</p>}
        {action.error && <Warn alert>{problemText(action.error)}</Warn>}
        {action.data && <Outcome result={action.data} onOpen={onOpen} />}
      </div>
    </Dialog>
  );
}

function Outcome({ result: r, onOpen }: { result: Imported; onOpen: (id: string) => void }) {
  return (
    <div className="space-y-2">
      {r.cancelled && <p role="status" className="text-sm text-ink-2">{tx("No folder was chosen. Nothing changed.")}</p>}
      {r.plugin && (
        <div role="status" className="space-y-2 rounded-md bg-ok-soft px-3 py-2 text-sm">
          <p className="[overflow-wrap:anywhere]">{tx("“{0}” {1} was imported. It does not run until you approve it.", r.plugin.name, r.plugin.version)}</p>
          <Button size="sm" onClick={() => r.plugin && onOpen(r.plugin.id)}>{tx("Set up and approve")}</Button>
        </div>
      )}
      {r.issues.length > 0 && (
        <div role="alert" className="rounded-md border border-err">
          <h3 className="border-b bg-err-soft px-3 py-1.5 text-sm font-semibold">{r.plugin ? tx("Problems ({0})", r.issues.length) : tx("The plugin was refused ({0} problems)", r.issues.length)}</h3>
          <ul aria-label={tx("Problems of the plugin")} className="max-h-[40vh] divide-y overflow-y-auto">
            {r.issues.map((i, n) => (
              <li key={n} className="px-3 py-2 text-sm [overflow-wrap:anywhere]">
                <p className="font-medium">{issueText(i.code)} <code className="mono text-ink-3">{i.code}</code></p>
                <p className="mono text-ink-2">{i.path || tx("The whole plugin")}</p>
                <p className="text-ink-2">{tr(i.message)}</p>
              </li>
            ))}
          </ul>
        </div>
      )}
      {r.ignored.length > 0 && (
        <div className="text-sm">
          <h3 className="font-medium">{tx("Left out ({0})", r.ignored.length)}</h3>
          <ul aria-label={tx("Files that were left out")} className="mono max-h-32 overflow-y-auto text-ink-3 [overflow-wrap:anywhere]">{r.ignored.map((f) => <li key={f}>{f}</li>)}</ul>
        </div>
      )}
    </div>
  );
}
