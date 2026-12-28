import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { tx } from "@/lib/i18n";
import { api, ApiError, buildUrl } from "./client";
import { useFallbackInterval } from "./queries";
import type { components } from "./schema";

type S = components["schemas"];
export type Plugin = S["Plugin"];
export type Manifest = S["PluginManifest"];
export type ConfigField = S["PluginConfigField"];
export type ConfigValues = S["PluginConfig"];
export type Issue = S["PluginIssue"];
export type Imported = S["PluginImport"];
export type TestResult = S["PluginTest"];
export type ScopeInput = S["PluginScopeInput"];

export const usePlugins = () =>
  useQuery({ queryKey: ["plugins"], queryFn: ({ signal }) => api.get("/plugins", { signal }).then((r) => r.items), refetchInterval: useFallbackInterval() });

/** The zip goes as it is. The client of this app speaks only JSON, so it is sent here. */
export async function sendZip(v: { machine_id: string; file: File; replace?: string }): Promise<Imported> {
  let res: Response;
  try {
    res = await fetch(buildUrl("/plugins/imports", { query: { machine_id: v.machine_id, replace: v.replace } }), {
      method: "POST", credentials: "same-origin", headers: { Accept: "application/json", "Content-Type": "application/zip" }, body: v.file,
    });
  } catch {
    throw new ApiError(0, "network", tx("The connection broke during the upload."));
  }
  const body: unknown = await res.json().catch(() => null);
  if (res.ok && body) return body as Imported;
  const e = (body as { error?: { code?: string; message?: string } } | null)?.error;
  throw new ApiError(res.status, e?.code ?? "http_error", e?.message ?? tx("The server answered {0} {1}", res.status, res.statusText).trim());
}

/** A change of a plugin. Offline it fails at once: nothing is sent later by itself. The list is read again afterwards. */
export function usePluginAction<V, R>(fn: (v: V) => Promise<R>) {
  const qc = useQueryClient();
  return useMutation({ mutationFn: fn, networkMode: "always", onSettled: () => qc.invalidateQueries({ queryKey: ["plugins"] }) });
}

export const chooseFolder = (body: { machine_id: string; replace?: string; language: string }) => api.post("/plugins/choose-folder", { body });
export const checkMachine = (machine_id: string) => api.post("/plugins/check", { body: { machine_id } });
/** Not a mutation of the query library on purpose: it would keep the secrets that were typed. */
export const patchPlugin = (id: string, body: S["PluginPatch"]) => api.patch("/plugins/{id}", { path: { id }, body });
export const approvePlugin = (v: { id: string; body: S["PluginApprove"] }) => api.post("/plugins/{id}/approve", { path: { id: v.id }, body: v.body });
export const setScope = (v: { id: string; body: ScopeInput }) => api.put("/plugins/{id}/scope", { path: { id: v.id }, body: v.body });
export const testPlugin = (id: string) => api.post("/plugins/{id}/test", { path: { id } });
export const removePlugin = (id: string) => api.delete("/plugins/{id}", { path: { id } });
