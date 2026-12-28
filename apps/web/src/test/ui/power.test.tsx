import { onlineManager, QueryClient, QueryObserver } from "@tanstack/react-query";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { InvalidationBatcher } from "@/api/invalidation";
import type { Approval, Execution, Machine, PowerRequest } from "@/api/types";
import { Ask } from "@/features/assistant/answers";
import { ApprovalCard } from "@/features/panels/approvals";
import { PowerBanner } from "@/features/power/banner";
import { makeApproval, makeTask, uid } from "../fixtures";
import { mockServer, renderApp, renderUi } from "../render";

const { db, server } = mockServer();
const machine = db.machines[0] as Machine;
const health = machine.health.power;
const RUN = uid(7, 5);
const runTitle = db.tasks.find((t) => t.id === uid(5, 15))?.title ?? "";
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
beforeEach(() => {
  db.powerRequests.length = 0;
  Object.assign(machine, { power: null, connected: true, os: "darwin" });
  machine.health.power = health;
  db.role = "admin";
});
afterEach(() => { server.resetHandlers(); server.events.removeAllListeners(); vi.useRealTimers(); });
afterAll(() => server.close());

const request = (p: Partial<PowerRequest> = {}): PowerRequest => ({
  id: uid(18, 1), machine_id: machine.id, machine_name: "workstation", action: "shutdown", status: "COUNTDOWN", requested_by: "admin", via: "telegram",
  requested_at: new Date().toISOString(), execute_at: new Date(Date.now() + 30_000).toISOString(), resolved_at: null, error: null, tasks: [], ...p,
});
const power = async (name = "workstation") => within(await screen.findByRole("group", { name: `Power of ${name}` }));
const sent = () => {
  const bodies: { action: string; execution_ids: string[] }[] = [];
  server.events.on("request:start", ({ request: r }) => { if (r.method === "POST" && r.url.endsWith("/power")) void r.clone().json().then((b) => bodies.push(b as (typeof bodies)[number])); });
  return bodies;
};

