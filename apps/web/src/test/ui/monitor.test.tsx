import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, onTestFinished, vi } from "vitest";
import type { ActivityItem, Agent, Graph } from "@/api/types";
import { matchAgents } from "@/features/monitor/model";
import { resumeCommand } from "@/features/monitor/open-original";
import { buildForest, doneId, foldFinished, NO_PLACEMENT, placeNodes, type Cluster } from "@/lib/graph";
import { buildTrace, density, mostAtOnce, problems, traceRows, type TraceSpan } from "@/lib/trace";
import { makeSession, uid } from "../fixtures";
import { mockServer, renderApp, renderUi } from "../render";
import { TraceViewer } from "@/features/trace/trace-viewer";

const { db, server } = mockServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
beforeEach(() => localStorage.setItem("amc.monitor.inspector", "true"));
afterEach(() => server.resetHandlers());
afterAll(() => server.close());

const S1 = uid(4, 1);
const agent = (n: number, p: Partial<Agent> = {}) => ({ ...(db.agents[0] as Agent), id: `a${n}`, session_id: "s", parent_agent_id: "a0", parent_known: true, is_main: false, status: "COMPLETED", ended_at: "2026-01-01T10:05:00Z", started_at: `2026-01-01T10:00:0${n % 10}Z`, ...p }) as Agent;
const graph = (agents: Agent[]): Graph => ({ agents, sessions: [makeSession({ id: "s", task_ids: [] })], tasks: [], truncated: false });

describe("placing the agents", () => {
  const cluster = (id: string, ...nodes: [string, string | null][]): Cluster => ({ id, nodes: nodes.map(([n, parent]) => ({ id: n, parent })) });
  it("keeps the cell of every node when others come and go", () => {
    const a = placeNodes(NO_PLACEMENT, [cluster("one", ["s", null], ["m", "s"], ["x", "m"], ["y", "m"]), cluster("two", ["t", null])]);
    const b = placeNodes(a, [cluster("one", ["s", null], ["m", "s"], ["y", "m"], ["z", "m"]), cluster("two", ["t", null], ["u", "t"])]);
    for (const id of ["s", "m", "y", "t"]) expect(b.slots.get(id)).toEqual(a.slots.get(id));
    expect(b.slots.get("z")).toEqual(a.slots.get("x")); // the cell that became free
    expect(b.clusters.get("two")).toEqual(a.clusters.get("two"));
  });
  it("moves the groups below only when one outgrows its room, and never lets two nodes meet", () => {
    const kids = (n: number) => Array.from({ length: n }, (_, i): [string, string | null] => [`k${i}`, "s"]);
    const a = placeNodes(NO_PLACEMENT, [cluster("one", ["s", null], ...kids(2)), cluster("two", ["t", null])]);
    const b = placeNodes(a, [cluster("one", ["s", null], ...kids(9)), cluster("two", ["t", null])]);
    expect(b.clusters.get("two")?.row).toBeGreaterThan(b.clusters.get("one")?.rows ?? 0);
    const cells = [...b.slots.values()].map((s) => `${s.col}:${(b.clusters.get(s.cluster)?.row ?? 0) + s.row}`);
    expect(new Set(cells).size).toBe(cells.length);
  });
  it("counts finished agents in one node, and keeps one below which somebody works", () => {
    const main = agent(0, { parent_agent_id: null, is_main: true, status: "RUNNING", ended_at: null });
    const f = buildForest(graph([main, agent(1), agent(2, { status: "FAILED" }), agent(3), agent(4, { parent_agent_id: "a3", status: "RUNNING", ended_at: null })]), false);
    const working = (a: Agent) => !a.ended_at;
    const folded = foldFinished(f, { active: working, min: 2 });
    expect(folded.children.get("a0")).toEqual(["a3", doneId("a0")]);
    expect(folded.nodes.get(doneId("a0"))).toMatchObject({ kind: "done", agents: [{ id: "a1" }, { id: "a2" }] });
    expect(foldFinished(f, { active: working, min: 2, open: new Set(["a0"]) }).children.get("a0")).toEqual(["a1", "a2", "a3"]);
  });
  it("finds agents by text, status and provider", () => {
    const g = graph([agent(1, { name: "Reader", description: "look for prices" }), agent(2, { status: "FAILED" })]);
    expect(matchAgents(g, {})).toBeNull();
    expect([...(matchAgents(g, { q: "PRICES" }) ?? [])]).toEqual(["a1"]);
    expect([...(matchAgents(g, { statuses: ["FAILED"] }) ?? [])]).toEqual(["a2"]);
  });
});

