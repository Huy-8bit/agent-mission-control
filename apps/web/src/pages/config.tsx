import { SlidersHorizontal } from "lucide-react";
import { Link, Navigate, useSearchParams } from "react-router";
import { usePlugins } from "@/api/plugins";
import { useIsAdmin, useMachines, useSettings } from "@/api/queries";
import { Body, Page, PageHeader } from "@/components/layout";
import { Empty, Gate } from "@/components/states";
import { Button } from "@/components/ui/button";
import { ConnectionDetail } from "@/features/plugins/detail";
import { Connections } from "@/features/plugins/lists";
import { ByMachine, inFolder, nameOf, SignInWarning, shownMachines } from "@/features/plugins/machines";
import { Warn } from "@/features/plugins/parts";
import { isSkill } from "@/features/plugins/words";
import { tx } from "@/lib/i18n";

/** The connections of the plugins: address, login, approval and where agents may use them. */
export default function ConfigPage() {
  const admin = useIsAdmin();
  const plugins = usePlugins();
  const machines = useMachines();
  const through = useSettings().data?.data_through_plugins;
  const [params, setParams] = useSearchParams();
  const chosen = params.get("plugin");
  const go = (id?: string) => { const next = new URLSearchParams(params); if (id) next.set("plugin", id); else next.delete("plugin"); setParams(next); };
  return (
    <Page>
      <PageHeader title={tx("Config")} intro={tx("One connection for each environment or system: its address, its login, and where agents may use it.")} />
      <Body className="space-y-4">
        <SignInWarning />
        <Gate q={plugins}>
          {(all) => {
            if (chosen) {
              const one = all.find((p) => p.id === chosen);
              if (!one) return <Empty icon={SlidersHorizontal} title={tx("This is not there any more")} action={<Button onClick={() => go()}>{tx("All connections")}</Button>} />;
              if (isSkill(one)) { const next = new URLSearchParams(params); next.set("tab", "skills"); return <Navigate replace to={{ pathname: "/plugins", search: `?${next}` }} />; }
              const at = machines.data?.find((m) => m.id === one.machine_id);
              return <ConnectionDetail key={one.id} plugin={one} machine={nameOf(at, one.machine_id)} online={at?.connected === true} folder={inFolder(at, one)} admin={admin} onBack={() => go()} />;
            }
            const list = all.filter((p) => !isSkill(p)), known = machines.data ?? [];
            const change = <Link className="text-accent hover:underline" to="/settings/execution">{tx("Change this in the settings")}</Link>;
            return (
              <>
                {through === true && <p className="text-sm text-ink-2">{tx("Agents reach these systems only through a plugin.")} {change}</p>}
                {through === false && <p className="text-sm text-ink-2">{tx("Agents may also reach these systems directly.")} {change}</p>}
                <ByMachine list={list} machines={known} shown={shownMachines(known, list)}>
                  {(rows, m) => <Connections list={rows} online={m?.connected === true} admin={admin} open={go} />}
                </ByMachine>
                {!list.length && <Empty icon={SlidersHorizontal} title={tx("No connections yet")}>{tx("Add a plugin first. Its connection then appears here.")}</Empty>}
              </>
            );
          }}
        </Gate>
        {machines.error && !machines.data && <Warn alert>{tx("The list of machines could not be loaded.")}</Warn>}
      </Body>
    </Page>
  );
}
