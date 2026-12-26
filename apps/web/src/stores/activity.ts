import { useCallback, useRef, useState, useSyncExternalStore } from "react";
import type { AmcEvent } from "@/api/types";

export const ACTIVITY_CAPACITY = 5000;

type Snapshot = { events: readonly AmcEvent[]; total: number };

/** The newest events of the stream, oldest first, bounded. `total` keeps counting after the oldest are dropped. */
export class ActivityBuffer {
  private snap: Snapshot = { events: [], total: 0 };
  private listeners = new Set<() => void>();

  constructor(private capacity = ACTIVITY_CAPACITY) {}

  /** An event can already be here: stored events may be loaded before the stream delivers them. */
  push(items: readonly AmcEvent[]) {
    const last = this.snap.events[this.snap.events.length - 1]?.seq ?? -1;
    let events = this.snap.events;
    let fresh = items;
    if (items.some((e) => e.seq <= last)) {
      const have = new Set(events.map((e) => e.seq));
      fresh = items.filter((e) => !have.has(e.seq));
      events = [...events, ...fresh].sort((x, y) => x.seq - y.seq);
    } else events = events.concat(items);
    if (!fresh.length) return;
    this.set({ events: events.slice(-this.capacity), total: this.snap.total + fresh.length });
  }

  /** Put stored events in front of the live ones, so the page does not start empty. */
  seed(items: readonly AmcEvent[]) {
    const have = new Set(this.snap.events.map((e) => e.seq));
    const older = items.filter((e) => !have.has(e.seq));
    if (!older.length) return;
    const events = [...older, ...this.snap.events].sort((a, b) => a.seq - b.seq).slice(-this.capacity);
    this.set({ events, total: this.snap.total });
  }

  /** Forget the events, for example after a gap in the stream. The count goes on. */
  clear() {
    this.set({ events: [], total: this.snap.total });
  }

  getSnapshot = () => this.snap;
  subscribe = (fn: () => void) => {
    this.listeners.add(fn);
    return () => this.listeners.delete(fn);
  };

  private set(s: Snapshot) {
    this.snap = s;
    for (const fn of this.listeners) fn();
  }
}

export const activity = new ActivityBuffer();

/**
 * The buffer as the page should show it. Pausing keeps the current snapshot; events keep
 * arriving in the buffer and are counted. Nothing outside this view is paused.
 */
export function useLiveView(buffer: ActivityBuffer = activity) {
  const snap = useSyncExternalStore(buffer.subscribe, buffer.getSnapshot);
  const [frozen, setFrozen] = useState<Snapshot | null>(null);
  const latest = useRef(snap);
  latest.current = snap;
  const pause = useCallback(() => setFrozen((f) => f ?? latest.current), []);
  const resume = useCallback(() => setFrozen(null), []);
  return {
    events: (frozen ?? snap).events,
    paused: frozen !== null,
    buffered: frozen ? snap.total - frozen.total : 0,
    pause,
    resume,
  };
}
