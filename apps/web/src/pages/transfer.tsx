import { Lock } from "lucide-react";
import { useIsAdmin } from "@/api/queries";
import { Body, PageHeader } from "@/components/layout";
import { Empty } from "@/components/states";
import { Segmented } from "@/components/ui/controls";
import { SettingsFrame } from "@/features/settings/frame";
import { ExportPanel } from "@/features/transfer/export-panel";
import { ImportPanel } from "@/features/transfer/import-panel";
import { useStored } from "@/lib/hooks";
import { tx } from "@/lib/i18n";

export default function TransferPage() {
  const admin = useIsAdmin();
  const [mode, setMode] = useStored<"save" | "load">("amc.transfer.mode", "save");
  return (
    <SettingsFrame>
      <PageHeader title={tx("Move the setup to another machine")} intro={tx("Save the agents, workflows, workspaces and projects of this Mission Control as one file, and load it on another.")} />
      <Body className="space-y-4">
        {admin ? (
          <>
            <Segmented label={tx("Direction")} value={mode} onChange={setMode} options={[{ value: "save", label: tx("Save to a file") }, { value: "load", label: tx("Load a file") }]} />
            {/* Both stay mounted, so that looking at the other side does not lose what was set. */}
            <div hidden={mode !== "save"}><ExportPanel /></div>
            <div hidden={mode !== "load"}><ImportPanel /></div>
          </>
        ) : <Empty icon={Lock} title={tx("You may only look")}>{tx("Saving and loading the setup needs an administrator. Sign in with an administrator code.")}</Empty>}
      </Body>
    </SettingsFrame>
  );
}
