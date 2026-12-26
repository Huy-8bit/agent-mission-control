import type { AgentRole, AgentRoleInput } from "@/api/types";
import { tx } from "@/lib/i18n";
import type { ImportRow } from "./import-dialog";
import { freeName, isRecord, str, strings } from "./transfer";

export type RoleInput = Required<AgentRoleInput>;
export const BLANK: RoleInput = { key: "", name: "", description: "", instructions: "", model: "", effort: "", read_only: false, subagent: true, tools: [], skills: [] };
export const inputOf = (r: AgentRoleInput): RoleInput => ({ key: r.key, name: r.name, description: r.description, instructions: r.instructions, model: r.model, effort: r.effort, read_only: r.read_only, subagent: r.subagent, tools: r.tools ?? [], skills: r.skills ?? [] });

export const KEY = /^[a-z][a-z0-9-]{0,39}$/;
export const MODEL = /^(?:@(?:strong|balanced|fast)|[A-Za-z0-9][A-Za-z0-9._:/@[\]-]{0,99})?$/;
export const EFFORT = /^[a-z]{0,16}$/;
export const TOOL = /^[A-Za-z0-9][A-Za-z0-9_:*()., /-]{0,199}$/;

export type RoleErrors = Partial<Record<keyof RoleInput, string>>;
/** The rules of the server, checked here first so that a mistake is shown at once. */
export function roleErrors(x: RoleInput, others: readonly Pick<AgentRole, "key">[]): RoleErrors {
  const e: RoleErrors = {};
  if (!KEY.test(x.key)) e.key = tx("Small letters, digits and hyphens, starting with a letter");
  else if (others.some((r) => r.key === x.key)) e.key = tx("Another agent has this key");
  if (!x.name.trim() || x.name.length > 80) e.name = tx("1 to 80 characters");
  if (!x.description.trim() || x.description.length > 1000) e.description = tx("1 to {0} characters", "1000");
  if (!x.instructions.trim() || x.instructions.length > 50_000) e.instructions = tx("1 to {0} characters", "50000");
  if (!MODEL.test(x.model)) e.model = tx("This is not the name of a model");
  if (!EFFORT.test(x.effort)) e.effort = tx("This is not an effort");
  if (x.tools.length > 100 || x.tools.some((t) => !TOOL.test(t))) e.tools = tx("One of these is not the name of a tool");
  if (x.skills.length > 50 || x.skills.some((t) => !TOOL.test(t))) e.skills = tx("One of these is not the name of a skill");
  return e;
}

export const LABEL: Record<keyof RoleInput, string> = {
  key: tx("Key"), name: tx("Name"), description: tx("When to use it"), instructions: tx("How it works"), model: tx("Model"), effort: tx("Effort"),
  read_only: tx("Does not edit files"), subagent: tx("Offered as a sub-agent"), tools: tx("Tools"), skills: tx("Skills"),
};

export function cloneRole(r: AgentRoleInput, roles: readonly AgentRole[]): RoleInput {
  const name = freeName(r.name, roles.map((x) => x.name));
  const base = r.key.replace(/-\d+$/, "").slice(0, 36);
  let n = 2;
  while (roles.some((x) => x.key === `${base}-${n}`)) n++;
  return { ...inputOf(r), key: `${base}-${n}`, name };
}

/** One row per entry of an import file: what is wrong with it, and what it would change. */
export function roleRows(items: readonly unknown[], roles: readonly AgentRole[]): ImportRow<RoleInput>[] {
  const seen = new Set<string>();
  return items.map((v, i) => {
    const problems: string[] = [];
    const o = isRecord(v) ? v : {};
    const input = { ...BLANK };
    for (const k of ["key", "name", "description", "instructions", "model", "effort"] as const) {
      const s = str(o[k]);
      if (s === undefined) problems.push(`${LABEL[k]}: ${tx("must be a text")}`);
      else input[k] = s;
    }
    for (const k of ["tools", "skills"] as const) {
      const l = strings(o[k]);
      if (!l) problems.push(`${LABEL[k]}: ${tx("must be a list of texts")}`);
      else input[k] = [...new Set(l)];
    }
    for (const k of ["read_only", "subagent"] as const) {
      const b = o[k];
      if (b !== undefined && typeof b !== "boolean") problems.push(`${LABEL[k]}: ${tx("must be true or false")}`);
      else input[k] = b ?? BLANK[k];
    }
    if (!problems.length) for (const [k, text] of Object.entries(roleErrors(input, []))) problems.push(`${LABEL[k as keyof RoleInput]}: ${text}`);
    if (seen.has(input.key)) problems.push(tx("The file holds this key twice"));
    seen.add(input.key);
    const old = roles.find((r) => r.key === input.key);
    const was = old && inputOf(old);
    return {
      name: input.name || tx("Entry {0}", i + 1), detail: input.key, input, problems, copy: cloneRole(input, roles),
      existing: old && was ? { id: old.id, name: old.name, changes: (Object.keys(LABEL) as (keyof RoleInput)[]).filter((k) => JSON.stringify(was[k]) !== JSON.stringify(input[k])).map((k) => LABEL[k]) } : undefined,
    };
  });
}
