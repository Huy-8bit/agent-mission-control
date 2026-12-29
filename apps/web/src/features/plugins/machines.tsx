import type { ReactNode } from "react";
import type { Plugin } from "@/api/plugins";
import { useMe } from "@/api/queries";
import type { Machine } from "@/api/types";
import { shortId } from "@/lib/format";
import { tx } from "@/lib/i18n";
import { Warn } from "./parts";

export const nameOf = (m: Machine | undefined, id: string) => (m ? m.display_name || m.hostname : shortId(id));

/** The folder in the plugin folder of the machine that this comes from. */
export const inFolder = (m: Machine | undefined, p: Plugin) => m?.health.plugin_folder?.found.find((f) => f.name === p.name)?.folder;

/** A machine that is off and has nothing is only noise next to others. */
export const shownMachines = (machines: Machine[], list: Plugin[]) =>
  [...new Set([...machines.filter((m) => m.connected || m.health.plugin_folder).map((m) => m.id), ...list.map((p) => p.machine_id)])];

/** What each machine has, with its name when there are several. */
export function ByMachine({ list, machines, shown, children }: { list: Plugin[]; machines: Machine[]; shown: string[]; children: (rows: Plugin[], m: Machine | undefined) => ReactNode }) {
  return shown.map((id) => {
    const m = machines.find((x) => x.id === id), here = list.filter((p) => p.machine_id === id);
    if (!here.length) return null;
    return (
      <div key={id} className="space-y-2">
        {shown.length > 1 && <h2 className="font-semibold [overflow-wrap:anywhere]">{nameOf(m, id)}</h2>}
        {children(here, m)}
      </div>
    );
  });
}

export function SignInWarning() {
  const me = useMe();
  return me.data?.login_required === false && <Warn>{tx("Sign-in is off: any program on this computer can call the page's API. That is why an approval always happens in a window on the machine.")}</Warn>;
}