describe("agent monitor", () => {
  it("groups by task, hides finished agents until they are asked for, and groups by status", async () => {
    const user = userEvent.setup();
    const { router } = renderApp(`/agents?view=cards&workspace=${uid(1, 1)}`);
    const task = await screen.findByRole("region", { name: "Fix rounding of tax in the cart total" });
    expect(within(task).getByRole("button", { name: "Write tests for tax rounding" })).toBeInTheDocument();
    expect(within(task).queryByRole("button", { name: "Find every price calculation" })).not.toBeInTheDocument();
    expect(screen.getByText(/finished agents are hidden/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /^Filter/ }));
    await user.click(screen.getByRole("switch", { name: "Show finished agents" }));
    expect(await screen.findByRole("button", { name: "Find every price calculation" })).toBeInTheDocument();
    expect(router.state.location.search).toContain("finished=on");
    await user.click(screen.getByRole("combobox", { name: "Group by" }));
    await user.click(await screen.findByRole("option", { name: "By status" }));
    expect(within(await screen.findByRole("region", { name: "Error" })).getByRole("button", { name: "Check the receipt template" })).toBeInTheDocument();
  });
  it("puts the supervisor of a task above its workers, and explains the way when nobody works", async () => {
    renderApp(`/agents?workspace=${uid(1, 1)}`);
    const task = await screen.findByRole("region", { name: "Fix rounding of tax in the cart total" });
    expect(within(task).getByText("Supervisor")).toBeInTheDocument();
    expect(within(task).getByRole("heading", { name: /Workers of this task/ })).toBeInTheDocument();
    server.use(http.get("*/api/v1/graph", () => HttpResponse.json(graph([]))));
    renderApp(`/agents?workspace=${uid(1, 2)}`);
    expect(await screen.findByText("No agents here")).toBeInTheDocument();
    expect(screen.getByRole("list", { name: "How a task is done" })).toBeInTheDocument();
  });
  it("shows the assignment and the result of the chosen agent, and follows its relations", async () => {
    const user = userEvent.setup();
    const { router } = renderApp(`/agents?view=table&session=${S1}`);
    await user.click(await screen.findByRole("button", { name: "Find every price calculation" }));
    const side = await screen.findByRole("complementary", { name: "Details" });
    expect(await within(side).findByRole("region", { name: "What it was given" })).toHaveTextContent("Search the repository for code that adds up prices");
    expect(within(side).getByRole("region", { name: "What it reported back" })).toHaveTextContent("Found 6 places");
    expect(router.state.location.search).toContain(`agent=${uid(6, 2)}`);
    await user.click(await within(within(side).getByRole("region", { name: "Belongs to" })).findByRole("button", { name: /Main agent/ }));
    await waitFor(() => expect(router.state.location.search).toContain(`agent=${uid(6, 1)}`));
  });
  it("says that the starter is unknown when the provider did not report it", async () => {
    renderApp(`/agents?view=table&session=${S1}&agent=${uid(6, 7)}`);
    const side = await screen.findByRole("complementary", { name: "Details" });
    expect(await within(side).findByText("Unknown: the provider has not reported it")).toBeInTheDocument();
  });
  it("starts with the plain list, and draws the graph with a legend when asked", async () => {
    renderApp(`/agents?session=${S1}`);
    await screen.findByRole("button", { name: "Find every price calculation" });
    expect(screen.queryByRole("list", { name: "Legend" })).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole("radio", { name: "Graph" }));
    expect(await screen.findByRole("list", { name: "Legend" })).toHaveTextContent("starter not reported");
    expect((await screen.findAllByText("Find every price calculation")).length).toBeGreaterThan(0);
    await userEvent.click(within(screen.getByRole("navigation", { name: "Monitoring" })).getByRole("button", { name: "More" }));
    expect(await screen.findByRole("menuitem", { name: "Timeline" })).toHaveAttribute("href", expect.stringContaining(`session=${S1}`));
    await userEvent.keyboard("{Escape}");
  });
  it("offers the original session only where its command is known", () => {
    const s = { provider: "claude-code", simulated: false, managed: true, external_id: "abc-1", cwd: "/work/it's here" };
    expect(resumeCommand(s)).toBe("cd '/work/it'\\''s here' && claude --resume abc-1");
    expect(resumeCommand({ ...s, provider: "other" })).toBeNull();
    expect(resumeCommand({ ...s, external_id: "x; rm -rf /" })).toBeNull();
    expect(resumeCommand({ ...s, provider: "codex", managed: false })).toBe("cd '/work/it'\\''s here' && codex resume abc-1");
    // Codex gives a run of Mission Control another ID than the one the session carries.
    expect(resumeCommand({ ...s, provider: "codex" })).toBeNull();
  });
});

