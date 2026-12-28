import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { toast } from "sonner";
import { tx } from "@/lib/i18n";
import { api, ApiError, buildUrl } from "./client";
import { errorText } from "./queries";
import type { components } from "./schema";
import { underWay } from "@/features/knowledge/words";

type S = components["schemas"];
export type Source = S["KnowledgeSource"];
export type Target = S["KnowledgeTarget"];
export type Excluded = S["KnowledgeExcluded"];
export type Check = S["KnowledgeCheck"];
export type Entry = S["KnowledgeEntry"];
export type Scope = S["KnowledgeScope"];
export type Issue = S["KnowledgeIssue"];
export type Overview = S["KnowledgeOverview"];
export type Folder = S["KnowledgeFolder"];
export type Doc = S["KnowledgeDocument"];
export type Import = S["KnowledgeImport"];
export type ImportInput = S["KnowledgeImportInput"];
export type Preview = S["KnowledgeImportPreview"];
export type Export = S["KnowledgeExport"];
export type Change = S["KnowledgeChange"];
export type Tidy = S["KnowledgeTidy"];
export type OnConflict = ImportInput["on_conflict"];
export type FileRow = S["KnowledgeFileRows"]["items"][number];
export type Search = S["KnowledgeSearch"];
export type Hit = Search["hits"][number];
export type Toc = S["KnowledgeToc"];

/** What changes files or sources makes these out of date. */
export function useStale() {
  const qc = useQueryClient();
  return () => Promise.all(["knowledge", "workspaces", "projects"].map((root) => qc.invalidateQueries({ queryKey: [root] }))).then(() => undefined);
}

export const useKnowledge = (workspace_id: string) =>
  useQuery({ queryKey: ["knowledge", { workspace_id }], queryFn: ({ signal }) => api.get("/knowledge", { query: { workspace_id }, signal }) });

/** The machines look again. The answer is the new overview. */
export function useCheck(workspace_id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api.post("/knowledge/check", { body: { workspace_id } }),
    onSuccess: (r) => qc.setQueryData(["knowledge", { workspace_id }], r),
    onError: (e) => { toast.error(errorText(e)); },
  });
}

/** A folder comes in parts; `next` is where the following one starts. */
export const useFolder = (machine_id: string, path: string) =>
  useInfiniteQuery({
    queryKey: ["knowledge", { machine_id, folder: path }],
    initialPageParam: 0,
    queryFn: ({ pageParam, signal }) => api.get("/knowledge/folder", { query: { machine_id, path, offset: pageParam || undefined }, signal }),
    getNextPageParam: (last) => last.next ?? undefined,
  });

export type At = { from_line: number; from_offset?: number };
const indexing = (e: unknown) => e instanceof ApiError && e.code === "indexing";
/** A document, one part after another, from a line on. A new or changed one is asked for again until the machine has looked at it. */
export const useDocument = (machine_id: string, path: string, start: At) =>
  useInfiniteQuery({
    queryKey: ["knowledge", { machine_id, document: path, ...start }],
    initialPageParam: start,
    queryFn: ({ pageParam, signal }) => api.get("/knowledge/document", { query: { machine_id, path, from_line: pageParam.from_line, from_offset: pageParam.from_offset || undefined }, signal }),
    getNextPageParam: (last): At | undefined => (last.next_line ? { from_line: last.next_line, from_offset: last.next_offset ?? undefined } : undefined),
    retry: (n, e) => indexing(e) && n < 30,
    retryDelay: 2000,
  });

export const useToc = (machine_id: string, path: string) =>
  useInfiniteQuery({
    queryKey: ["knowledge", { machine_id, toc: path }],
    initialPageParam: "",
    queryFn: ({ pageParam, signal }) => api.get("/knowledge/toc", { query: { machine_id, path, cursor: pageParam || undefined }, signal }),
    getNextPageParam: (last) => last.next ?? undefined,
  });

export type Question = { q: string; workspace_id?: string; project_id?: string };
export const useSearch = (question: Question | undefined) =>
  useInfiniteQuery({
    // Not below "knowledge": a change elsewhere must not run the search again while its results are read.
    queryKey: ["knowledge-search", question],
    enabled: !!question,
    initialPageParam: "",
    queryFn: ({ pageParam, signal }) => api.get("/knowledge/search", { query: { ...(question as Question), cursor: pageParam || undefined }, signal }),
    getNextPageParam: (last) => last.next ?? undefined,
  });

