import { tx } from "@/lib/i18n";
import { ApiError, buildUrl } from "./client";
import type { Attachment } from "./types";

/** Sends one file as it is. `fetch` cannot report the progress of a request, so this uses XMLHttpRequest. */
export function uploadFile(file: File, opts: { workspace_id?: string; onProgress?: (share: number) => void; signal?: AbortSignal } = {}): Promise<Attachment> {
  return new Promise((resolve, reject) => {
    const x = new XMLHttpRequest();
    const stop = () => x.abort();
    const end = () => opts.signal?.removeEventListener("abort", stop);
    x.open("POST", buildUrl("/attachments", { query: { name: file.name, workspace_id: opts.workspace_id } }));
    x.setRequestHeader("Content-Type", "application/octet-stream");
    x.setRequestHeader("Accept", "application/json");
    x.upload.onprogress = (e) => { if (e.lengthComputable && e.total) opts.onProgress?.(e.loaded / e.total); };
    x.onload = () => {
      end();
      let body: unknown = null;
      try { body = JSON.parse(x.responseText); } catch { /* reported below */ }
      if (x.status >= 200 && x.status < 300 && body) return resolve(body as Attachment);
      const e = (body as { error?: { code?: string; message?: string; fields?: Record<string, string> } } | null)?.error;
      reject(new ApiError(x.status, e?.code ?? "http_error", e?.message ?? tx("The server answered {0} {1}", x.status, x.statusText).trim(), e?.fields));
    };
    x.onerror = () => { end(); reject(new ApiError(0, "network", tx("The connection broke during the upload."))); };
    x.onabort = () => { end(); reject(new DOMException("stopped", "AbortError")); };
    if (opts.signal?.aborted) return reject(new DOMException("stopped", "AbortError"));
    opts.signal?.addEventListener("abort", stop);
    x.send(file);
  });
}

/** Where the browser finds the file. `inline` shows pictures and PDF; everything else is always a download. */
export const attachmentUrl = (id: string, inline?: boolean) => buildUrl("/attachments/{id}/content", { path: { id }, query: { inline: inline || undefined } });
