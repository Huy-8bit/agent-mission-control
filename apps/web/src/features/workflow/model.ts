import type { AgentRole, Workflow, WorkflowInput, WorkflowStage } from "@/api/types";
import { tx } from "@/lib/i18n";
import type { ImportRow } from "../library/import-dialog";
import { EFFORT, KEY, MODEL } from "../library/role";
import { freeName, isRecord, str, strings } from "../library/transfer";

/** A stage while it is edited. `after` names other stages by `uid`, so that changing a key breaks nothing. */
export type Draft = Omit<WorkflowStage, "after" | "model" | "effort" | "gate" | "verdict"> & { uid: string; after: string[]; model: string; effort: string; gate: boolean; verdict: boolean };
export const MAX_STAGES = 20;

/** Every connection written out: without `after` a stage waits for the one before it, with an empty list for none. */
export function toDrafts(stages: readonly WorkflowStage[]): Draft[] {
  return stages.map((s, i) => {
    const prev = stages[i - 1];
    return { uid: s.key, key: s.key, name: s.name, role: s.role, instructions: s.instructions, model: s.model ?? "", effort: s.effort ?? "", gate: !!s.gate, verdict: !!s.verdict, after: s.after ? [...new Set(s.after)] : prev ? [prev.key] : [] };
  });
}

/** Earlier stages first, else in the present order. Null: some of them wait for each other. */
export function ordered(l: readonly Draft[]): Draft[] | null {
  const out: Draft[] = [];
  const done = new Set<string>();
  const left = [...l];
  while (left.length) {
    const i = left.findIndex((s) => s.after.every((k) => done.has(k)));
    const [s] = i < 0 ? [] : left.splice(i, 1);
    if (!s) return null;
    done.add(s.uid);
    out.push(s);
  }
  return out;
}

/** What the server gets: a stage names only stages before it, and leaves `after` out where the usual order says the same. */
export function toStages(l: readonly Draft[]): WorkflowStage[] | null {
  const sorted = ordered(l);
  if (!sorted) return null;
  const key = new Map(sorted.map((s) => [s.uid, s.key]));
  return sorted.map((s, i) => {
    const prev = sorted[i - 1];
    const usual = prev ? s.after.length === 1 && s.after[0] === prev.uid : !s.after.length;
    const at = new Map(sorted.map((x, j) => [x.uid, j]));
    const after = [...s.after].sort((a, b) => (at.get(a) ?? 0) - (at.get(b) ?? 0)).map((u) => key.get(u) ?? u);
    return {
      key: s.key, name: s.name.trim(), role: s.role, instructions: s.instructions,
      ...(usual ? {} : { after }), ...(s.model && { model: s.model }), ...(s.effort && { effort: s.effort }), ...(s.gate && { gate: true }), ...(s.verdict && { verdict: true }),
    };
  });
}

/** Whether `uid` waits for `on`, directly or through other stages. */
export function waitsFor(l: readonly Draft[], uid: string, on: string): boolean {
  const by = new Map(l.map((s) => [s.uid, s.after]));
  const seen = new Set<string>();
  const stack = [uid];
  while (stack.length) {
    for (const k of by.get(stack.pop() ?? "") ?? []) {
      if (k === on) return true;
      if (!seen.has(k)) { seen.add(k); stack.push(k); }
    }
  }
  return false;
}

/** Why a stage cannot wait for another one. Null: it can. */
export function cannotConnect(l: readonly Draft[], from: string, to: string): string | null {
  if (from === to) return tx("A stage cannot wait for itself.");
  if (waitsFor(l, from, to)) return tx("These stages would wait for each other, so none of them could start.");
  return null;
}
export const connect = (l: readonly Draft[], from: string, to: string): Draft[] =>
  cannotConnect(l, from, to) ? [...l] : l.map((s) => (s.uid === to && !s.after.includes(from) ? { ...s, after: [...s.after, from] } : s));
export const disconnect = (l: readonly Draft[], from: string, to: string): Draft[] => l.map((s) => (s.uid === to ? { ...s, after: s.after.filter((k) => k !== from) } : s));

/** The stages that waited for the removed one now wait for what it waited for. */
export function remove(l: readonly Draft[], uid: string): Draft[] {
  const gone = l.find((s) => s.uid === uid);
  return l.filter((s) => s.uid !== uid).map((s) => (s.after.includes(uid) ? { ...s, after: [...new Set(s.after.flatMap((k) => (k === uid ? (gone?.after ?? []) : [k])))] } : s));
}

/** A new stage waits for the given one. */
export function addStage(l: readonly Draft[], after: string | undefined, role: string): { stages: Draft[]; uid: string } {
  let n = l.length + 1;
  while (l.some((s) => s.key === `stage-${n}` || s.uid === `stage-${n}`)) n++;
  const uid = `stage-${n}`;
  return { uid, stages: [...l, { uid, key: uid, name: "", role, instructions: "", model: "", effort: "", gate: false, verdict: false, after: after ? [after] : [] }] };
}

