import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { InvalidationBatcher } from "@/api/invalidation";
import { StreamClient, type StreamHandlers } from "@/api/stream";
import { makeEvent, uid } from "../fixtures";

class FakeSource extends EventTarget {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 2;
  static all: FakeSource[] = [];
  static get last() { return FakeSource.all[FakeSource.all.length - 1] as FakeSource; }
  readyState = 0;
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  constructor(public url: string) { super(); FakeSource.all.push(this); }
  close() { this.readyState = 2; }
  open(seq?: number) { this.readyState = 1; this.onopen?.(); if (seq !== undefined) this.send("hello", { seq }); }
  send(type: string, data: unknown, lastEventId = "") { this.dispatchEvent(new MessageEvent(type, { data: JSON.stringify(data), lastEventId })); }
  fail(closed: boolean) { this.readyState = closed ? 2 : 0; this.onerror?.(); }
}

const setup = () => {
  const h = { onEvents: vi.fn(), onKinds: vi.fn(), onReset: vi.fn(), onState: vi.fn(), onRefused: vi.fn() } satisfies StreamHandlers;
  const c = new StreamClient(h, { url: "/s", batchMs: 100, offlineAfterMs: 10_000, EventSourceImpl: FakeSource as unknown as typeof EventSource });
  c.start();
  return { h, c };
};
beforeEach(() => { vi.useFakeTimers(); FakeSource.all = []; });
afterEach(() => vi.useRealTimers());

describe("StreamClient", () => {
  it("delivers events in one batch and drops the ones it has seen", () => {
    const { h } = setup();
    FakeSource.last.open(10);
    for (const seq of [11, 12, 12, 9, 13]) FakeSource.last.send("event", makeEvent({ seq }));
    expect(h.onEvents).not.toHaveBeenCalled();
    vi.advanceTimersByTime(100);
    expect(h.onEvents).toHaveBeenCalledTimes(1);
    expect(h.onEvents.mock.calls[0]?.[0].map((e: { seq: number }) => e.seq)).toEqual([11, 12, 13]);
  });

  it("opens again after the last sequence, waiting longer each time", () => {
    const { h } = setup();
    FakeSource.last.open(5);
    FakeSource.last.send("event", makeEvent({ seq: 6 }));
    FakeSource.last.fail(true);
    expect(h.onState).toHaveBeenLastCalledWith("reconnecting");
    expect(h.onRefused).toHaveBeenCalledTimes(1);
    vi.advanceTimersByTime(1000);
    expect(FakeSource.all).toHaveLength(2);
    expect(FakeSource.last.url).toBe("/s?after=6");
    FakeSource.last.fail(true);
    vi.advanceTimersByTime(1000);
    expect(FakeSource.all).toHaveLength(2);
    vi.advanceTimersByTime(1000);
    expect(FakeSource.all).toHaveLength(3);
    FakeSource.last.open(6);
    expect(h.onState).toHaveBeenLastCalledWith("live");
  });

  it("leaves a dropped connection to the browser and reports offline after a while", () => {
    const { h } = setup();
    FakeSource.last.open(1);
    FakeSource.last.fail(false);
    vi.advanceTimersByTime(9_999);
    expect(h.onState).toHaveBeenLastCalledWith("reconnecting");
    vi.advanceTimersByTime(1);
    expect(h.onState).toHaveBeenLastCalledWith("offline");
    expect(FakeSource.all).toHaveLength(1);
  });

  it("asks for a full refetch on reset, and when the server's sequence went back", () => {
    const { h } = setup();
    FakeSource.last.open(100);
    FakeSource.last.send("reset", {}, "150");
    expect(h.onReset).toHaveBeenCalledTimes(1);
    FakeSource.last.send("event", makeEvent({ seq: 150 }));
    vi.advanceTimersByTime(100);
    expect(h.onEvents).not.toHaveBeenCalled();
    FakeSource.last.send("hello", { seq: 3 });
    expect(h.onReset).toHaveBeenCalledTimes(2);
    FakeSource.last.send("event", makeEvent({ seq: 4 }));
    vi.advanceTimersByTime(100);
    expect(h.onEvents).toHaveBeenCalledTimes(1);
  });

  it("opens a connection again that is silent although it never failed", () => {
    const { h } = setup();
    FakeSource.last.open(7);
    for (let i = 0; i < 4; i++) {
      vi.advanceTimersByTime(15_000);
      FakeSource.last.send("ping", {});
    }
    expect(FakeSource.all).toHaveLength(1);
    vi.advanceTimersByTime(40_000);
    expect(h.onState).toHaveBeenLastCalledWith("reconnecting");
    expect(FakeSource.all).toHaveLength(2);
    expect(FakeSource.last.url).toBe("/s?after=7");
    FakeSource.last.open(7);
    expect(h.onState).toHaveBeenLastCalledWith("live");
  });

  it("ignores data that is not JSON and stops for good", () => {
    const { h, c } = setup();
    FakeSource.last.open(1);
    FakeSource.last.dispatchEvent(new MessageEvent("event", { data: "{" }));
    FakeSource.last.send("event", makeEvent({ seq: 2 }));
    c.stop();
    vi.advanceTimersByTime(60_000);
    expect(h.onEvents).not.toHaveBeenCalled();
    expect(FakeSource.all).toHaveLength(1);
  });
});

describe("InvalidationBatcher", () => {
  const watch = (qc: QueryClient, key: unknown[]) => {
    const fn = vi.fn(async () => 1);
    const stop = new QueryObserver(qc, { queryKey: key, queryFn: fn, staleTime: Infinity }).subscribe(() => undefined);
    return { fn, stop };
  };
  it("refetches once for many events, at most once a second, and only what they touch", async () => {
    const qc = new QueryClient();
    const mine = watch(qc, ["session", { id: uid(4, 1) }]);
    const other = watch(qc, ["session", { id: uid(4, 2) }]);
    const settings = watch(qc, ["settings"]);
    await vi.advanceTimersByTimeAsync(10);
    const b = new InvalidationBatcher(qc);
    for (let i = 0; i < 200; i++) b.events([makeEvent({ seq: i })]);
    await vi.advanceTimersByTimeAsync(310);
    expect(mine.fn).toHaveBeenCalledTimes(2);
    b.events([makeEvent({ seq: 300 })]);
    await vi.advanceTimersByTimeAsync(400);
    expect(mine.fn).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(1000);
    expect(mine.fn).toHaveBeenCalledTimes(3);
    expect(other.fn).toHaveBeenCalledTimes(1);
    expect(settings.fn).toHaveBeenCalledTimes(1);
    b.dispose();
    for (const w of [mine, other, settings]) w.stop();
    qc.clear();
  });
  it("refetches everything for a kind of change it does not know", async () => {
    const qc = new QueryClient();
    const s = watch(qc, ["settings"]);
    await vi.advanceTimersByTimeAsync(10);
    const b = new InvalidationBatcher(qc);
    b.kinds(["machines"]);
    await vi.advanceTimersByTimeAsync(400);
    expect(s.fn).toHaveBeenCalledTimes(1);
    b.kinds(["something_new"]);
    await vi.advanceTimersByTimeAsync(10);
    expect(s.fn).toHaveBeenCalledTimes(2);
    b.dispose();
    s.stop();
    qc.clear();
  });
});
