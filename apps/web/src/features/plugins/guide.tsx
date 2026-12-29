import { useState } from "react";
import { usePluginDocs, type Plugin } from "@/api/plugins";
import { Md } from "@/components/markdown";
import { Gate } from "@/components/states";
import { Select } from "@/components/ui/controls";
import { Dialog } from "@/components/ui/overlay";
import { tr, tx } from "@/lib/i18n";
import { ToolTag } from "./parts";
import { problemText, titleOf } from "./words";

/** The head of a SKILL.md is for programs. */
const body = (text: string) => text.replace(/^---\r?\n[\s\S]*?\r?\n---[^\n]*(?:\n|$)/, "");

/** What people read, and what the assistant and the agents read as well. */
export function Guide({ plugin: p, onClose }: { plugin: Plugin; onClose: () => void }) {
  const q = usePluginDocs(p.id, p.digest);
  const [path, setPath] = useState<string>();
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()} className="w-[min(94vw,860px)]" title={tx("Guide: {0}", titleOf(p))} description={tx("Written by the author. Your agents and the assistant read the same text.")}>
      {q.error && !q.data ? <p role="alert" className="text-sm">{problemText(q.error)}</p> : (
        <Gate q={q}>
          {(docs) => {
            const one = docs.find((d) => d.path === path) ?? docs[0];
            return (
              <div className="space-y-3">
                {docs.length > 1 && <Select label={tx("Document")} size="sm" className="w-80 max-w-full" value={one?.path} onChange={setPath} options={docs.map((d) => ({ value: d.path, label: d.path }))} />}
                {one ? <Md text={body(one.text)} /> : <p className="text-sm text-ink-3">{tx("The author wrote no guide. Agents see only the list of tools.")}</p>}
              </div>
            );
          }}
        </Gate>
      )}
      {p.manifest.tools.length > 0 && (
        <div className="mt-5 space-y-2 border-t pt-4">
          <h3 className="font-semibold">{tx("Tools")}</h3>
          <ul aria-label={tx("Tools")} className="space-y-2">
            {p.manifest.tools.map((t) => (
              <li key={t.name} className="[overflow-wrap:anywhere]">
                <p className="flex flex-wrap items-center gap-2"><code className="mono font-medium">{t.name}</code><ToolTag readOnly={t.read_only} /></p>
                <p className="text-sm text-ink-2">{tr(t.description)}</p>
              </li>
            ))}
          </ul>
        </div>
      )}
    </Dialog>
  );
}
