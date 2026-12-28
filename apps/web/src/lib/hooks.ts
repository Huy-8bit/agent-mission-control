import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { useLocation, useSearchParams } from "react-router";
import { tx } from "@/lib/i18n";
import { useLastWorkspace } from "@/lib/nav";
import { remember } from "@/lib/view-state";

/** One shared clock per interval, so a thousand "3m ago" cells need one timer. */
function makeClock(interval: number) {
  let now = Date.now();
  let timer: ReturnType<typeof setInterval> | null = null;
  const subs = new Set<() => void>();
  return {
    subscribe(fn: () => void) {
      subs.add(fn);
      timer ??= setInterval(() => {
        now = Date.now();
        for (const s of subs) s();
      }, interval);
      return () => {
        subs.delete(fn);
        if (!subs.size && timer) {
          clearInterval(timer);
          timer = null;
        }
      };
    },
    get: () => {
      if (!timer) now = Math.floor(Date.now() / interval) * interval;
      return now;
    },
  };
}
const second = makeClock(1000);
const slow = makeClock(10_000);
const still = () => () => undefined;

export function useNow(rate: "second" | "slow" | "off" = "slow"): number {
  const c = rate === "second" ? second : slow;
  return useSyncExternalStore(rate === "off" ? still : c.subscribe, c.get);
}

/** Marks an address that `set` wrote: the person just chose it, so nothing remembered is added to it. */
export const CHOSEN = { amc: "set" } as const;

/** Filters live in the URL. Changing one replaces the history entry, and is remembered for the next visit. */
export function useFilters() {
  const [params, setParams] = useSearchParams();
  const { pathname } = useLocation();
  const last = useLastWorkspace((s) => s.id);
  const get = useCallback((k: string) => params.get(k) ?? undefined, [params]);
  const set = useCallback(
    (patch: Record<string, string | undefined | null>, opts: { push?: boolean } = {}) => {
      setParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          const kept = remember(pathname, patch, prev, prev.get("workspace") ?? last);
          for (const [k, v] of Object.entries(patch)) {
            if (v) next.set(k, v);
            else if (!kept.has(k)) next.delete(k);
          }
          return next;
        },
        { replace: !opts.push, state: CHOSEN },
      );
    },
    [setParams, pathname, last],
  );
  return useMemo(() => ({ get, set, params }), [get, set, params]);
}

/** Whether a media query holds. False where the browser cannot tell. */
export function useMedia(query: string): boolean {
  const subscribe = useCallback((fn: () => void) => {
    const m = window.matchMedia?.(query);
    m?.addEventListener?.("change", fn);
    return () => m?.removeEventListener?.("change", fn);
  }, [query]);
  return useSyncExternalStore(subscribe, () => !!window.matchMedia?.(query).matches);
}

export function useDebounced<T>(value: T, delay = 250): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setV(value), delay);
    return () => clearTimeout(t);
  }, [value, delay]);
  return v;
}

export function isTyping(target: EventTarget | null): boolean {
  const el = target as HTMLElement | null;
  return !!el?.closest?.("input, textarea, select, [contenteditable=true], [role=combobox], [role=listbox], [role=menu]");
}
export const overlayOpen = () => !!document.querySelector("[role=dialog]:not([data-drawer]), [role=alertdialog], [role=menu], [role=listbox]");

/** j / k or arrows move, Enter opens. Ignored while typing or while an overlay is open. */
export function useListKeys(count: number, onOpen: (index: number) => void, onMove?: (index: number) => void) {
  const [index, setIndex] = useState(-1);
  const ref = useRef({ index, count, onOpen, onMove });
  ref.current = { index: Math.min(index, count - 1), count, onOpen, onMove };
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || isTyping(e.target) || overlayOpen()) return;
      const s = ref.current;
      const move = (d: number) => {
        if (!s.count) return;
        e.preventDefault();
        const next = Math.max(0, Math.min(s.count - 1, s.index + d));
        setIndex(next);
        s.onMove?.(next);
      };
      if (e.key === "j" || e.key === "ArrowDown") move(1);
      else if (e.key === "k" || e.key === "ArrowUp") move(-1);
      else if (e.key === "Enter" && s.index >= 0 && !(e.target as HTMLElement).closest("a,button,[role=tab]")) {
        e.preventDefault();
        s.onOpen(s.index);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  return [Math.min(index, count - 1), setIndex] as const;
}

// Every component that uses a key sees each change of it, also one made in another tab.
const storedSubs = new Set<() => void>();
/** What could not be written, so that it still holds until the page is closed. */
const unsaved = new Map<string, string | null>();
function readStored(key: string): string | null {
  if (unsaved.has(key)) return unsaved.get(key) ?? null;
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}
function subscribeStored(fn: () => void) {
  storedSubs.add(fn);
  window.addEventListener("storage", fn);
  return () => {
    storedSubs.delete(fn);
    window.removeEventListener("storage", fn);
  };
}
const kindOf = (x: unknown) => (Array.isArray(x) ? "array" : x === null ? "null" : typeof x);

/** A value kept in the browser. What is broken, or of another kind than `initial`, counts as not kept. */
export function useStored<T>(key: string, initial: T): [T, (v: T) => void] {
  const raw = useSyncExternalStore(subscribeStored, () => readStored(key));
  const kept = useMemo(() => {
    if (raw === null) return undefined;
    try {
      return { value: JSON.parse(raw) as unknown };
    } catch {
      return undefined;
    }
  }, [raw]);
  const fits = kept && (initial === null || initial === undefined || kindOf(kept.value) === kindOf(initial));
  const set = useCallback(
    (next: T) => {
      const text = next === undefined ? null : JSON.stringify(next);
      try {
        if (text === null) localStorage.removeItem(key);
        else localStorage.setItem(key, text);
        unsaved.delete(key);
      } catch {
        unsaved.set(key, text);
      }
      for (const fn of storedSubs) fn();
    },
    [key],
  );
  return [fits ? (kept.value as T) : initial, set];
}

export function useDocumentTitle(title: string | null | undefined) {
  useEffect(() => {
    document.title = title ? tx("{0} · Mission Control", title) : "Agent Mission Control";
  }, [title]);
}
