import { GraduationCap, Plus, Puzzle } from "lucide-react";
import { useState } from "react";
import { Navigate, useSearchParams } from "react-router";
import { usePlugins, type Plugin } from "@/api/plugins";
import { useIsAdmin, useMachines } from "@/api/queries";
import type { Machine } from "@/api/types";
import { Body, Page, PageHeader } from "@/components/layout";
import { Empty, Gate } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Tab, Tabs, TabsContent, TabsList } from "@/components/ui/controls";
import { ConnectionDetail } from "@/features/plugins/detail";
import { Folder } from "@/features/plugins/folder";
import { Guide } from "@/features/plugins/guide";
import { groups, PluginRows } from "@/features/plugins/lists";
import { ByMachine, inFolder, nameOf, SignInWarning, shownMachines } from "@/features/plugins/machines";
import { Warn } from "@/features/plugins/parts";
import { InstallDialog, SkillRows } from "@/features/plugins/skills";
import { isSkill } from "@/features/plugins/words";
import { tx } from "@/lib/i18n";

type To = (path: "/plugins" | "/config", set: { tab?: "skills"; plugin?: string }) => { pathname: string; search: string };

/** What is installed for the agents. Addresses and logins are on the page Config. */
export default function PluginsPage() {
  const admin = useIsAdmin();
  const plugins = usePlugins();
  const machines = useMachines();
  const [params, setParams] = useSearchParams();
  const chosen = params.get("plugin"), tab = params.get("tab");
  const to: To = (pathname, set) => {
    const next = new URLSearchParams(params);
    next.delete("tab");
    next.delete("plugin");
    for (const [k, v] of Object.entries(set)) next.set(k, v);
    return { pathname, search: `?${next}` };
  };
  const go = (set: Parameters<To>[1]) => setParams(new URLSearchParams(to("/plugins", set).search));
  if (tab === "config") return <Navigate replace to={to("/config", chosen ? { plugin: chosen } : {})} />; // the address of before
  return (
    <Page>
      <PageHeader title={tx("Plugins & skills")} intro={tx("Tools and skills for your agents. Nothing here runs before you approve it on the machine.")} />
      <Body className="space-y-4">
        <SignInWarning />
        <Gate q={plugins}>
          {(list) => {
            if (!chosen) return <Lists list={list} machines={machines.data ?? []} admin={admin} tab={tab === "skills" ? "skills" : "plugins"} go={go} to={to} />;
            const one = list.find((p) => p.id === chosen);
            const back = () => go({ tab: "skills" });
            if (!one) return <Empty icon={GraduationCap} title={tx("This is not there any more")} action={<Button onClick={back}>{tx("All skills")}</Button>} />;
            if (!isSkill(one)) return <Navigate replace to={to("/config", { plugin: one.id })} />;
            const at = machines.data?.find((m) => m.id === one.machine_id);
            return <ConnectionDetail key={one.id} plugin={one} machine={nameOf(at, one.machine_id)} online={at?.connected === true} folder={inFolder(at, one)} admin={admin} onBack={back} />;
          }}
        </Gate>
        {machines.error && !machines.data && <Warn alert>{tx("The list of machines could not be loaded.")}</Warn>}
      </Body>
    </Page>
  );
}

function Lists({ list, machines, admin, tab, go, to }: { list: Plugin[]; machines: Machine[]; admin: boolean; tab: "plugins" | "skills"; go: (set: Parameters<To>[1]) => void; to: To }) {
  const [guide, setGuide] = useState<Plugin>();
  const [installing, setInstalling] = useState(false);
  const skills = list.filter(isSkill), tools = list.filter((p) => !isSkill(p));
  const shown = shownMachines(machines, list);
  const add = admin && <Button variant="primary" onClick={() => setInstalling(true)}><Plus />{tx("Install a skill")}</Button>;
  return (
    <Tabs value={tab} onValueChange={(v) => go(v === "skills" ? { tab: "skills" } : {})} className="space-y-4">
      <TabsList className="px-0">
        <Tab value="plugins" count={groups(tools).length}>{tx("Plugins")}</Tab>
        <Tab value="skills" count={skills.length}>{tx("Skills")}</Tab>
      </TabsList>
      <TabsContent value="plugins" className="space-y-4">
        {machines.filter((m) => shown.includes(m.id)).map((m) => <Folder key={m.id} machine={m} admin={admin} named={shown.length > 1} />)}
        <ByMachine list={tools} machines={machines} shown={shown}>
          {(rows) => <PluginRows list={rows} guide={setGuide} config={(g) => to("/config", g.all.length === 1 ? { plugin: g.all[0].id } : {})} />}
        </ByMachine>
        {!tools.length && <Empty icon={Puzzle} title={tx("No plugins yet")}>{tx("A plugin gives your agents tools, for example to read a database. docs/plugins.md says how to write one.")}</Empty>}
      </TabsContent>
      <TabsContent value="skills" className="space-y-4">
        <div className="flex flex-wrap items-start gap-3">
          <p className="min-w-0 flex-1 basis-72 text-sm text-ink-2">{tx("A skill is a text that teaches agents how to do something. Agents get it after you approved it and switched it on. You can also copy its folder into the plugin folder.")}</p>
          {skills.length > 0 && add}
        </div>
        <ByMachine list={skills} machines={machines} shown={shown}>
          {(rows, m) => <SkillRows rows={rows} machine={m} admin={admin} read={setGuide} open={(id) => go({ tab: "skills", plugin: id })} />}
        </ByMachine>
        {!skills.length && <Empty icon={GraduationCap} title={tx("No skills yet")} action={add || undefined}>{tx("Search skills.sh and SkillsMP, install from GitHub, write your own, or take a folder on the machine.")}</Empty>}
      </TabsContent>
      {guide && <Guide plugin={guide} onClose={() => setGuide(undefined)} />}
      {installing && <InstallDialog machines={machines} installed={list} onClose={() => setInstalling(false)} onOpen={(p) => { setInstalling(false); go({ tab: "skills", plugin: p.id }); }} />}
    </Tabs>
  );
}
