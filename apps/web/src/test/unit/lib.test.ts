import { act, renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { Agent, Graph } from "@/api/types";
import { emptyExec, emptyTask, toCreateBody, underRoot, validateTask } from "@/features/tasks/form";
import { parseDiff } from "@/lib/diff";
import { filterEvents } from "@/lib/event-filter";
import { ancestors, autoCollapse, buildForest, hiddenBelow, layoutGraph, visibleGraph } from "@/lib/graph";
import { countAt, playbackOffsets } from "@/lib/playback";
import { bottlenecks, buildTrace, clampView, panView, placeSpan, ticks, visibleRows, zoomView, type TraceSpan } from "@/lib/trace";
import { ActivityBuffer, useLiveView } from "@/stores/activity";
import { makeAgent, makeDb, makeEvent, makeSession, uid } from "../fixtures";

const at = (ms: number) => new Date(ms).toISOString();
const span = (id: string, parent_id: string | null, start: number, end: number | null, kind = "tool"): TraceSpan => ({ id, parent_id, kind, name: id, detail: null, status: "COMPLETED", started_at: at(start), ended_at: end === null ? null : at(end), estimated_end: false });

describe("trace", () => {
  const t = buildTrace([span("c", "a", 100, 400), span("a", null, 0, 1000, "agent"), span("b", "a", 200, 600), span("d", "b", 250, null), span("orphan", "gone", 50, 60)], 900);
  it("orders depth first and keeps spans whose parent is missing", () => {
    expect(t.all.map((n) => [n.span.id, n.depth])).toEqual([["a", 0], ["c", 1], ["b", 1], ["d", 2], ["orphan", 0]]);
    expect([t.start, t.end]).toEqual([0, 1000]);
  });
  it("counts overlapping children once in the self time", () => {
    expect(t.all[0]?.self).toBe(500);
    expect(bottlenecks(t)[0]?.span.id).toBe("d");
  });
  it("runs an open span to now", () => {
    const d = t.all.find((n) => n.span.id === "d");
    expect([d?.open, d?.end]).toEqual([true, 900]);
  });
  it("shows every span of a cycle once", () => {
    expect(buildTrace([span("x", "y", 0, 1), span("y", "x", 0, 1)], 5).all).toHaveLength(2);
  });
  it("hides everything below a collapsed span", () => {
    expect(visibleRows(t, new Set(["b"])).map((n) => n.span.id)).toEqual(["a", "c", "b", "orphan"]);
    expect(visibleRows(t, new Set(["a", "b"])).map((n) => n.span.id)).toEqual(["a", "orphan"]);
  });
  it("places spans in percent and clips them", () => {
    expect(placeSpan({ start: 0, end: 1000 }, { start: 250, end: 750 })).toEqual({ left: 0, width: 100, cutLeft: true, cutRight: true });
    expect(placeSpan({ start: 100, end: 200 }, { start: 0, end: 1000 })).toEqual({ left: 10, width: 10, cutLeft: false, cutRight: false });
    expect(placeSpan({ start: 0, end: 10 }, { start: 20, end: 30 })).toBeNull();
  });
  it("zooms around the pointer and never leaves the trace", () => {
    const all = { start: 0, end: 1000 };
    expect(zoomView(all, 0.5, 0.25, all)).toEqual({ start: 125, end: 625 });
    expect(zoomView({ start: 100, end: 200 }, 100, 0.5, all)).toEqual(all);
    expect(panView({ start: 800, end: 900 }, 5, all)).toEqual({ start: 900, end: 1000 });
    expect(clampView({ start: 10, end: 10 }, all)).toEqual({ start: 10, end: 15 });
  });
  it("puts ticks on round offsets", () => {
    expect(ticks({ start: 7000, end: 65_000 }, 5000, 6)).toEqual([10_000, 20_000, 30_000, 40_000, 50_000, 60_000]);
    expect(ticks({ start: 0, end: 1000 }, 0).length).toBeLessThanOrEqual(9);
  });
});

describe("graph", () => {
  const s = makeSession({ id: uid(4, 1), task_ids: [] });
  const agents: Agent[] = [
    makeAgent({ id: "main", is_main: true }), makeAgent({ id: "kid", parent_agent_id: "main" }), makeAgent({ id: "grandkid", parent_agent_id: "kid", status: "FAILED" }),
    makeAgent({ id: "lost", parent_known: false }), makeAgent({ id: "elsewhere", parent_agent_id: "not-here" }),
  ];
  const g: Graph = { sessions: [s], agents, tasks: [], truncated: false };
  const f = buildForest(g);
  const state = (id: string) => { const n = f.nodes.get(id); return n?.kind === "agent" ? n.parentState : null; };
  it("hangs agents without a known parent under the session and says so", () => {
    expect(f.roots).toEqual([s.id]);
    expect([state("kid"), state("lost"), state("elsewhere")]).toEqual(["known", "unknown", "not_loaded"]);
    expect(visibleGraph(f, new Set()).edges.find((e) => e.to === "lost")?.kind).toBe("unknown");
    expect(ancestors(f, "grandkid")).toEqual(["kid", "main", s.id]);
  });
  it("counts what a collapsed node hides", () => {
    expect(visibleGraph(f, new Set(["main"])).ids).not.toContain("grandkid");
    expect(hiddenBelow(f, "main")).toEqual({ total: 2, live: 1, failed: 1 });
  });
  it("folds a large graph on its own and a small one not", () => {
    const db = makeDb();
    const big = buildForest({ sessions: db.sessions.filter((x) => x.id === uid(4, 4)), agents: db.agents.filter((a) => a.session_id === uid(4, 4)), tasks: [], truncated: false });
    const shown = visibleGraph(big, autoCollapse(big)).ids.length;
    expect(big.nodes.size).toBe(215);
    expect(shown).toBeLessThanOrEqual(150);
    expect(shown).toBeGreaterThan(13);
    expect(autoCollapse(f).size).toBe(0);
  });
  it("lays out left to right without overlap, the same way every time", () => {
    const { ids, edges } = visibleGraph(f, new Set());
    const size = () => ({ width: 200, height: 60 });
    const a = layoutGraph(ids, edges, size);
    expect(a).toEqual(layoutGraph(ids, edges, size));
    const pos = ids.map((id) => a.get(id) ?? { x: 0, y: 0 });
    for (const e of edges) expect(a.get(e.to)?.x ?? 0).toBeGreaterThanOrEqual((a.get(e.from)?.x ?? 0) + 200);
    pos.forEach((p, i) => pos.slice(i + 1).forEach((q) => expect(Math.abs(p.x - q.x) >= 200 || Math.abs(p.y - q.y) >= 60).toBe(true)));
  });
});

describe("parseDiff", () => {
  it("numbers lines and counts changes over several files", () => {
    const files = parseDiff("diff --git a/x.sql b/x.sql\nindex 1..2 100644\n--- a/x.sql\n+++ b/x.sql\n@@ -1,3 +1,3 @@ head\n a\n--- old comment\n+-- new comment\n b\ndiff --git a/new.txt b/new.txt\nnew file mode 100644\n--- /dev/null\n+++ b/new.txt\n@@ -0,0 +1 @@\n+hi\n\\ No newline at end of file\n");
    expect(files.map((x) => [x.from, x.to, x.added, x.removed])).toEqual([["x.sql", "x.sql", 1, 1], [null, "new.txt", 1, 0]]);
    expect(files[0]?.hunks[0]?.section).toBe("head");
    expect(files[0]?.hunks[0]?.lines.map((l) => [l.type, l.old, l.new])).toEqual([["ctx", 1, 1], ["del", 2, null], ["add", null, 2], ["ctx", 3, 3]]);
    expect(files[1]?.hunks[0]?.lines[1]?.type).toBe("note");
  });
  it("accepts bare hunks, binary files and nonsense", () => {
    expect(parseDiff("@@ -1 +1 @@\n-a\n+b\n")[0]).toMatchObject({ from: null, added: 1, removed: 1 });
    expect(parseDiff("diff --git a/i.png b/i.png\nBinary files a/i.png and b/i.png differ\n")[0]?.binary).toBe(true);
    expect(parseDiff("just text")).toEqual([]);
    expect(parseDiff("")).toEqual([]);
  });
});

describe("live view", () => {
  it("pauses only the view: events keep arriving and are counted", () => {
    const b = new ActivityBuffer(3);
    const { result } = renderHook(() => useLiveView(b));
    act(() => b.push([makeEvent({ seq: 1 }), makeEvent({ seq: 2 })]));
    act(() => result.current.pause());
    act(() => b.push([3, 4, 5, 6].map((seq) => makeEvent({ seq }))));
    expect(result.current.events.map((e) => e.seq)).toEqual([1, 2]);
    expect(result.current.buffered).toBe(4);
    act(() => result.current.resume());
    expect(result.current.events.map((e) => e.seq)).toEqual([4, 5, 6]);
    expect(result.current.buffered).toBe(0);
  });
  it("puts stored events in front without doubles", () => {
    const b = new ActivityBuffer(10);
    b.push([makeEvent({ seq: 5 })]);
    b.seed([5, 4, 3].map((seq) => makeEvent({ seq })));
    expect(b.getSnapshot().events.map((e) => e.seq)).toEqual([3, 4, 5]);
    b.seed([makeEvent({ seq: 7 })]);
    b.push([6, 7, 8].map((seq) => makeEvent({ seq })));
    expect(b.getSnapshot().events.map((e) => e.seq)).toEqual([3, 4, 5, 6, 7, 8]);
  });
  it("filters by type group and severity", () => {
    const events = [makeEvent({ seq: 1, event_type: "tool.failed", severity: "error" }), makeEvent({ seq: 2, event_type: "agent.started" })];
    expect(filterEvents(events, { type: "tool.*" }).map((e) => e.seq)).toEqual([1]);
    expect(filterEvents(events, { severity: "info,warn" }).map((e) => e.seq)).toEqual([2]);
  });
});

it("shortens long pauses in playback", () => {
  const o = playbackOffsets([0, 100, 60_000, 60_500], 2000);
  expect(o).toEqual([0, 100, 2100, 2600]);
  expect([countAt(o, 0), countAt(o, 2099), countAt(o, 9999)]).toEqual([1, 2, 4]);
});

describe("task form", () => {
  const { targets, workspaces } = makeDb();
  const exec = { ...emptyExec, target: `${uid(3, 1)}|claude-code`, cwd: "/work/storefront-web", permission_mode: "default" };
  const f = { ...emptyTask, title: "T", exec };
  it("asks for a title always, and for a target only to run", () => {
    expect(validateTask(emptyTask, targets, "draft")).toEqual({ title: expect.any(String) });
    expect(validateTask({ ...emptyTask, title: "T" }, targets, "create")).toEqual({});
    expect(validateTask({ ...emptyTask, title: "T" }, targets, "run")).toHaveProperty("target");
    expect(validateTask(f, targets, "run")).toEqual({});
  });
  it("gives the reason of a target that is not available", () => {
    expect(validateTask({ ...f, exec: { ...exec, target: `${uid(3, 2)}|claude-code` } }, targets, "run").target).toBe("The machine is offline");
  });
  it("checks directory, limit and the workspace switch", () => {
    expect(validateTask({ ...f, exec: { ...exec, cwd: "work" } }, targets, "run").cwd).toMatch(/absolute/);
    expect(validateTask({ ...f, exec: { ...exec, cwd: "/etc" } }, targets, "run").cwd).toMatch(/\/work/);
    expect(validateTask({ ...f, exec: { ...exec, max_minutes: "1.5" } }, targets, "run")).toHaveProperty("max_minutes");
    const ws = workspaces[0];
    if (!ws) throw new Error("fixture");
    expect(validateTask(f, targets, "run", { ...ws, settings: { execution_enabled: false } }).target).toMatch(/switched off/);
    expect([underRoot("/work", ["/work"]), underRoot("/workshop", ["/work"]), underRoot("/work/../etc", ["/work"])]).toEqual([true, false, false]);
  });
  it("sends only what was filled in", () => {
    expect(toCreateBody({ ...f, tags: "a, b,,a", criteria: ["one", " "] }, "run")).toMatchObject({ title: "T", tags: ["a", "b"], run: true, draft: undefined, acceptance_criteria: [{ text: "one", done: false }], exec_config: { machine_id: uid(3, 1), provider: "claude-code", max_duration_sec: undefined } });
  });
});
