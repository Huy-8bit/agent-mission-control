import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { errorText, useMe } from "@/api/queries";
import type { Attachment } from "@/api/types";
import { uploadFile } from "@/api/upload";
import { formatBytes } from "@/lib/format";
import { tx } from "@/lib/i18n";

export type Upload = {
  key: string; name: string; size: number; mime: string;
  /** waiting and uploading: on its way. processing: the server reads it. */
  state: "waiting" | "uploading" | "processing" | "ready" | "failed" | "cancelled";
  progress: number; error?: string; file?: File; preview?: string; attachment?: Attachment;
};
export type Uploads = {
  list: Upload[]; ids: string[];
  /** Something is still on its way. Sending waits for it. */
  busy: boolean;
  /** Something could not be uploaded. Sending without it is a decision of the person, so they remove it first. */
  broken: boolean;
  add: (files: Iterable<File>) => void; remove: (key: string) => void; retry: (key: string) => void; cancel: (key: string) => void;
  /** Files that the server has already, for example those of the conversation. */
  attach: (a: Attachment) => void; clear: () => void;
};

const AT_ONCE = 2; // the browser allows few connections, and the page needs some for itself
const asUpload = (a: Attachment): Upload => ({ key: a.id, name: a.name, size: a.size, mime: a.mime, state: a.status === "FAILED" ? "failed" : "ready", progress: 1, attachment: a, error: a.error ?? undefined });

/** The files of one message or task that is being written. Each is uploaded at once, in its workspace. */
export function useUploads(workspace_id: string | undefined, initial: Attachment[] = []): Uploads {
  const limit = useMe().data?.max_upload_bytes;
  const [list, setList] = useState<Upload[]>(() => initial.map(asUpload));
  const running = useRef(new Map<string, AbortController>());
  const urls = useRef(new Set<string>());
  const patch = useCallback((key: string, p: Partial<Upload>) => setList((l) => l.map((u) => (u.key === key ? { ...u, ...p } : u))), []);

  useEffect(() => {
    for (const u of list) {
      if (running.current.size >= AT_ONCE) break;
      if (u.state !== "waiting" || !u.file || running.current.has(u.key)) continue;
      const stop = new AbortController();
      running.current.set(u.key, stop);
      patch(u.key, { state: "uploading", progress: 0, error: undefined });
      uploadFile(u.file, { workspace_id, signal: stop.signal, onProgress: (p) => patch(u.key, p >= 1 ? { progress: 1, state: "processing" } : { progress: p }) })
        .then((a) => { running.current.delete(u.key); patch(u.key, { state: a.status === "FAILED" ? "failed" : "ready", progress: 1, attachment: a, error: a.error ?? undefined }); })
        .catch((e: unknown) => {
          running.current.delete(u.key);
          patch(u.key, e instanceof DOMException && e.name === "AbortError" ? { state: "cancelled" } : { state: "failed", error: errorText(e) });
        });
    }
  }, [list, patch, workspace_id]);

  useEffect(() => {
    const now = running.current, made = urls.current;
    return () => {
      for (const c of now.values()) c.abort();
      now.clear();
      for (const u of made) URL.revokeObjectURL(u);
      made.clear();
    };
  }, []);

  const add = useCallback((files: Iterable<File>) => {
    const fresh = [...files].map((file): Upload => {
      const tooBig = !!limit && file.size > limit;
      const preview = !tooBig && /^image\/(png|jpeg|gif|webp)$/.test(file.type) && typeof URL.createObjectURL === "function" ? URL.createObjectURL(file) : undefined;
      if (preview) urls.current.add(preview);
      const base = { key: crypto.randomUUID(), name: file.name || tx("file"), size: file.size, mime: file.type, progress: 0, preview };
      if (tooBig) return { ...base, state: "failed", error: tx("This file is too large. The limit is {0}.", formatBytes(limit)) };
      if (!file.size) return { ...base, state: "failed", error: tx("The file is empty, or it is a folder.") };
      return { ...base, state: "waiting", file };
    });
    setList((l) => [...l, ...fresh]);
  }, [limit]);
  const cancel = useCallback((key: string) => {
    const c = running.current.get(key);
    if (c) c.abort(); else patch(key, { state: "cancelled" });
  }, [patch]);
  const remove = useCallback((key: string) => {
    running.current.get(key)?.abort();
    setList((l) => l.filter((u) => u.key !== key));
  }, []);
  const retry = useCallback((key: string) => patch(key, { state: "waiting", progress: 0, error: undefined }), [patch]);
  const attach = useCallback((a: Attachment) => setList((l) => (l.some((u) => u.attachment?.id === a.id) ? l : [...l, asUpload(a)])), []);
  const clear = useCallback(() => {
    for (const c of running.current.values()) c.abort();
    setList([]);
  }, []);
  return useMemo(() => ({
    list, add, remove, retry, cancel, attach, clear,
    ids: list.flatMap((u) => (u.state === "ready" && u.attachment ? [u.attachment.id] : [])),
    busy: list.some((u) => ["waiting", "uploading", "processing"].includes(u.state)),
    broken: list.some((u) => u.state === "failed"),
  }), [list, add, remove, retry, cancel, attach, clear]);
}
