import { Check, Copy, KeyRound, Plug, Server } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import type { ProviderStatus } from "@/api/types";
import { useProviders } from "@/api/queries";
import { Body, CARD, Disclosure, PageHeader, Section, useCopy } from "@/components/layout";
import { SettingsFrame } from "@/features/settings/frame";
import { Empty, Gate } from "@/components/states";
import { SimulatedBadge, StatusIcon, Unknown, Val } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Capabilities } from "@/features/monitor/capabilities";
import { useMachineWords } from "@/features/shell/machines";
import { cn } from "@/lib/cn";
import { tr, tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";

/** One state per provider on a machine: what a person has to do next comes first. */
function stateOf(p: ProviderStatus): { status: string; text: string } {
  if (!p.machine_connected) return { status: "STALE", text: tx("Machine offline") };
  if (!p.installed) return { status: "UNKNOWN", text: tx("Not installed") };
  if (p.logged_in === false) return { status: "WAITING_FOR_USER", text: tx("Signed out") };
  return { status: "COMPLETED", text: p.logged_in ? tx("Signed in") : tx("Installed") };
}

export default function IntegrationsPage() {
  const q = useProviders();
  return (
    <SettingsFrame>
      <PageHeader title={tx("Integrations")} intro={tx("The AI tools on your machines, what Mission Control can see of each and do with it, and how to connect another machine.")} />
      <Body className="space-y-4">
          <p className={cn(CARD, "flex items-start gap-2.5 p-3 text-sm text-ink-2")}><KeyRound className="mt-0.5 size-4 shrink-0 text-ink-3" aria-hidden /><span><span className="font-medium text-ink">{tx("No API key is needed.")}</span> {tx("Runs use the provider's own client on the machine, with the subscription that is signed in there. Mission Control never sees or stores that sign-in.")}</span></p>
          <Gate q={q}>
            {(rows) => rows.length ? <div className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,640px),1fr))] items-start gap-4">{rows.map((p) => <Provider key={p.machine_id + p.descriptor.id} p={p} />)}</div>
              : <Section title={tx("Capabilities")}><Empty icon={Plug} title={tx("No provider connected")}>{tx("Capabilities are declared by the collector of each machine. Follow the setup below.")}</Empty></Section>}
          </Gate>
          <Setup />
      </Body>
    </SettingsFrame>
  );
}

function Provider({ p }: { p: ProviderStatus }) {
  const { many } = useMachineWords();
  const s = stateOf(p);
  const fact = (label: string, value: ReactNode) => <div><dt className="text-xs text-ink-3">{label}</dt><dd className="flex min-h-5 items-center gap-1.5">{value}</dd></div>;
  return (
    <section aria-label={`${p.descriptor.name}, ${p.machine_name}`} className={cn(CARD, "min-w-0 p-3")}>
      <header className="flex flex-wrap items-center gap-2">
        <Plug className="size-4 text-ink-3" aria-hidden />
        <h2 className="text-md font-semibold">{p.descriptor.name}</h2>{p.descriptor.simulated && <SimulatedBadge />}
        {many && <span className="flex items-center gap-1 text-sm text-ink-2"><Server className="size-3.5 text-ink-3" aria-hidden />{p.machine_name}</span>}
        <span className="ml-auto flex items-center gap-1.5"><StatusIcon status={s.status} />{s.text}</span>
      </header>
      <dl className="mt-3 grid grid-cols-2 gap-3 sm:grid-cols-4">
        {fact(tx("Installed"), p.installed ? tx("Yes") : tx("No"))}
        {fact(tx("Version"), <Val className="mono">{p.version}</Val>)}
        {fact(tx("Signed in"), p.logged_in === null ? <Unknown why={tx("The provider's client does not say.")} /> : p.logged_in ? tx("Yes") : tx("No"))}
        {fact(tx("Last event"), p.last_event_at ? <RelTime at={p.last_event_at} /> : <span className="text-ink-3">{tx("None yet")}</span>)}
      </dl>
      {p.detail && <p className="mt-2 text-sm text-ink-2">{tr(p.detail)}</p>}
      {p.machine_connected && p.installed && p.logged_in === false && <p className="mt-2 text-sm text-warn">{tx("Sign in with the provider's own client on this machine. Tasks cannot run there until then.")}</p>}
      <div className="mt-3 border-t pt-2"><Disclosure defaultOpen storeKey={`amc.integrations.capabilities.${p.descriptor.id}`} summary={<span className="font-medium">{tx("Capabilities")}</span>}><Capabilities all={p.descriptor.capabilities} /></Disclosure></div>
    </section>
  );
}

