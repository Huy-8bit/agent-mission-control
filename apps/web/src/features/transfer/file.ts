import type { ProfileFile } from "@/api/transfer";
import { tx } from "@/lib/i18n";

const FORMAT = "agent-mission-control-profile";
/** The server takes 16 MB with the choices around the file. */
export const MAX_FILE = 15 << 20;
/** The older files with only agents or only workflows. The server takes them too. */
const LIBRARY = "agent-mission-control";

/** A first look before anything is sent. The server checks the file again. The message of an error is for the person. */
export function parseProfile(text: string): ProfileFile {
  let v: unknown;
  try {
    v = JSON.parse(text);
  } catch {
    throw new Error(tx("This is not a JSON file."));
  }
  const f = v as { format?: unknown; version?: unknown } | null;
  if (f?.format !== FORMAT && f?.format !== LIBRARY) throw new Error(tx("This is not a setup file of Mission Control."));
  if (typeof f.version !== "number") throw new Error(tx("This is not a setup file of Mission Control."));
  if (f.version > 1) throw new Error(tx("This file was written by a newer version. Update Mission Control, then try again."));
  return v as ProfileFile;
}

export function readText(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    if (file.size > MAX_FILE) { reject(new Error(tx("The file is too large."))); return; }
    const r = new FileReader();
    r.onload = () => resolve(String(r.result));
    r.onerror = () => reject(new Error(tx("The file could not be read.")));
    r.readAsText(file);
  });
}

const slug = (s: string) => s.normalize("NFD").replace(/\p{M}/gu, "").replace(/đ/gi, "d").toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 40);
const two = (n: number) => String(n).padStart(2, "0");
/** mission-control-setup[-workspace]-2026-12-27.json, in the time of this browser. */
export function setupName(at: Date, workspace?: string): string {
  const who = workspace ? slug(workspace) : "";
  return `mission-control-setup${who ? `-${who}` : ""}-${at.getFullYear()}-${two(at.getMonth() + 1)}-${two(at.getDate())}.json`;
}
