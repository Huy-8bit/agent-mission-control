import { tx } from "@/lib/i18n";

/** Files that carry roles or workflows from one Mission Control to another. */
const FORMAT = "agent-mission-control";
const MAX_FILE = 2 << 20;
export type Kind = "roles" | "workflows";

export const toFile = (kind: Kind, items: readonly object[]) => JSON.stringify({ format: FORMAT, version: 1, [kind]: items }, null, 2) + "\n";

/** The entries of a file, not checked yet. The message of an error is for the person. */
export function fromFile(kind: Kind, text: string): unknown[] {
  let v: unknown;
  try {
    v = JSON.parse(text);
  } catch {
    throw new Error(tx("This is not a JSON file."));
  }
  if (!isRecord(v) || v.format !== FORMAT || !Array.isArray(v[kind])) throw new Error(kind === "roles" ? tx("This file holds no exported agents.") : tx("This file holds no exported workflows."));
  if (v.version !== 1) throw new Error(tx("This file was written by a newer version."));
  return v[kind] as unknown[];
}

export const isRecord = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
/** Undefined when it is not a text; an absent one is empty. */
export const str = (v: unknown): string | undefined => (v === undefined || v === null ? "" : typeof v === "string" ? v : undefined);
export const strings = (v: unknown): string[] | undefined => (v === undefined || v === null ? [] : Array.isArray(v) && v.every((x) => typeof x === "string") ? v : undefined);

export function readFile(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    if (file.size > MAX_FILE) { reject(new Error(tx("The file is too large."))); return; }
    const r = new FileReader();
    r.onload = () => resolve(String(r.result));
    r.onerror = () => reject(new Error(tx("The file could not be read.")));
    r.readAsText(file);
  });
}

export function download(name: string, text: string) {
  const url = URL.createObjectURL(new Blob([text], { type: "application/json" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
export const fileName = (name: string) => `${name.toLowerCase().normalize("NFKD").replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "") || "export"}.json`;

/** "Reviewer 2", "Reviewer 3": the first name that nobody has. */
export function freeName(name: string, taken: readonly string[]): string {
  const base = name.replace(/ \d+$/, "").slice(0, 74);
  const used = new Set(taken.map((x) => x.toLowerCase()));
  for (let n = 2; ; n++) if (!used.has(`${base} ${n}`.toLowerCase())) return `${base} ${n}`;
}