export type Picked = { file: File; path: string };

/** The disk of the server is too full. The sizes are in bytes, and unknown if not sent. */
export class NoSpace extends ApiError {
  constructor(message: string, readonly needed?: number, readonly free?: number) {
    super(507, "no_space", message);
  }
}

/**
 * Sends an upload or asks for an export. The client of this app speaks only JSON and drops the
 * sizes of a full disk; `fetch` cannot report the progress of an upload. The browser streams the
 * files of a form from the disk, so they are never in memory as a whole.
 */
function send<T>(path: "/knowledge/imports" | "/knowledge/exports", body: FormData | string, opts: { onProgress?: (sent: number, total: number) => void; signal?: AbortSignal } = {}): Promise<T> {
  return new Promise((resolve, reject) => {
    const x = new XMLHttpRequest();
    const stop = () => x.abort();
    const end = () => opts.signal?.removeEventListener("abort", stop);
    x.open("POST", buildUrl(path));
    x.setRequestHeader("Accept", "application/json");
    if (typeof body === "string") x.setRequestHeader("Content-Type", "application/json");
    if (opts.onProgress) x.upload.onprogress = (e) => { if (e.lengthComputable && e.total) opts.onProgress?.(e.loaded, e.total); };
    x.onload = () => {
      end();
      let answer: unknown = null;
      try { answer = JSON.parse(x.responseText); } catch { /* reported below */ }
      if (x.status >= 200 && x.status < 300 && answer) return resolve(answer as T);
      const e = (answer as { error?: { code?: string; message?: string; fields?: Record<string, string>; needed?: number; free?: number } } | null)?.error;
      const message = e?.message ?? tx("The server answered {0} {1}", x.status, x.statusText).trim();
      reject(e?.code === "no_space" ? new NoSpace(message, e.needed, e.free) : new ApiError(x.status, e?.code ?? "http_error", message, e?.fields));
    };
    x.onerror = () => { end(); reject(new ApiError(0, "network", tx("The connection broke during the upload."))); };
    x.onabort = () => { end(); reject(new DOMException("stopped", "AbortError")); };
    if (opts.signal?.aborted) return reject(new DOMException("stopped", "AbortError"));
    opts.signal?.addEventListener("abort", stop);
    x.send(body);
  });
}

export function sendImport(files: Picked[], opts?: { onProgress?: (sent: number, total: number) => void; signal?: AbortSignal }): Promise<Import> {
  const form = new FormData();
  for (const f of files) form.append("file", f.file, f.path);
  return send<Import>("/knowledge/imports", form, opts);
}
export const forgetImport = (id: string) => void api.delete("/knowledge/imports/{id}", { path: { id } }).catch(() => undefined);
export const previewImport = (id: string, body: ImportInput) => api.post("/knowledge/imports/{id}/preview", { path: { id }, body });
export const applyImport = (id: string, body: ImportInput & { digest: string }) => api.post("/knowledge/imports/{id}/apply", { path: { id }, body });

export const makeExport = (body: { workspace_id: string; include_workspace: boolean; project_ids: string[] | null }) => send<Export>("/knowledge/exports", JSON.stringify(body));
export const forgetExport = (id: string) => void api.delete("/knowledge/exports/{id}", { path: { id } }).catch(() => undefined);
export const exportUrl = (id: string) => buildUrl("/knowledge/exports/{id}/content", { path: { id } });

/** Follows an upload or export that the server still works on. */
function useJob<T extends { id: string; state: "WORKING" | "READY" | "FAILED" }>(kind: "import" | "export", first: T, get: (signal: AbortSignal) => Promise<T>) {
  const q = useQuery<T>({
    queryKey: ["knowledge-file", kind, first.id],
    queryFn: ({ signal }) => get(signal),
    initialData: first,
    staleTime: Infinity,
    enabled: first.state === "WORKING",
    refetchInterval: (q) => (q.state.data?.state === "WORKING" && !(q.state.error instanceof ApiError && q.state.error.status === 404) ? 1000 : false),
  });
  return { data: q.data ?? first, error: q.error };
}
export const useImportJob = (first: Import) => useJob("import", first, (signal) => api.get("/knowledge/imports/{id}", { path: { id: first.id }, signal }));
export const useExportJob = (first: Export) => useJob("export", first, (signal) => api.get("/knowledge/exports/{id}", { path: { id: first.id }, signal }));