export type Problems = { name?: string; description?: string; general: string[]; stages: Record<string, string[]> };
/** The rules of the server, so that a mistake is shown at its stage before anything is sent. */
export function problemsOf(x: { name: string; description: string; stages: readonly Draft[] }, roles: readonly Pick<AgentRole, "key">[], others: readonly string[]): Problems {
  const p: Problems = { general: [], stages: {} };
  if (!x.name.trim() || x.name.length > 80) p.name = tx("1 to 80 characters");
  else if (others.some((n) => n.toLowerCase() === x.name.trim().toLowerCase())) p.name = tx("Another workflow has this name");
  if (x.description.length > 1000) p.description = tx("At most {0} characters", "1000");
  if (!x.stages.length || x.stages.length > MAX_STAGES) p.general.push(tx("A workflow needs 1 to 20 stages."));
  if (!ordered(x.stages)) p.general.push(tx("Some stages wait for each other, so none of them could start."));
  for (const s of x.stages) {
    const l: string[] = [];
    if (!s.name.trim() || s.name.length > 80) l.push(tx("Give the stage a name of 1 to 80 characters."));
    if (!KEY.test(s.key)) l.push(tx("The key needs small letters, digits and hyphens, starting with a letter."));
    else if (x.stages.some((o) => o !== s && o.key === s.key)) l.push(tx("Another stage has the same key."));
    if (!roles.some((r) => r.key === s.role)) l.push(tx("Its agent \"{0}\" does not exist in the library.", s.role));
    if (s.instructions.length > 20_000) l.push(tx("The instructions may have {0} characters at most.", "20000"));
    if (!MODEL.test(s.model) || !EFFORT.test(s.effort)) l.push(tx("Its model or effort is not valid."));
    if (l.length) p.stages[s.uid] = l;
  }
  return p;
}
export const hasProblems = (p: Problems) => !!(p.name ?? p.description ?? p.general[0]) || Object.keys(p.stages).length > 0;

/** The server names a stage by its number in what was sent. */
export function serverProblem(message: string, sent: readonly Draft[]): { uid?: string; message: string } {
  const n = /^Stage (\d+)\b/.exec(message)?.[1];
  return { uid: n ? sent[Number(n) - 1]?.uid : undefined, message };
}

/** One row per entry of an import file. */
export function workflowRows(items: readonly unknown[], workflows: readonly Workflow[], roles: readonly AgentRole[]): ImportRow<WorkflowInput>[] {
  const seen = new Set<string>();
  return items.map((v, i) => {
    const problems: string[] = [];
    const o = isRecord(v) ? v : {};
    const name = str(o.name), description = str(o.description);
    if (name === undefined || description === undefined) problems.push(tx("Name and description must be texts."));
    const raw = Array.isArray(o.stages) ? o.stages : [];
    const stages = raw.map((s, j): WorkflowStage => {
      const t = isRecord(s) ? s : {};
      const text = (k: string) => {
        const x = str(t[k]);
        if (x === undefined) problems.push(tx("Stage {0}: \"{1}\" must be a text.", j + 1, k));
        return x ?? "";
      };
      const after = t.after === undefined || t.after === null ? undefined : strings(t.after);
      if (t.after !== undefined && t.after !== null && !after) problems.push(tx("Stage {0}: \"after\" must be a list of keys.", j + 1));
      const flag = (k: string) => {
        if (t[k] !== undefined && typeof t[k] !== "boolean") problems.push(tx("Stage {0}: \"{1}\" must be true or false.", j + 1, k));
        return t[k] === true;
      };
      return { key: text("key"), name: text("name"), role: text("role"), instructions: text("instructions"), model: text("model"), effort: text("effort"), gate: flag("gate"), verdict: flag("verdict"), ...(after && { after }) };
    });
    const input: WorkflowInput = { name: (name ?? "").trim(), description: description ?? "", stages };
    if (!problems.length) {
      const keys = new Set(stages.map((s) => s.key));
      stages.forEach((s, j) => { for (const k of s.after ?? []) if (!keys.has(k)) problems.push(tx("Stage {0} waits for \"{1}\", which is not in the workflow.", j + 1, k)); });
    }
    if (!problems.length) {
      const drafts = toDrafts(stages);
      const p = problemsOf({ ...input, stages: drafts }, roles, []);
      problems.push(...[p.name && `${tx("Name")}: ${p.name}`, p.description && `${tx("Description")}: ${p.description}`].filter((x) => !!x) as string[], ...p.general, ...drafts.flatMap((d, j) => (p.stages[d.uid] ?? []).map((m) => tx("Stage {0}: {1}", j + 1, m))));
      if (!problems.length) input.stages = toStages(drafts) ?? stages;
    }
    if (seen.has(input.name.toLowerCase())) problems.push(tx("The file holds this name twice"));
    seen.add(input.name.toLowerCase());
    const old = workflows.find((w) => w.name.toLowerCase() === input.name.toLowerCase());
    const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);
    const changes = old ? [...(old.description === input.description ? [] : [tx("Description")]), ...(same(toStages(toDrafts(old.stages)), input.stages) ? [] : [tx("Stages")])] : [];
    return { name: input.name || tx("Entry {0}", i + 1), detail: tx("{0} stages", stages.length), input, problems, copy: { ...input, name: freeName(input.name, workflows.map((w) => w.name)) }, existing: old && { id: old.id, name: old.name, changes, locked: old.builtin } };
  });
}
