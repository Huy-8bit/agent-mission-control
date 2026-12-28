import { isFullPath } from "@/features/factory/sources";

export const join = (folder: string, name: string) => `${folder.replace(/[\\/]$/, "")}${/^[a-z]:|\\/i.test(folder) && !folder.includes("/") ? "\\" : "/"}${name}`;
/** A path as a server or collector gave it, made whole below a folder. */
export const under = (folder: string, path: string) => (isFullPath(path) ? path : join(folder, path));
export const baseName = (path: string) => path.split(/[\\/]/).filter(Boolean).at(-1) ?? path;
const folderName = (name: string) => name.replace(/[\\/:*?"<>|]+/g, "-").replace(/^[.\s-]+|[.\s-]+$/g, "") || "workspace";

/** Where uploaded documents would go. Empty: nothing sensible is known, so the person says. */
export function suggestFolder(target: { kind: "workspace" | "project"; name: string; root?: string | null }, allowedRoot: string | undefined) {
  if (target.kind === "project") return target.root ? join(target.root, "knowledge") : "";
  return allowedRoot ? join(join(allowedRoot, "knowledge"), folderName(target.name)) : "";
}