describe("activity", () => {
  const item = (n: number, p: Partial<ActivityItem>): ActivityItem => ({ id: `i${n}`, kind: "ran", status: "COMPLETED", at: "2026-01-02T10:00:00Z", until: null, session_id: S1, agent_id: uid(6, 1), agent_name: "Main agent", agent_is_main: true, task_id: uid(5, 1), task_title: "Fix rounding", workspace_id: uid(1, 1), count: 1, failed: 0, names: [], text: null, error: null, tool_call_ids: [], ...p });
  it.each([["beside the feed", 1200], ["in a drawer", 600]])("filters by kind and by problems, and opens the steps behind an entry %s", async (_, width) => {
    // jsdom lays nothing out, so the page is told how much room it has.
    vi.stubGlobal("ResizeObserver", class {
      constructor(private report: ResizeObserverCallback) {}
      observe(target: Element) { this.report([{ target, contentRect: { width, height: 800 }, borderBoxSize: [{ inlineSize: width, blockSize: 800 }] } as unknown as ResizeObserverEntry], this as unknown as ResizeObserver); }
      unobserve() {}
      disconnect() {}
    });
    onTestFinished(() => void vi.unstubAllGlobals());
    const user = userEvent.setup();
    const call = db.toolCalls.find((c) => c.agent_id === uid(6, 1) && c.command);
    if (!call) throw new Error("no command in the fixtures");
    server.use(http.get("*/api/v1/activity", () => HttpResponse.json({ next_before: null, items: [
      item(1, { names: [call.command ?? ""], tool_call_ids: [call.id], failed: 1, status: "FAILED" }), item(2, { kind: "read", count: 3, names: ["a.ts"], at: "2026-01-01T09:00:00Z" }),
    ] })));
    renderApp("/activity");
    expect(await screen.findByRole("button", { name: "Read 3 files" })).toBeInTheDocument();
    expect(screen.getAllByRole("list", { name: "Activity" })).toHaveLength(2); // one per day
    await user.click(screen.getByRole("button", { name: "Only problems" }));
    expect(screen.queryByRole("button", { name: "Read 3 files" })).not.toBeInTheDocument();
    expect(screen.getByText(/1 of the 2 newest entries match/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Ran a command" }));
    const details = width >= 1100 ? await screen.findByRole("complementary", { name: "Details of the step" }) : await screen.findByRole("dialog");
    expect(await within(details).findByRole("region", { name: "Steps behind it" })).toHaveTextContent(call.command ?? "-");
    expect(within(details).getByRole("link", { name: "Fix rounding" })).toHaveAttribute("href", expect.stringContaining(`/tasks/${uid(5, 1)}`));
    await user.click(screen.getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("region", { name: "Steps behind it" })).not.toBeInTheDocument());
  });
});

describe("timeline", () => {
  const at = (s: number) => new Date(Date.UTC(2026, 0, 1, 10, 0, s)).toISOString();
  const span = (id: string, parent_id: string | null, kind: TraceSpan["kind"], from: number, to: number | null, p: Partial<TraceSpan> = {}): TraceSpan => ({ id, parent_id, kind, name: id, status: "COMPLETED", started_at: at(from), ended_at: to === null ? null : at(to), estimated_end: false, ...p });
  const spans = [span("run", null, "execution", 0, 100), span("main", "run", "agent", 0, 100), span("t1", "main", "tool", 5, 10), span("t2", "main", "tool", 50, 60, { status: "FAILED" }), span("wait", "main", "approval", 60, 80), span("sub", "main", "agent", 10, 40), span("t3", "sub", "tool", 12, 14)];
  const ids = (rows: ReturnType<typeof traceRows>) => rows.map((r) => r.node.span.id);
  it("draws the steps of an agent as one strip until they are opened", () => {
    const t = buildTrace(spans, 0);
    expect(ids(traceRows(t, new Set(), new Set()))).toEqual(["run", "main", "sub"]);
    expect(ids(traceRows(t, new Set(), new Set(["main"])))).toEqual(["run", "main", "t1", "t2", "wait", "sub"]);
    expect(ids(traceRows(t, new Set(["main"]), new Set()))).toEqual(["run", "main"]);
    expect(ids(traceRows(t, new Set(), new Set(), { agent: "sub" }))).toEqual(["run", "main", "sub"]);
    expect(ids(traceRows(t, new Set(), new Set(["main"]), { state: "problem" }))).toEqual(["run", "main", "t2"]);
    expect(problems(t).map((n) => n.span.id)).toEqual(["t2"]);
    expect(mostAtOnce(t)).toBe(2);
  });
  it("says where in the strip something failed or waited", () => {
    const t = buildTrace(spans, 0);
    const main = t.all.find((n) => n.span.id === "main");
    const blocks = density(main?.children ?? [], { start: t.start, end: t.end }, 100);
    expect(blocks.map((b) => b.tone)).toEqual(expect.arrayContaining(["step", "error", "wait"]));
    expect(blocks.find((b) => b.tone === "error")?.left).toBeCloseTo(50, 0);
  });
  it("opens and hides the steps, and jumps to an error that is hidden", async () => {
    const user = userEvent.setup();
    renderUi(<TraceViewer spans={spans} />);
    const tree = screen.getByRole("tree", { name: "Timeline" });
    expect(within(tree).queryByText("t2")).not.toBeInTheDocument();
    await user.click(within(tree).getByRole("button", { name: "Show the 3 steps of main" }));
    expect(within(tree).getByText("t1")).toBeInTheDocument();
    await user.click(within(tree).getByRole("button", { name: "Hide the 3 steps of main" }));
    expect(within(tree).queryByText("t1")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /Next error/ }));
    expect(within(tree).getByText("t2").closest("[role=treeitem]")).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("complementary", { name: "Details" })).toHaveTextContent("Error");
  });
});
