import { Paperclip } from "lucide-react";
import { Link } from "react-router";
import { useProjects, useWorkspaces } from "@/api/queries";
import { Body, Page, PageHeader } from "@/components/layout";
import { Gate } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Reader } from "@/features/knowledge/reader";
import { TidyDialog } from "@/features/knowledge/tidy-dialog";
import { WorkspaceKnowledge } from "@/features/knowledge/workspace";
import { UrlSearch } from "@/features/filters";
import { useFilters } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { useTo, useWorkspaceFilter } from "@/lib/nav";

export default function KnowledgePage() {
  const q = useProjects();
  const workspaces = useWorkspaces();
  const chosen = useWorkspaceFilter();
  const { get } = useFilters();
  const to = useTo();
  const needle = get("q")?.toLowerCase();
  return (
    <Page>
      <PageHeader title={tx("Knowledge and rules")} intro={tx("The documents that agents read before they decide something, and the rules they follow. The workspace has a common part, and each project can add its own.")}
        actions={<Button asChild><Link to={to("/files")}><Paperclip />{tx("Files you gave")}</Link></Button>}>
        <UrlSearch placeholder={tx("Find a source")} />
      </PageHeader>
      <Body>
        <div className="space-y-10">
          <Gate q={workspaces}>
            {(ws) => <Gate q={q}>
              {(all) => ws.filter((w) => !chosen || w.id === chosen).map((w) => <WorkspaceKnowledge key={w.id} w={w} titled={!chosen} projects={all.filter((p) => p.workspace_id === w.id)} needle={needle} />)}
            </Gate>}
          </Gate>
        </div>
      </Body>
      <Reader />
      <TidyDialog />
    </Page>
  );
}
