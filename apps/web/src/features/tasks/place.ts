import type { StageTask, TaskDetail } from "@/api/types";

/** Tabs of the task page. */
export const TABS = ["stages", "overview", "brief", "conversation", "plan", "agents", "timeline", "changes", "files", "artifacts", "approvals", "logs", "runs", "dependencies", "sessions", "merge"] as const;
export type TabId = (typeof TABS)[number];
export type LogView = "steps" | "tools" | "events";

/** Links that were written for the earlier page keep working. */
const OLD: Record<string, { tab: TabId; view?: LogView }> = { steps: { tab: "logs", view: "steps" }, tools: { tab: "logs", view: "tools" }, events: { tab: "logs", view: "events" }, assignments: { tab: "plan" }, attempts: { tab: "runs" }, context: { tab: "brief" } };

export function placeOf(tab: string | undefined, view: string | undefined, offered: readonly TabId[]): { tab: TabId; view: LogView } {
  const old = tab ? OLD[tab] : undefined;
  const at = old?.tab ?? offered.find((x) => x === tab);
  return { tab: at && offered.includes(at) ? at : (offered[0] ?? "overview"), view: old?.view ?? (view === "tools" || view === "events" ? view : "steps") };
}

/** Stages in columns: those of one column can work at the same time. */
export function stageColumns(stages: readonly StageTask[]): StageTask[][] {
  const byKey = new Map(stages.map((s) => [s.stage?.key ?? "", s]));
  const depth = new Map<string, number>();
  const list = [...stages].sort((a, b) => (a.stage?.index ?? 0) - (b.stage?.index ?? 0));
  list.forEach((s, i) => {
    const before = waitsFor(s, list, i).map((k) => (byKey.has(k) ? (depth.get(k) ?? 0) : -1));
    depth.set(s.stage?.key ?? "", Math.max(-1, ...before) + 1);
  });
  const out: StageTask[][] = [];
  for (const s of list) (out[depth.get(s.stage?.key ?? "") ?? 0] ??= []).push(s);
  return out.filter(Boolean);
}
function waitsFor(s: StageTask, list: readonly StageTask[], i: number): string[] {
  const before = list[i - 1]?.stage?.key;
  return s.stage?.after ?? (before ? [before] : []);
}
/** Every stage whose result this one builds on, in order. */
export function stagesBefore(s: StageTask, stages: readonly StageTask[]): StageTask[] {
  const list = [...stages].sort((a, b) => (a.stage?.index ?? 0) - (b.stage?.index ?? 0));
  const found = new Set<string>();
  const walk = (x: StageTask) => {
    for (const k of waitsFor(x, list, list.indexOf(x))) {
      const y = list.find((z) => z.stage?.key === k);
      if (y && !found.has(y.id)) { found.add(y.id); walk(y); }
    }
  };
  walk(s);
  return list.filter((x) => found.has(x.id));
}

export const lastRun = (t: Pick<TaskDetail, "executions">) => t.executions.reduce<TaskDetail["executions"][number] | undefined>((a, b) => (a && a.attempt > b.attempt ? a : b), undefined);

/**
 * How a provider's own client opens the conversation of a session. Null: there is no command that
 * is known to work. Codex gives a run of Mission Control an ID of its own, which the session does
 * not carry, so only sessions that started elsewhere have one.
 */
export function clientCommand(s: { provider: string; simulated: boolean; managed: boolean; external_id: string }): string | null {
  if (s.simulated || !/^[\w-]+$/.test(s.external_id)) return null;
  if (s.provider === "claude-code") return `claude --resume ${s.external_id}`;
  if (s.provider === "codex" && !s.managed) return `codex resume ${s.external_id}`;
  return null;
}

/** The command that opens a session in a terminal. Only from parts that are safe to paste. */
export function resumeCommand(s: Parameters<typeof clientCommand>[0] & { cwd: string | null }): string | null {
  const command = clientCommand(s);
  if (!command || !s.cwd || /[\p{Cc}]/u.test(s.cwd)) return null;
  const dir = /^[\w./~-]+$/.test(s.cwd) ? s.cwd : `'${s.cwd.replaceAll("'", "'\\''")}'`;
  return `cd ${dir} && ${command}`;
}
