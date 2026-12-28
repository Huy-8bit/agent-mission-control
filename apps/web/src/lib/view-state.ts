/**
 * What a person chose to see on a page, kept for the next visit. The address stays the truth while the
 * page is open; this memory only fills in what an address does not say.
 */

/** A list: only these values are accepted. `"any"`: free text such as an ID. */
type Allowed = readonly string[] | "any";
type Rules = {
  /** How the page looks. Restored key by key when the address does not name it. */
  layout?: Record<string, Allowed>;
  /** What narrows the page. Restored only when the address names no filter and no `scope` key. */
  filter?: Record<string, Allowed>;
  /** Filters that belong to one workspace. */
  local?: readonly string[];
  /** Keys that are never remembered, but that make an address narrow enough on its own. */
  scope?: readonly string[];
  /** An address that names the key has chosen the place itself, so these are not restored. */
  pins?: Record<string, readonly string[]>;
  /** A removal that only tidies up the address and is not a choice. It is then not applied either. */
  tidy?: (key: string, patch: Record<string, unknown>, now: URLSearchParams) => boolean;
};

const TASK_SCOPE = ["session", "task", "agent"] as const;
const RANGES = ["1h", "6h", "24h", "7d", "30d", "all"] as const;

export const VIEW_RULES: Record<string, Rules> = {
  "/tasks": {
    layout: {
      view: ["board", "tree", "graph", "workflow", "timeline"],
      show: ["attention", "running", "recent", "tracked", "focus", "discovered", "inferred", "history", "unknown", "archived", "all"],
      group: ["status", "priority", "project", "workspace", "origin", "provider"],
    },
    filter: { status: "any", tag: "any", origin: "any", provider: "any", repository: "any", range: RANGES },
    local: ["repository", "tag"],
    scope: ["q"],
  },
  // One memory for every task.
  "/tasks/:id": {
    layout: { tab: "any", view: ["tools", "events"] },
    pins: { stage: ["tab", "view"] },
    // Opening the logs from another tab names no view; only a choice made in the logs, or about an agent, does.
    tidy: (key, patch, now) => key === "view" && !["logs", "tools", "events"].includes(now.get("tab") ?? "") && !("agent" in patch),
  },
  "/sessions": {
    filter: { status: "any", provider: "any", machine: "any", repository: "any", range: RANGES },
    local: ["repository"],
    scope: ["q"],
  },
  "/sessions/:id": { layout: { tab: ["overview", "talk", "assignments", "agents", "timeline", "tools", "changes", "artifacts", "approvals", "events"] } },
  "/agents": {
    layout: { view: ["table", "graph"], group: ["workspace", "status"], finished: ["on", "off"] },
    filter: { status: "any", provider: "any" },
    scope: ["q", ...TASK_SCOPE],
  },
  "/activity": { filter: { kind: "any", problems: ["on"] }, scope: [...TASK_SCOPE, "item"] },
  "/analytics": { filter: { provider: "any", machine: "any", repository: "any", range: RANGES }, local: ["repository"] },
  "/live": { layout: { mode: ["history", "replay"] }, filter: { type: "any", severity: "any" }, scope: ["q", "session", "agent", "correlation"] },
  "/changes": { layout: { view: ["artifacts"] } },
  "/timeline": { layout: { by: ["task"] }, pins: { session: ["by"], task: ["by"] } },
  "/inbox": { layout: { group: ["aside", "old"] }, pins: { item: ["group"] } },
  // Closing a workflow removes `as` together with `id`.
  "/workflows": { layout: { as: ["list"] }, tidy: (key, patch) => key === "as" && "id" in patch },
  "/files": { filter: { use: ["unused"] }, scope: ["q"] },
  "/repositories": { layout: { all: ["1"] } },
};

export function routeOf(pathname: string): string {
  const [, root = "", id] = pathname.split("/");
  return id && (root === "tasks" || root === "sessions") ? `/${root}/:id` : `/${root}`;
}

type Values = Record<string, string>;
type Memory = { v: Values; ws: Record<string, Values> };
const storageKey = (route: string) => `amc.view.${route}`;
const record = (x: unknown): Record<string, unknown> => (x && typeof x === "object" && !Array.isArray(x) ? (x as Record<string, unknown>) : {});
const texts = (x: unknown): Values => Object.fromEntries(Object.entries(record(x)).filter((e): e is [string, string] => typeof e[1] === "string" && !!e[1] && e[1].length <= 300));

/** Anything that cannot be read, or is not what was written, counts as nothing remembered. */
function load(route: string): Memory {
  try {
    const raw = record(JSON.parse(localStorage.getItem(storageKey(route)) ?? "null"));
    return { v: texts(raw.v), ws: Object.fromEntries(Object.entries(record(raw.ws)).map(([k, x]) => [k, texts(x)])) };
  } catch {
    return { v: {}, ws: {} };
  }
}

/**
 * Keeps what a person just changed. `now` is the address before the change.
 * Returns the removals that must not be applied to the address.
 */
export function remember(pathname: string, patch: Record<string, string | null | undefined>, now: URLSearchParams, workspace: string | undefined): Set<string> {
  const route = routeOf(pathname), rules = VIEW_RULES[route], kept = new Set<string>();
  if (!rules) return kept;
  const memory = load(route);
  let changed = false;
  for (const [key, value] of Object.entries(patch)) {
    if (!Object.hasOwn(rules.layout ?? {}, key) && !Object.hasOwn(rules.filter ?? {}, key)) continue;
    if (!value && rules.tidy?.(key, patch, now)) { kept.add(key); continue; }
    const ws = rules.local?.includes(key) ? workspace : null;
    if (ws === undefined) continue;
    const before = ws === null ? memory.v : memory.ws[ws];
    const rest = Object.fromEntries(Object.entries(before ?? {}).filter(([k]) => k !== key));
    const next: Values = value ? { ...rest, [key]: value } : rest;
    if (ws === null) memory.v = next;
    else memory.ws[ws] = next;
    changed = true;
  }
  if (changed) {
    try {
      localStorage.setItem(storageKey(route), JSON.stringify(memory));
    } catch {
      /* not persisted */
    }
  }
  return kept;
}

/** The query of an address with the remembered choices filled in. Null: there is nothing to add. */
export function restored(pathname: string, search: string, lastWorkspace: string | undefined): string | null {
  const route = routeOf(pathname), rules = VIEW_RULES[route];
  if (!rules) return null;
  const params = new URLSearchParams(search);
  const workspace = params.get("workspace") ?? lastWorkspace;
  const memory = load(route);
  const pinned = new Set(Object.entries(rules.pins ?? {}).flatMap(([k, keys]) => (params.has(k) ? keys : [])));
  // Decided before anything is added.
  const narrowed = [...Object.keys(rules.filter ?? {}), ...(rules.scope ?? [])].some((k) => params.has(k));
  let added = false;
  const add = (key: string, allowed: Allowed, value: string | undefined) => {
    if (!value || params.has(key) || (allowed !== "any" && !allowed.includes(value))) return;
    params.set(key, value);
    added = true;
  };
  for (const [key, allowed] of Object.entries(rules.layout ?? {})) if (!pinned.has(key)) add(key, allowed, memory.v[key]);
  if (!narrowed) {
    for (const [key, allowed] of Object.entries(rules.filter ?? {})) add(key, allowed, rules.local?.includes(key) ? memory.ws[workspace ?? ""]?.[key] : memory.v[key]);
  }
  return added ? `?${params}` : null;
}
