import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { useSearchParams } from "react-router";
import { tx } from "@/lib/i18n";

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

/** Filters live in the URL. Changing one replaces the history entry. */
export function useFilters() {
  const [params, setParams] = useSearchParams();
  const get = useCallback((k: string) => params.get(k) ?? undefined, [params]);
  const set = useCallback(
    (patch: Record<string, string | undefined | null>, opts: { push?: boolean } = {}) => {
      setParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          for (const [k, v] of Object.entries(patch)) {
            if (v) next.set(k, v);
            else next.delete(k);
          }
          return next;
        },
        { replace: !opts.push },
      );
    },
    [setParams],
  );
  return useMemo(() => ({ get, set, params }), [get, set, params]);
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

export function useStored<T>(key: string, initial: T): [T, (v: T) => void] {
  const [v, setV] = useState<T>(() => {
    try {
      const raw = localStorage.getItem(key);
      return raw === null ? initial : (JSON.parse(raw) as T);
    } catch {
      return initial;
    }
  });
  const set = useCallback(
    (next: T) => {
      setV(next);
      try {
        localStorage.setItem(key, JSON.stringify(next));
      } catch {
        /* not persisted */
      }
    },
    [key],
  );
  return [v, set];
}

export function useDocumentTitle(title: string | null | undefined) {
  useEffect(() => {
    document.title = title ? tx("{0} · Mission Control", title) : "Agent Mission Control";
  }, [title]);
}