function Code({ children }: { children: string }) {
  const { done, copy } = useCopy();
  return (
    <div className="flex items-start gap-1 rounded-md border bg-bg">
      <pre tabIndex={0} className="mono min-w-0 flex-1 px-2.5 py-1.5 whitespace-pre-wrap [overflow-wrap:anywhere]">{children}</pre>
      <Button variant="ghost" size="iconSm" className="m-0.5" aria-label={tx("Copy")} onClick={() => copy(children)}>{done ? <Check className="text-ok" /> : <Copy />}</Button>
    </div>
  );
}

function Setup() {
  const to = useTo();
  const step = "space-y-1.5 [&>p]:text-ink-2";
  return (
    <div className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,480px),1fr))] items-start gap-4">
      <Section title={tx("Connect another machine")}>
        <ol className="space-y-4">
          <li className={step}><p>{tx("1. Create a token with the role “collector” under Tokens. Each machine needs its own.")} <Link className="text-accent hover:underline" to={to("/settings/tokens")}>{tx("Open the tokens")}</Link></p></li>
          <li className={step}><p>{tx("2. Write the collector's configuration on that machine. The token is read from the terminal, so it does not stay in the shell history.")}</p><Code>{`amc-collector init --server ${window.location.origin} --token -`}</Code></li>
          <li className={step}><p>{tx("3. Start the collector.")}</p><Code>amc-collector run</Code></li>
        </ol>
      </Section>
      <Section title={tx("Observe sessions of Claude Code")}>
        <ol className="space-y-4">
          <li className={step}><p>{tx("1. Print the hooks to see what would be added. Nothing is changed.")}</p><Code>amc integrate claude-code</Code></li>
          <li className={step}><p>{tx("2. Add them to the settings file you name. A backup is made next to it.")}</p><Code>amc integrate claude-code --write --settings-file ~/.claude/settings.json</Code></li>
          <li className={step}><p>{tx("The hooks only observe: they return nothing and cannot block the agent. To take them out again:")}</p><Code>amc integrate claude-code --remove --settings-file ~/.claude/settings.json</Code></li>
        </ol>
      </Section>
      <Section title={tx("Observe sessions of Codex")}>
        <div className="space-y-2 text-ink-2">
          <p>{tx("Nothing to install. The collector reads the sessions from the logs of Codex.")}</p>
          <p>{tx("Runs use the login of the Codex that is installed on the machine. Codex cannot ask you during a run; its sandbox limits what it may do, as the permission mode says.")}</p>
        </div>
      </Section>
      <Section title={tx("Chats in an MCP client")}>
        <p className="mb-2 text-ink-2">{tx("Chats in an MCP client cannot be observed. The client can report tasks and progress itself: add this server to it. Its tasks arrive in Inbox. For another workspace, or if this server asks for a login, create a token with the role “mcp” and set it as AMC_MCP_TOKEN.")}</p>
        <Code>amc mcp</Code>
      </Section>
      <Section title={tx("Run tasks on a machine")}>
        <p className="mb-2 text-ink-2">{tx("Off until you allow a project directory on that machine. Run this in the Mission Control folder, then restart the collector:")}</p>
        <Code>{`./bin/amc-collector allow ${tx("/path/to/project")}`}</Code>
      </Section>
    </div>
  );
}
