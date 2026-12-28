import type { paths } from "./schema";
import { tx } from "@/lib/i18n";

const BASE = "/api/v1";

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    readonly fields: Record<string, string> = {},
  ) {
    super(message);
    this.name = "ApiError";
  }
}

type Method = "get" | "post" | "put" | "patch" | "delete";
type PathsWith<M extends Method> = {
  [P in keyof paths]: paths[P] extends Record<M, { responses: unknown }> ? P : never;
}[keyof paths];
type Op<P extends keyof paths, M extends Method> = M extends keyof paths[P] ? paths[P][M] : never;

type JsonOf<R> = R extends { content: { "application/json": infer T } } ? T : undefined;
type OkResponse<R> = {
  [C in keyof R]: C extends 200 | 201 | 202 | 204 ? JsonOf<R[C]> : never;
}[keyof R];
type Result<O> = O extends { responses: infer R } ? OkResponse<R> : never;

type Param<O, K extends "path" | "query"> = O extends { parameters: infer P }
  ? K extends keyof P
    ? Exclude<P[K], undefined>
    : never
  : never;
type Body<O> = O extends { requestBody: { content: { "application/json": infer B } } } ? B : never;

type Options<O> = ([Param<O, "path">] extends [never] ? { path?: never } : { path: Param<O, "path"> }) &
  ([Param<O, "query">] extends [never] ? { query?: never } : { query?: Param<O, "query"> }) &
  ([Body<O>] extends [never] ? { body?: never } : { body: Body<O> }) & { signal?: AbortSignal };

type AnyOptions = {
  path?: Record<string, string>;
  query?: Record<string, unknown>;
  body?: unknown;
  signal?: AbortSignal;
};

let onUnauthorized: () => void = () => undefined;
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn;
}

export function buildUrl(path: string, opts: Pick<AnyOptions, "path" | "query"> = {}): string {
  const filled = path.replace(/\{(\w+)\}/g, (_, k: string) => {
    const v = opts.path?.[k];
    if (!v) throw new Error(tx("Missing path parameter \"{0}\" for {1}", k, path));
    return encodeURIComponent(v);
  });
  const qs = new URLSearchParams();
  for (const [k, v] of Object.entries(opts.query ?? {})) {
    if (v === undefined || v === null || v === "") continue;
    qs.set(k, String(v));
  }
  const s = qs.toString();
  return BASE + filled + (s ? `?${s}` : "");
}

let skew: number | null = null;
/** How far the clock of the server is ahead of this browser, from the Date header; null if no answer had one. */
export const serverSkew = () => skew;
function readClock(res: Response) {
  const at = Date.parse(res.headers.get("date") ?? "");
  // The header has no milliseconds, so the middle of its second is taken.
  if (!Number.isNaN(at)) skew = at + 500 - Date.now();
}

async function request(method: Method, path: string, opts: AnyOptions = {}): Promise<unknown> {
  let res: Response;
  try {
    res = await fetch(buildUrl(path, opts), {
      method: method.toUpperCase(),
      credentials: "same-origin",
      headers: {
        Accept: "application/json",
        ...(opts.body === undefined ? {} : { "Content-Type": "application/json" }),
      },
      body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
      signal: opts.signal,
    });
  } catch (e) {
    if (e instanceof DOMException && e.name === "AbortError") throw e;
    throw new ApiError(0, "network", tx("The Mission Control server cannot be reached."));
  }
  readClock(res);
  if (res.ok) {
    if (res.status === 204) return undefined;
    return res.json();
  }
  const body: unknown = await res.json().catch(() => null);
  const env = (body as { error?: { code?: string; message?: string; fields?: Record<string, string> } } | null)?.error;
  if (res.status === 401 && !path.startsWith("/auth/login")) onUnauthorized();
  throw new ApiError(
    res.status,
    env?.code ?? "http_error",
    env?.message ?? tx("The server answered {0} {1}", res.status, res.statusText).trim(),
    env?.fields,
  );
}

function method<M extends Method>(m: M) {
  type Args<P extends keyof paths> = object extends Options<Op<P, M>>
    ? [opts?: Options<Op<P, M>>]
    : [opts: Options<Op<P, M>>];
  return <P extends PathsWith<M>>(path: P, ...args: Args<P>): Promise<Result<Op<P, M>>> =>
    request(m, path, args[0] as AnyOptions | undefined) as Promise<Result<Op<P, M>>>;
}

/** The only way this app talks to the server. Paths, parameters and results are typed from api/openapi.yaml. */
export const api = {
  get: method("get"),
  post: method("post"),
  put: method("put"),
  patch: method("patch"),
  delete: method("delete"),
};