export const importRows = (id: string, query: { part: "files" | "excluded" | "plan"; after: number; digest?: string; unscanned?: boolean }, signal?: AbortSignal) =>
  api.get("/knowledge/imports/{id}/files", { path: { id }, query: { ...query, limit: 500 }, signal });
export const exportRows = (id: string, query: { part: "files" | "excluded"; after: number; unscanned?: boolean }, signal?: AbortSignal) =>
  api.get("/knowledge/exports/{id}/files", { path: { id }, query: { ...query, limit: 500 }, signal });

/** A list of which the answer has only the first rows. The first "Show more" reads it again in pages. */
export function useMore<T>(key: unknown[], first: T[], total: number, page: (after: number, signal: AbortSignal) => Promise<{ items: T[]; next: number | null }>) {
  const [wanted, setWanted] = useState(false);
  const q = useInfiniteQuery({
    queryKey: ["knowledge-file", ...key],
    enabled: wanted,
    staleTime: Infinity,
    initialPageParam: 0,
    queryFn: ({ pageParam, signal }) => page(pageParam, signal),
    getNextPageParam: (last) => last.next ?? undefined,
  });
  return {
    rows: q.data ? q.data.pages.flatMap((p) => p.items) : first,
    total,
    left: q.data ? q.hasNextPage : total > first.length,
    busy: q.isFetching,
    error: q.error,
    more: () => { if (!wanted) setWanted(true); else if (q.data) void q.fetchNextPage(); else void q.refetch(); },
  };
}

export const useChanges = (workspace_id: string) =>
  useQuery({
    queryKey: ["knowledge", { workspace_id, changes: true }],
    queryFn: ({ signal }) => api.get("/knowledge/changes", { query: { workspace_id }, signal }).then((r) => r.items),
    refetchInterval: (q) => (q.state.data?.some(underWay) ? 2000 : false),
  });
/** The change that an import makes while its request is still open. The server tells how far the machine is. */
export const useWriting = (workspace_id: string, name: string, folder: string, on: boolean) =>
  useQuery({
    queryKey: ["knowledge", { workspace_id, changes: true }],
    queryFn: ({ signal }) => api.get("/knowledge/changes", { query: { workspace_id }, signal }).then((r) => r.items),
    enabled: on,
    refetchInterval: 1000,
    select: (l) => l.find((c) => c.status === "APPLYING" && c.name === name && c.folder === folder),
  }).data;
export function useUndo() {
  const stale = useStale();
  return useMutation({
    mutationFn: (id: string) => api.post("/knowledge/changes/{id}/undo", { path: { id } }),
    onSuccess: (c) => { toast.success(c.undoing ? tx("Undo asked. It happens when the machine answers.") : tx("Change undone")); },
    onError: (e) => { toast.error(errorText(e)); },
    onSettled: stale,
  });
}

export const useTidies = (workspace_id: string) =>
  useQuery({ queryKey: ["knowledge", { workspace_id, tidy: true }], queryFn: ({ signal }) => api.get("/knowledge/tidy", { query: { workspace_id }, signal }).then((r) => r.items) });
/** While the AI works it is asked again and again; the stream may tell sooner. */
export const useTidy = (id: string | undefined) =>
  useQuery({
    queryKey: ["knowledge", { tidy_id: id }], enabled: !!id,
    queryFn: ({ signal }) => api.get("/knowledge/tidy/{id}", { path: { id: id ?? "" }, signal }),
    // READY with a change: the files of the proposal are being written.
    refetchInterval: (q) => (q.state.data?.status === "RUNNING" || (q.state.data?.status === "READY" && q.state.data.change_id) ? 2000 : false),
  });
export const prepareTidy = (body: { target: Target; path: string; machine_id: string; note?: string; language?: string }) => api.post("/knowledge/tidy", { body });
export const tidyStep = (id: string, step: "start" | "discard") => (step === "start" ? api.post("/knowledge/tidy/{id}/start", { path: { id } }) : api.post("/knowledge/tidy/{id}/discard", { path: { id } }));
export const applyTidy = (id: string, digest: string) => api.post("/knowledge/tidy/{id}/apply", { path: { id }, body: { digest } });
