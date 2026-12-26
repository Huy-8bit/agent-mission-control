import { useAgent } from "@/api/queries";
import type { Usage } from "@/api/types";
import { KV } from "@/components/layout";
import { Gate } from "@/components/states";
import { MORE, SimulatedBadge, Unknown } from "@/components/status";
import { Drawer, Tip } from "@/components/ui/overlay";
import { formatCompact, formatInt, formatUsd } from "@/lib/format";
import { tx } from "@/lib/i18n";
import { AgentInspector } from "../monitor/inspector";
import { agentLabel } from "../monitor/model";

export function AgentDrawer({ id, onClose, onAgent, hideSession }: { id: string | undefined; onClose: () => void; onAgent?: (id: string) => void; hideSession?: boolean }) {
  const q = useAgent(id);
  return (
    <Drawer open={!!id} onClose={onClose} width={520} title={q.data ? <><span className="truncate">{agentLabel(q.data)}</span>{q.data.simulated && <SimulatedBadge />}</> : tx("Agent")}>
      <Gate q={q}>{(a) => <AgentInspector a={a} onAgent={onAgent} hideSession={hideSession} />}</Gate>
    </Drawer>
  );
}

export function UsageTable({ usage }: { usage: Usage | null }) {
  if (!usage) return <p className="text-sm text-ink-3">{tx("Not available. The provider has not reported token usage.")}</p>;
  return (
    <KV items={[
      [tx("Input tokens"), <span key="i" className="tnum">{formatInt(usage.input_tokens)}</span>],
      [tx("Output tokens"), <span key="o" className="tnum">{formatInt(usage.output_tokens)}</span>],
      [tx("Cache read"), <span key="r" className="tnum">{formatInt(usage.cache_read_tokens)}</span>],
      [tx("Cache written"), <span key="w" className="tnum">{formatInt(usage.cache_creation_tokens)}</span>],
      [tx("Cost"), <Cost key="c" usd={usage.estimated_cost_usd} />],
    ]} />
  );
}
export function Cost({ usd }: { usd: number | null }) {
  if (usd === null) return <Unknown why={tx("Not available: no reliable price or usage data.")} />;
  return <Tip content={tx("An estimate. It is not a bill.")}><span {...MORE} className="tnum rounded-sm">≈ {formatUsd(usd)}</span></Tip>;
}
export const tokensOf = (u: Usage | null) => (u ? formatCompact(u.input_tokens + u.output_tokens) : null);