describe("power of a machine", () => {
  it("offers what the machine can do, and says in words why another one offers nothing", async () => {
    renderApp("/settings/machines");
    const here = await power();
    for (const n of ["Sleep", "Restart", "Shut down"]) expect(await here.findByRole("button", { name: `${n}: workstation` })).toBeInTheDocument();
    expect(here.getByText(/cannot be woken or switched on from here/)).toBeInTheDocument();
    expect(here.getByText(/Automation > System Events/)).toBeInTheDocument();
    const off = await power("build-02");
    expect(await off.findByText(/The machine is offline/)).toBeInTheDocument();
    expect(off.queryByRole("button")).not.toBeInTheDocument();
  });

  it.each([
    [{ actions: [], reason: "unsupported" as const }, /operating system is not supported/],
    [{ actions: [], reason: "disabled" as const }, /switched power actions off/],
    [undefined, /collector is too old/],
  ])("explains %o", async (h, text) => {
    machine.health.power = h;
    renderApp("/settings/machines");
    const here = await power();
    expect(await here.findByText(text)).toBeInTheDocument();
    expect(here.queryByRole("button")).not.toBeInTheDocument();
  });

  it("offers only the actions that work, without the macOS note for sleep alone", async () => {
    machine.health.power = { actions: ["sleep"], reason: "" };
    renderApp("/settings/machines");
    const here = await power();
    expect(await here.findByRole("button", { name: "Sleep: workstation" })).toBeInTheDocument();
    expect(here.queryByRole("button", { name: /Shut down|Restart/ })).not.toBeInTheDocument();
    expect(here.queryByText(/System Events/)).not.toBeInTheDocument();
  });

  it("names the machine and the tasks, starts on Cancel and sends the runs that it showed", async () => {
    const bodies = sent();
    const user = userEvent.setup();
    renderApp("/settings/machines");
    const trigger = await (await power()).findByRole("button", { name: "Shut down: workstation" });
    trigger.focus();
    await user.keyboard("{Enter}");
    const dialog = within(screen.getByRole("alertdialog", { name: "Shut down workstation?" }));
    expect(dialog.getByRole("button", { name: "Cancel" })).toHaveFocus();
    expect(await dialog.findByRole("link", { name: runTitle })).toHaveAttribute("href", expect.stringContaining(`/tasks/${uid(5, 15)}`));
    expect(dialog.getByText("These tasks are interrupted:")).toBeInTheDocument();
    expect(dialog.getByText(/cannot switch it on again/)).toBeInTheDocument();
    expect(dialog.getByText(/web app and the bot stop too/)).toBeInTheDocument();
    expect(dialog.getByRole("link", { name: "A chat in the terminal" })).toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    await waitFor(() => expect(trigger).toHaveFocus());
    expect(bodies).toHaveLength(0);

    await user.keyboard("{Enter}");
    const yes = await screen.findByRole("button", { name: "Shut down workstation" });
    await waitFor(() => expect(yes).toBeEnabled());
    await user.click(yes);
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(bodies).toEqual([{ action: "shutdown", execution_ids: db.executions.filter((e) => e.machine_id === machine.id && ["DISPATCHED", "RUNNING"].includes(e.status)).map((e) => e.id) }]);
    expect(bodies[0]?.execution_ids).toContain(RUN);
    expect(await screen.findByRole("region", { name: "Power actions" })).toHaveTextContent(/workstation shuts down in \d+ s/);
    expect(trigger).toHaveAttribute("aria-disabled", "true");
  });

  it("asks again when other tasks run than were shown", async () => {
    const bodies = sent();
    const user = userEvent.setup();
    renderApp("/settings/machines");
    await user.click(await (await power()).findByRole("button", { name: "Sleep: workstation" }));
    const dialog = within(screen.getByRole("alertdialog", { name: "Put workstation to sleep?" }));
    expect(await dialog.findByText("These tasks pause and can fail:")).toBeInTheDocument();
    const late = { ...(db.executions.find((e) => e.id === RUN) as Execution), id: uid(7, 900), task_id: uid(5, 4) };
    db.executions.push(late);
    const yes = dialog.getByRole("button", { name: "Put workstation to sleep" });
    await waitFor(() => expect(yes).toBeEnabled());
    await user.click(yes);
    expect(await dialog.findByRole("alert")).toHaveTextContent("The list of running tasks changed");
    expect(await dialog.findByRole("link", { name: db.tasks.find((t) => t.id === uid(5, 4))?.title })).toBeInTheDocument();
    // Nothing goes on until the new list was read.
    expect(yes).toBeDisabled();
    await user.click(await dialog.findByRole("button", { name: "I have read the new list" }));
    expect(dialog.queryByRole("alert")).not.toBeInTheDocument();
    await waitFor(() => expect(yes).toBeEnabled());
    await user.click(yes);
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(bodies[1]?.execution_ids).toContain(late.id);
    db.executions.splice(db.executions.indexOf(late), 1);
  });

  it("does not send a run that appeared by itself until the person has read the list", async () => {
    const bodies = sent();
    const user = userEvent.setup();
    const { client } = renderApp("/settings/machines");
    await user.click(await (await power()).findByRole("button", { name: "Shut down: workstation" }));
    const dialog = within(screen.getByRole("alertdialog"));
    const yes = dialog.getByRole("button", { name: "Shut down workstation" });
    await waitFor(() => expect(yes).toBeEnabled());
    const late = { ...(db.executions.find((e) => e.id === RUN) as Execution), id: uid(7, 901), task_id: uid(5, 4) };
    db.executions.push(late);
    await act(() => client.invalidateQueries({ queryKey: ["power"] })); // as the stream does
    expect(await dialog.findByRole("alert")).toHaveTextContent("The list of running tasks changed");
    expect(yes).toBeDisabled();
    await user.click(yes);
    expect(bodies).toHaveLength(0);
    await user.click(dialog.getByRole("button", { name: "I have read the new list" }));
    await user.click(yes);
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(bodies[0]?.execution_ids).toContain(late.id);
    db.executions.splice(db.executions.indexOf(late), 1);
  });

  it("asks for a restart", async () => {
    const bodies = sent();
    const user = userEvent.setup();
    renderApp("/settings/machines");
    await user.click(await (await power()).findByRole("button", { name: "Restart: workstation" }));
    const dialog = within(screen.getByRole("alertdialog", { name: "Restart workstation?" }));
    expect(await dialog.findByText(/offline while it restarts/)).toBeInTheDocument();
    const yes = dialog.getByRole("button", { name: "Restart workstation" });
    await waitFor(() => expect(yes).toBeEnabled());
    await user.click(yes);
    expect(await screen.findByText(/workstation restarts in \d+ s/)).toBeInTheDocument();
    expect(bodies).toEqual([expect.objectContaining({ action: "restart" })]);
  });

  it("cannot be confirmed while the list is loading or when it cannot be read", async () => {
    const user = userEvent.setup();
    renderApp("/settings/machines");
    const button = await (await power()).findByRole("button", { name: "Sleep: workstation" });
    server.use(http.get("*/api/v1/machines/:id/power", () => HttpResponse.json({ error: { code: "x", message: "database is away" } }, { status: 500 })));
    await user.click(button);
    const dialog = within(screen.getByRole("alertdialog"));
    expect(dialog.getByRole("button", { name: "Put workstation to sleep" })).toBeDisabled();
    expect(await dialog.findByText("database is away")).toBeInTheDocument();
    expect(dialog.getByRole("button", { name: "Put workstation to sleep" })).toBeDisabled();
  });

  it("shows who asked before and what became of it", async () => {
    db.powerRequests.push(
      request({ id: uid(18, 2), action: "sleep", status: "DONE", via: "web" }),
      request({ id: uid(18, 3), status: "FAILED", error: "The system refused the command: not permitted", via: "assistant" }),
    );
    const user = userEvent.setup();
    renderApp("/settings/machines");
    const here = await power();
    const list = await here.findByRole("list", { name: "Latest power actions" });
    expect(list).toHaveTextContent("Failed: The system refused the command: not permitted");
    expect(list).toHaveTextContent("Asked by admin through the assistant");
    await user.click(here.getByRole("button", { name: "Earlier (1)" }));
    expect(here.getByText(/The system accepted it/)).toBeInTheDocument();
  });

  it("gives a viewer no button, in the page and in the banner", async () => {
    db.role = "viewer";
    machine.power = request();
    db.powerRequests.push(machine.power);
    renderApp("/settings/machines");
    const banner = within(await screen.findByRole("region", { name: "Power actions" }));
    expect(banner.getByText(/shuts down in/)).toBeInTheDocument();
    expect(banner.queryByRole("button")).not.toBeInTheDocument();
    const here = await power();
    expect(await here.findByText(/cannot be woken/)).toBeInTheDocument();
    expect(here.queryByRole("button", { name: /workstation/ })).not.toBeInTheDocument();
  });
});

