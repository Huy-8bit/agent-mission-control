import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { lang } from "@/lib/i18n";
import { api } from "./client";
import { useFallbackInterval } from "./queries";
import type { components } from "./schema";

type S = components["schemas"];
export type Plugin = S["Plugin"];
export type Manifest = S["PluginManifest"];
export type ConfigField = S["PluginConfigField"];
export type ConfigValues = S["PluginConfig"];
export type Issue = S["PluginIssue"];
export type PluginFolder = S["PluginFolder"];
export type TestResult = S["PluginTest"];
export type Imported = S["PluginImport"];
export type ScopeInput = S["PluginScopeInput"];

export const usePlugins = () =>
  useQuery({ queryKey: ["plugins"], queryFn: ({ signal }) => api.get("/plugins", { signal }).then((r) => r.items), refetchInterval: useFallbackInterval() });

/** The documents of one version, read on its machine. */
export const usePluginDocs = (id: string, digest: string) =>
  useQuery({ queryKey: ["plugin-docs", id, digest], queryFn: ({ signal }) => api.get("/plugins/{id}/docs", { path: { id }, signal }).then((r) => r.items), retry: false, staleTime: Infinity });

/** A change of a plugin. Offline it fails at once: nothing is sent later by itself. The list is read again afterwards. */
export function usePluginAction<V, R>(fn: (v: V) => Promise<R>) {
  const qc = useQueryClient();
  return useMutation({ mutationFn: fn, networkMode: "always", onSettled: () => qc.invalidateQueries({ queryKey: ["plugins"] }) });
}

export type Directory = "skills.sh" | "skillsmp";
/** Asked once for the same words, because a directory allows only some searches a day. */
export const useSkillSearch = (directory: Directory, query: string) =>
  useQuery({ queryKey: ["skill-search", directory, query], queryFn: ({ signal }) => api.post("/skills/search", { body: { directory, query }, signal }).then((r) => r.items), enabled: query !== "", retry: false, staleTime: 600_000, networkMode: "always" });
/** The skills in a public repository. Nothing is installed. */
export const findSkills = (url: string) => api.post("/skills/find", { body: { url } });
/** From GitHub with url, or from a text. */
export const installSkill = (body: S["SkillInstall"]) => api.post("/skills/install", { body });
/** The person chooses the folder in a window on the machine. */
export const chooseFolder = (v: { machine_id: string; replace?: string }) => api.post("/plugins/choose-folder", { body: { ...v, language: lang } });
export const checkMachine = (machine_id: string) => api.post("/plugins/check", { body: { machine_id } });
/** Not a mutation of the query library on purpose: it would keep the secrets that were typed. */
export const patchPlugin = (id: string, body: S["PluginPatch"]) => api.patch("/plugins/{id}", { path: { id }, body });
/** The same plugin once more on its machine, for another set of settings. */
export const copyPlugin = (v: { id: string; key: string }) => api.post("/plugins/{id}/copy", { path: { id: v.id }, body: { key: v.key } });
export const approvePlugin = (v: { id: string; body: S["PluginApprove"] }) => api.post("/plugins/{id}/approve", { path: { id: v.id }, body: v.body });
export const setScope = (v: { id: string; body: ScopeInput }) => api.put("/plugins/{id}/scope", { path: { id: v.id }, body: v.body });
export const testPlugin = (id: string) => api.post("/plugins/{id}/test", { path: { id } });
export const removePlugin = (id: string) => api.delete("/plugins/{id}", { path: { id } });
