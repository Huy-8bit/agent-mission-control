import type { Permission, PreviewItem } from "@/api/transfer";
import { tx } from "@/lib/i18n";

const KINDS: Record<PreviewItem["kind"], string> = { role: tx("Agent"), workflow: tx("Workflow"), workspace: tx("Workspace"), project: tx("Project"), settings: tx("Settings") };
export const kindName = (k: PreviewItem["kind"]) => KINDS[k];
export const itemName = (i: PreviewItem) => (i.kind === "settings" ? tx("Settings") : i.name);

const FIELDS: Record<string, string> = {
  name: tx("Name"),
  description: tx("Description"),
  instructions: tx("Instructions"),
  stage_instructions: tx("Instructions of a step"),
  stages: tx("Workflow steps"),
  model: tx("Model"),
  subagent_model: tx("Model of the sub-agents"),
  effort: tx("Effort"),
  tools: tx("Tools"),
  skills: tx("Skills"),
  subagent: tx("Works as a sub-agent"),
  read_only: tx("Read only"),
  edits_files: tx("May edit files"),
  rules: tx("Rules"),
  knowledge: tx("Documents"),
  workspace: tx("Workspace"),
  machine: tx("Machine"),
  root: tx("Folder"),
  role_agents: tx("Agents used for roles"),
  workflow: tx("Workflow"),
  execution_enabled: tx("Agents may run here"),
  default_permission_mode: tx("Usual permission mode"),
  max_concurrent_executions: tx("Tasks at the same time"),
  approval_timeout_sec: tx("Seconds to wait for an approval"),
  stale_after_min: tx("Minutes until a session counts as silent"),
  notify: tx("Notifications"),
};
/** A field that a newer server knows keeps its own name. */
export const fieldName = (f: string) => (Object.hasOwn(FIELDS, f) ? (FIELDS[f] as string) : f);
export const whatName = (w: Permission["what"]) => fieldName(w);

const LABELS: Record<string, string> = { Role: tx("Role"), "Waits for": tx("Waits for"), Model: tx("Model"), Effort: tx("Effort"), "A person approves the result": tx("A person approves the result"), "Its agent must say that it passes": tx("Its agent must say that it passes") };
const WORDS: Record<string, string> = { "the stage before": tx("the stage before"), nothing: tx("nothing"), "that of the role": tx("that of the role"), Yes: tx("Yes"), No: tx("No") };
/** The server writes one line for each field of a step. Its own words are translated; names from the file stay. */
const steps = (text: string) => text.replace(/^ {3}([A-Za-z ]+): (.*)$/gm, (line, label: string, v: string) => {
  if (!Object.hasOwn(LABELS, label)) return line;
  const own = label !== "Role" && Object.hasOwn(WORDS, v);
  return `   ${LABELS[label]}: ${own ? WORDS[v] : v}`;
});

/** The few values that the server writes itself are translated. Everything else is shown exactly as it is in the file. */
export function valueText({ what, value }: Permission): string {
  const removed = "Removed. Until now: ";
  if (value.startsWith(removed)) return tx("Removed. Until now: {0}", value.slice(removed.length));
  if ((what === "edits_files" || what === "execution_enabled" || what === "subagent") && (value === "Yes" || value === "No")) return value === "Yes" ? tx("Yes") : tx("No");
  if (what === "tools" && value === "All tools") return tx("All tools");
  if (what === "stages") return steps(value);
  return value;
}

// Characters that a person does not see, or that turn the reading order around: an agent reads them all the same.
const HIDDEN = /(?![\t\n\r])(?:[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\u115F\u1160\u2800\u3164\uFFA0]|\u034F|\u17B4|\u17B5|[\u{E0100}-\u{E01EF}])/gu;
export const visible = (s: string) => s.replace(HIDDEN, (c) => `⟨U+${(c.codePointAt(0) ?? 0).toString(16).toUpperCase().padStart(4, "0")}⟩`);
export const hasHidden = (s: string) => visible(s) !== s;