describe("the banner", () => {
  it("counts down, never below zero, and speaks once", async () => {
    vi.useFakeTimers({ toFake: ["Date", "setInterval", "clearInterval"] });
    vi.setSystemTime(new Date("2026-01-01T10:00:00.000Z"));
    machine.power = request();
    renderUi(<PowerBanner />);
    expect(await screen.findByText("workstation shuts down in 30 s")).toBeInTheDocument();
    expect(screen.getByText("Asked by admin through Telegram")).toBeInTheDocument();
    const spoken = screen.getByRole("status").textContent;
    expect(spoken).toContain("“Shut down” was asked for");
    act(() => vi.advanceTimersByTime(7000));
    expect(screen.getByText("workstation shuts down in 23 s")).toBeInTheDocument();
    expect(screen.getByRole("status").textContent).toBe(spoken);
    act(() => vi.advanceTimersByTime(40_000));
    expect(screen.getByText("workstation: “Shut down” is being carried out")).toBeInTheDocument();
    expect(screen.queryByText(/-\d+ s/)).not.toBeInTheDocument();
  });

  it("cancels with the keyboard, then says so until dismissed", async () => {
    const user = userEvent.setup();
    machine.power = request();
    db.powerRequests.push(machine.power);
    renderUi(<PowerBanner />);
    const cancel = await screen.findByRole("button", { name: "Cancel: Shut down of workstation" });
    await user.tab();
    expect(cancel).toHaveFocus();
    await user.keyboard("{Enter}");
    const banner = within(screen.getByRole("region", { name: "Power actions" }));
    expect(await banner.findByText("workstation: Shut down. Cancelled, nothing was done")).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("Cancelled, nothing was done");
    await user.click(banner.getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByRole("region", { name: "Power actions" })).not.toBeInTheDocument();
  });

  it("has no Cancel once the command runs", async () => {
    machine.power = request({ status: "RUNNING" });
    renderUi(<PowerBanner />);
    expect(await screen.findByText("workstation: “Shut down” is being carried out")).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("is refreshed by the stream word machines", async () => {
    const client = new QueryClient();
    const read = vi.fn(async () => 1);
    const off = new QueryObserver(client, { queryKey: ["power", { id: "m" }], queryFn: read }).subscribe(() => undefined);
    await waitFor(() => expect(read).toHaveBeenCalledTimes(1));
    const batcher = new InvalidationBatcher(client, 0, 0);
    batcher.kinds(["machines"]);
    await waitFor(() => expect(read).toHaveBeenCalledTimes(2));
    batcher.dispose();
    off();
  });
});

describe("the countdown", () => {
  // The server is at ten o'clock and the request is ten seconds old; this browser is an hour ahead.
  const SERVER = Date.parse("2026-01-01T10:00:10.000Z");
  const old = () => request({ requested_at: "2026-01-01T10:00:00.000Z", execute_at: "2026-01-01T10:00:30.000Z" });
  const wrongClock = () => {
    vi.useFakeTimers({ toFake: ["Date", "setInterval", "clearInterval"] });
    vi.setSystemTime(SERVER + 3_600_000);
  };
  it("goes by the time of the server, not by a wrong clock of the browser", async () => {
    wrongClock();
    machine.power = old();
    server.use(http.get("*/api/v1/machines", () => HttpResponse.json({ items: db.machines }, { headers: { Date: new Date(SERVER).toUTCString() } })));
    renderUi(<PowerBanner />);
    expect(await screen.findByText("workstation shuts down in 20 s")).toBeInTheDocument();
  });
});

describe("the request of the assistant", () => {
  const talk = makeTask({ id: uid(5, 950), title: "Sleep the laptop", tags: ["assistant"], status: "RUNNING" });
  const ask = makeApproval({ id: uid(10, 90), task_id: talk.id, tool_name: "mcp__mission-control__power_machine", action: "power_machine", risk: null, input: { machine_id: machine.id, action: "restart", execution_ids: [RUN] } });
  beforeAll(() => { db.tasks.push(talk); db.approvals.unshift(ask); });
  beforeEach(() => Object.assign(ask, { tool_name: "mcp__mission-control__power_machine", task_id: talk.id }));
  afterAll(() => { db.approvals.splice(db.approvals.indexOf(ask), 1); db.tasks.splice(db.tasks.indexOf(talk), 1); });
  const card = async () => within(await screen.findByRole("article", { name: ask.action }));

  it("shows names and the warning, and keeps the full input", async () => {
    const user = userEvent.setup();
    renderApp(`/approvals?id=${ask.id}`);
    const c = await card();
    expect(await c.findByText("Restart · workstation")).toBeInTheDocument();
    expect(c.getByRole("link", { name: runTitle })).toBeInTheDocument();
    expect(c.getByText(/Mission Control cannot wake it or switch it on/)).toBeInTheDocument();
    expect(c.getByText("Sleep, restart or shut down a computer")).toBeInTheDocument();
    expect(c.getByText(ask.tool_name)).toBeInTheDocument();
    expect(c.queryByText(new RegExp(RUN))).not.toBeInTheDocument();
    await user.click(c.getByRole("button", { name: "Full input" }));
    expect(c.getByText(new RegExp(RUN))).toBeInTheDocument();
    await waitFor(() => expect(c.getByRole("button", { name: /Approve/ })).toBeEnabled());
  });

  it.each([
    ["in the card", (a: Approval) => <ApprovalCard a={a} />],
    ["in the chat", (a: Approval) => <Ask a={a} />],
  ])("allows no yes before the names are there, and always a no (%s)", async (_, show) => {
    server.use(http.get("*/api/v1/machines/:id/power", () => HttpResponse.json({ error: { code: "x", message: "database is away" } }, { status: 500 })));
    renderUi(show(ask));
    expect(await screen.findByRole("button", { name: /Approve/ })).toBeDisabled();
    expect(await screen.findByText("database is away")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Approve/ })).toBeDisabled();
    expect(screen.getByRole("button", { name: /Reject/ })).toBeEnabled();
  });

  it("allows a yes when a run that was named has ended", async () => {
    ask.input = { ...ask.input, execution_ids: [RUN, uid(9, 9)] };
    renderUi(<ApprovalCard a={ask} />);
    expect(await screen.findByText(/A run that is not active any more/)).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: /Approve/ })).toBeEnabled());
  });

  it.each([
    ["another server", { tool_name: "mcp__other__power_machine" }],
    ["a longer name", { tool_name: "mcp__mission-control__not_power_machine" }],
    ["no conversation of the assistant", { task_id: uid(5, 1) }],
  ])("is shown as it came from %s", async (_, change) => {
    Object.assign(ask, change);
    renderUi(<ApprovalCard a={ask} />);
    const approve = await screen.findByRole("button", { name: /Approve/ });
    await waitFor(() => expect(approve).toBeEnabled());
    expect(screen.getByText(ask.tool_name)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Full input" })).toBeInTheDocument();
    expect(screen.queryByText(/cannot wake/)).not.toBeInTheDocument();
  });

  it("is answered at once or not at all: offline, a yes is not held back", async () => {
    const user = userEvent.setup();
    let calls = 0;
    server.use(http.post("*/api/v1/approvals/:id/decision", () => { calls++; return HttpResponse.error(); }));
    renderUi(<ApprovalCard a={ask} />);
    const yes = await screen.findByRole("button", { name: /Approve/ });
    await waitFor(() => expect(yes).toBeEnabled());
    onlineManager.setOnline(false);
    try {
      await user.click(yes);
      await waitFor(() => expect(calls).toBe(1));
      await waitFor(() => expect(yes).toBeEnabled()); // it failed; it does not wait to be sent
    } finally {
      onlineManager.setOnline(true);
    }
    await new Promise((r) => setTimeout(r, 1500)); // no retry either
    expect(calls).toBe(1);
  });
});
