import type { CapabilityInfo } from "@/api/types";
import { Unknown } from "@/components/status";
import { cn } from "@/lib/cn";
import { tr, tx } from "@/lib/i18n";

const GROUPS: { title: string; items: [string, string][] }[] = [
  { title: tx("What can be seen"), items: [
    ["session_discovery", tx("Find sessions")], ["agent_lifecycle", tx("Agent lifecycle")], ["subagent_observation", tx("Sub-agents")], ["task_discovery", tx("Find tasks")], ["tool_observation", tx("Tool calls")], ["command_observation", tx("Commands")],
    ["file_observation", tx("File changes")], ["approval_observation", tx("See approval requests")], ["transcript_access", tx("Read the conversation")], ["artifact_access", tx("Results and artifacts")], ["usage_reporting", tx("Token usage")], ["cost_reporting", tx("Cost")], ["plan_usage", tx("Limits of the plan")], ["history_import", tx("Import history")],
  ] },
  { title: tx("What can be done"), items: [
    ["task_execution", tx("Run tasks")], ["session_cancel", tx("Stop a run")], ["session_pause", tx("Pause a session")], ["session_resume", tx("Resume a session")], ["approval_handling", tx("Answer approvals")], ["worktrees", tx("Work in a new Git worktree")], ["agent_definitions", tx("Sub-agents set up for a run")], ["run_callbacks", tx("Call back during a run")], ["live_messages", tx("Write to a running agent")], ["subagent_messages", tx("Write to a sub-agent")], ["tool_servers", tx("Tool servers (MCP)")], ["live_permission_mode", tx("Change the permission mode during a run")], ["network_guard", tx("Reach data only through plugins")],
  ] },
  { title: tx("What can be given to it"), items: [["image_input", tx("Pictures")], ["document_input", tx("PDF documents")], ["file_input", tx("Other files")]] },
];
const LEVEL: Record<CapabilityInfo["level"], { label: string; cls: string; fill: number }> = {
  full: { label: tx("Full"), cls: "text-ink", fill: 1 }, partial: { label: tx("Partial"), cls: "text-ink-2", fill: 0.5 }, experimental: { label: tx("Experimental"), cls: "text-ink-2", fill: 0.25 }, unsupported: { label: tx("Unsupported"), cls: "text-ink-3", fill: 0 },
};

/** The shape says the level as well, so it does not depend on the colour. */
function Pie({ fill }: { fill: number }) {
  return (
    <svg viewBox="0 0 12 12" className="size-3 shrink-0 -rotate-90" fill="none" stroke="currentColor" aria-hidden>
      <circle cx="6" cy="6" r="5" strokeWidth="1.2" />
      <circle cx="6" cy="6" r="2.500" strokeWidth="5" strokeDasharray={`${fill * 15.708} 15.708`} />
    </svg>
  );
}

export function Capabilities({ all }: { all: Record<string, CapabilityInfo> }) {
  const known = new Set(GROUPS.flatMap((g) => g.items.map(([id]) => id)));
  const extra = Object.keys(all).filter((k) => !known.has(k)).sort().map((k): [string, string] => [k, k.replaceAll("_", " ")]);
  const groups = extra.length ? [...GROUPS, { title: tx("Other"), items: extra }] : GROUPS;
  return (
    <div className="grid items-start gap-x-6 gap-y-4 lg:grid-cols-2 xl:grid-cols-3">
      {groups.map((g) => (
        <section key={g.title} aria-label={g.title}>
          <h4 className="mb-1 text-sm font-semibold">{g.title}</h4>
          <ul className="divide-y border-y">
            {g.items.map(([id, label]) => {
              const info = all[id];
              const l = info && LEVEL[info.level];
              return (
                <li key={id} className="py-1.5">
                  <p className="flex items-center gap-2"><span className="min-w-0 flex-1" title={id}>{label}</span>{l ? <span className={cn("inline-flex shrink-0 items-center gap-1.5 text-sm", l.cls)}><Pie fill={l.fill} />{l.label}</span> : <Unknown why={tx("The adapter does not declare this capability.")} />}</p>
                  {info?.note && <p className="text-sm text-ink-3">{tr(info.note)}</p>}
                </li>
              );
            })}
          </ul>
        </section>
      ))}
    </div>
  );
}
