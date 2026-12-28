import { X } from "lucide-react";
import { useSession, useTask } from "@/api/queries";
import { Page, PageHeader } from "@/components/layout";
import { Button } from "@/components/ui/button";
import { Segmented } from "@/components/ui/controls";
import { UrlSearch } from "@/features/filters";
import { sessionLabel } from "@/features/monitor/model";
import { ArtifactsPanel } from "@/features/panels/artifacts";
import { ChangesPanel } from "@/features/panels/changes";
import { useFilters } from "@/lib/hooks";
import { useWhere } from "@/lib/nav";
import { tx } from "@/lib/i18n";

export default function ChangesPage() {
  const { get, set } = useFilters();
  const where = useWhere();
  const session_id = get("session"), task_id = session_id ? undefined : get("task");
  const session = useSession(session_id).data;
  const task = useTask(task_id).data;
  const view = get("view") === "artifacts" ? "artifacts" : "files";
  return (
    <Page>
      <PageHeader title={tx("Changes and artifacts")} intro={tx("Files that agents changed, and the reports they produced.")}>
        <Segmented label={tx("Show")} value={view} onChange={(v) => set({ view: v === "files" ? undefined : v, q: undefined })} options={[{ value: "files", label: tx("Changed files") }, { value: "artifacts", label: tx("Artifacts") }]} />
        {(session_id ?? task_id) && <Button className="h-auto min-h-8 max-w-full whitespace-normal" title={tx("Remove this filter")} onClick={() => set({ session: undefined, task: undefined })}><span className="min-w-0 [overflow-wrap:anywhere]">{session_id ? (session ? sessionLabel(session) : tx("Selected session")) : (task?.title ?? tx("Selected task"))}</span><X /></Button>}
        {view === "files" && <UrlSearch placeholder={tx("Filter by path")} />}
      </PageHeader>
      <div className="min-h-0 flex-1 bg-surface">
        {view === "files" ? <ChangesPanel scope={{ session_id, task_id }} where={where} q={get("q") ?? ""} showOrigin /> : <ArtifactsPanel scope={{ ...where, session_id, task_id }} />}
      </div>
    </Page>
  );
}
