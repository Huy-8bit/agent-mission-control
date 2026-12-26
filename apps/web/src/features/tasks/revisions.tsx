import { History } from "lucide-react";
import { useState } from "react";
import { useRevisions } from "@/api/queries";
import type { TaskDetail } from "@/api/types";
import { Disclosure } from "@/components/layout";
import { Md } from "@/components/markdown";
import { Gate } from "@/components/states";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Dialog } from "@/components/ui/overlay";
import { tx } from "@/lib/i18n";

/** What the request said before it was changed, and who changed it. */
export function Revisions({ id }: { id: string }) {
  const q = useRevisions(id);
  return (
    <Gate q={q}>
      {(all) => (
        <ol aria-label={tx("Earlier versions")} className="space-y-2">
          {[...all].sort((a, b) => b.revision - a.revision).map((r) => (
            <li key={r.revision} className="rounded-lg border bg-bg px-3 py-2">
              <Disclosure summary={<span className="min-w-0 text-left"><span className="font-medium text-ink">{tx("Version {0}", r.revision)}</span> · {tx("replaced by {0}", r.replaced_by)} · <RelTime at={r.replaced_at} className="tnum" />{r.message_id && ` · ${tx("the running agent was told")}`}</span>}>
                <p className="font-medium [overflow-wrap:anywhere]">{r.title}</p>
                {r.description ? <Md text={r.description} /> : <p className="text-sm text-ink-3">{tx("No description was written.")}</p>}
                {r.acceptance_criteria.length > 0 && <ul className="mt-1.5 list-disc pl-5 text-sm">{r.acceptance_criteria.map((c, i) => <li key={i} className="[overflow-wrap:anywhere]">{c.text}</li>)}</ul>}
              </Disclosure>
            </li>
          ))}
        </ol>
      )}
    </Gate>
  );
}

export function RevisionsButton({ t }: { t: TaskDetail }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button variant="ghost" size="sm" onClick={() => setOpen(true)}><History />{tx("Changed {0} times", t.revision_count)}</Button>
      <Dialog open={open} onOpenChange={setOpen} title={tx("Earlier versions of the request")} description={tx("The present version is on the task page.")} className="w-[min(96vw,680px)]"><Revisions id={t.id} /></Dialog>
    </>
  );
}
