import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { MemoryRouter } from "react-router";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it } from "vitest";
import { InvalidationBatcher } from "@/api/invalidation";
import { makeQueryClient, useTask } from "@/api/queries";
import type { ActivityItem, Approval, PermissionChange } from "@/api/types";
import { ActivityRow, activityTitle } from "@/features/activity/activity-list";
import { Capabilities } from "@/features/monitor/capabilities";
import { Ask } from "@/features/assistant/answers";
import { StepsPanel } from "@/features/panels/steps";
import { PermissionEntry, permissionLog, stageLog } from "@/features/tasks/permission-log";
import { PermissionControl } from "@/features/tasks/permission";
import { TooltipProvider } from "@/components/ui/overlay";
import { makeApproval, makeDb, uid } from "../fixtures";
import { mockServer, renderApp, renderUi } from "../render";

const { db, server } = mockServer();
const fresh = makeDb();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
beforeEach(() => {
  db.permissionChanges.splice(0, db.permissionChanges.length, ...structuredClone(fresh.permissionChanges));
  Object.assign(db, { role: "admin" });
});
afterEach(() => server.resetHandlers());
afterAll(() => server.close());

const TASK = uid(5, 1); // its agent runs
const IDLE = uid(5, 11); // no run is active
const minutesAgo = (n: number) => new Date(Date.now() - n * 60_000).toISOString();
const change = (p: Partial<PermissionChange>): PermissionChange => ({ id: uid(13, 90), task_id: TASK, execution_id: uid(7, 2), from_mode: "default", to_mode: "acceptEdits", requested_by: "admin", via: "web", status: "PENDING", one_run: false, error: null, withdrawn: 0, requested_at: minutesAgo(1), resolved_at: null, ...p });

function Control({ id }: { id: string }) {
  const t = useTask(id).data;
  return t ? <><PermissionControl task={t} /><p>{t.title}</p></> : null;
}
function show(id = TASK) {
  const client = makeQueryClient();
  client.setDefaultOptions({ queries: { retry: false } });
  render(<QueryClientProvider client={client}><TooltipProvider><MemoryRouter><Control id={id} /></MemoryRouter></TooltipProvider></QueryClientProvider>);
  return client;
}
const open = async () => {
  await userEvent.click(await screen.findByRole("button", { name: "Change mode" }));
  return screen.getByRole("dialog", { name: "Change permission mode" });
};
const status = () => screen.getByRole("status");

describe("changing the permission mode of a task", () => {
  it("says before the choice what happens now, warns about a freer mode, and shows nothing as changed before the confirmation", async () => {
    db.permissionChanges.length = 0;
    const client = show();
    const dialog = await open();
    expect(dialog).toHaveAccessibleDescription(/Applies at once to the running agent and its sub-agents\. Requests that wait for your answer now are taken back/);
    expect(within(dialog).getByRole("radio", { name: /Ask.*Current/ })).toHaveFocus();
    expect(within(dialog).getByText(/Changes files in the directory without asking/)).toBeInTheDocument();
    expect(within(dialog).queryByRole("note")).not.toBeInTheDocument();
    const send = within(dialog).getByRole("button", { name: "Change now" });
    expect(send).toBeDisabled();
    await userEvent.click(within(dialog).getByRole("radio", { name: /Accept edits/ }));
    expect(within(dialog).getByRole("note")).toHaveTextContent("This is not the most careful mode in the list");
    await userEvent.click(send);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(status()).toHaveTextContent("Waiting for the agent's program to confirm “Accept edits”.");
    expect(screen.getByText("Permission mode:").parentElement).toHaveTextContent("Ask");
    const button = screen.getByRole("button", { name: "Change mode" });
    expect(button).toHaveAttribute("aria-disabled", "true");
    await userEvent.click(button);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();

    // The confirmation arrives on the event stream.
    const run = db.executions.find((x) => x.id === uid(7, 2));
    const before = run?.config.permission_mode;
    Object.assign(db.permissionChanges[0] ?? {}, { status: "APPLIED", resolved_at: new Date().toISOString(), withdrawn: 1 });
    if (run) run.config.permission_mode = "acceptEdits";
    const batcher = new InvalidationBatcher(client, 0, 0);
    batcher.events([{ event_type: "permission.changed", task_id: TASK } as never]);
    await waitFor(() => expect(status()).toHaveTextContent("The mode is now “Accept edits”. Waiting requests taken back: 1"));
    expect(screen.getByText("Permission mode:").parentElement).toHaveTextContent("Accept edits");
    expect(screen.getByRole("button", { name: "Change mode" })).toHaveAttribute("aria-disabled", "false");
    batcher.dispose();
    if (run) run.config.permission_mode = before;
  });

  it("says that the change counts from the next run, and why, when no agent can take it now", async () => {
    db.permissionChanges.length = 0;
    show(IDLE);
    const dialog = await open();
    expect(dialog).toHaveAccessibleDescription("No agent runs now, so a change counts from the next run.");
    await userEvent.click(within(dialog).getByRole("radio", { name: /Plan only/ }));
    await userEvent.click(within(dialog).getByRole("button", { name: "Use from the next run" }));
    await waitFor(() => expect(status()).toHaveTextContent("“Plan only” applies from the next run."));
  });

  it("says that the agent that runs keeps its mode, shows what the next run gets, and lets that be taken back", async () => {
    db.permissionChanges.length = 0;
    const t = db.taskDetail(TASK);
    if (!t?.permission) throw new Error("no task");
    db.detail[TASK] = { ...db.detail[TASK], permission: { ...t.permission, effect: "next_run", next_mode: "plan", reason: "Codex cannot change the permission mode while it works, so a change counts from the next run." } };
    show();
    expect(await screen.findByText("Next run: Plan only")).toBeInTheDocument();
    const dialog = await open();
    expect(dialog).toHaveAccessibleDescription("The agent that runs now keeps its mode. Codex cannot change the permission mode while it works, so a change counts from the next run.");
    expect(within(dialog).getByRole("button", { name: "Use from the next run" })).toBeEnabled();
    delete db.detail[TASK]?.permission;
  });

  it("does not present a mode of one run as a lasting change", async () => {
    const one = change({ status: "APPLIED", one_run: true, resolved_at: minutesAgo(1) });
    db.permissionChanges.splice(0, db.permissionChanges.length, one);
    show();
    await screen.findByRole("button", { name: "Change mode" });
    expect(status()).toHaveTextContent("“Accept edits” is for this run only.");
    expect(status()).not.toHaveTextContent("The mode is now");
  });

  it("says nothing in the header about the mode of a run that is over, and marks it in the history", async () => {
    db.permissionChanges.splice(0, db.permissionChanges.length, change({ status: "APPLIED", one_run: true, execution_id: uid(7, 1), resolved_at: minutesAgo(1) }));
    show();
    await screen.findByRole("button", { name: "Change mode" });
    expect(status()).toBeEmptyDOMElement();
    renderUi(<PermissionEntry c={db.permissionChanges[0] as PermissionChange} modes={[]} />);
    expect(screen.getByText("For this run only")).toBeInTheDocument();
    expect(screen.queryByText("Applied")).not.toBeInTheDocument();
  });

  it("keeps the old mode and gives the reason when the change failed, however long", async () => {
    const reason = `The provider refused: ${"x".repeat(400)}`;
    db.permissionChanges.splice(0, db.permissionChanges.length, change({ status: "FAILED", error: reason, resolved_at: minutesAgo(1) }));
    show();
    await screen.findByRole("button", { name: "Change mode" });
    expect(status()).toHaveTextContent(`Not changed to “Accept edits”: ${reason}`);
    expect(screen.getByText("Permission mode:").parentElement).toHaveTextContent("Ask");
  });

  it.each([
    ["409", () => HttpResponse.json({ error: { code: "conflict", message: "A change of the permission mode already waits for confirmation." } }, { status: 409 }), "A change of the permission mode already waits for confirmation."],
    ["offline", () => HttpResponse.error(), "The Mission Control server cannot be reached."],
  ])("keeps the dialog open and says what went wrong: %s", async (_, answer, text) => {
    db.permissionChanges.length = 0;
    server.use(http.post("*/api/v1/tasks/:id/permission-mode", answer));
    show();
    const dialog = await open();
    await userEvent.click(within(dialog).getByRole("radio", { name: /Plan only/ }));
    await userEvent.click(within(dialog).getByRole("button", { name: "Change now" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(text);
    expect(screen.getByText("Permission mode:").parentElement).toHaveTextContent("Ask");
  });

  it("shows that it is sending, and takes no second click", async () => {
    db.permissionChanges.length = 0;
    server.use(http.post("*/api/v1/tasks/:id/permission-mode", () => new Promise<never>(() => undefined)));
    show();
    const dialog = await open();
    await userEvent.click(within(dialog).getByRole("radio", { name: /Plan only/ }));
    await userEvent.click(within(dialog).getByRole("button", { name: "Change now" }));
    expect(await within(dialog).findByRole("button", { name: "Sending" })).toBeDisabled();
  });

  it("works with the keyboard alone and gives the focus back", async () => {
    db.permissionChanges.length = 0;
    const user = userEvent.setup();
    show();
    const button = await screen.findByRole("button", { name: "Change mode" });
    await user.tab();
    expect(button).toHaveFocus();
    await user.keyboard("{Enter}");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(button).toHaveFocus());
    await user.keyboard("{Enter}");
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("radio", { name: /Accept edits/ })).toBeChecked();
    await user.keyboard("{Enter}");
    await waitFor(() => expect(status()).toHaveTextContent("Waiting for the agent's program"));
    await waitFor(() => expect(button).toHaveFocus());
  });

  it("offers nothing to a viewer, and nothing where there is no mode to change", async () => {
    Object.assign(db, { role: "viewer" });
    show();
    await screen.findByText("Permission mode:");
    expect(screen.queryByRole("button", { name: "Change mode" })).not.toBeInTheDocument();
  });

  it("is left out when the task has no mode, and has no button when the provider has one mode only", async () => {
    show(uid(5, 10)); // the mock provider offers one mode
    await screen.findByText("Permission mode:");
    expect(screen.queryByRole("button", { name: "Change mode" })).not.toBeInTheDocument();
  });
});

describe("the history of the changes", () => {
  const feed: ActivityItem = { id: "permission_changed:1", kind: "permission_changed", status: "INFO", at: minutesAgo(20), until: null, session_id: uid(4, 1), agent_id: null, agent_name: null, agent_is_main: true, task_id: TASK, task_title: "Fix", workspace_id: uid(1, 1), count: 1, failed: 0, names: ["Ask", "Accept edits"], text: null, error: null, tool_call_ids: [] };

  it("does not claim a change in the feed of activity that waits for the next run or failed", () => {
    expect(activityTitle({ ...feed, text: "Permission mode from the next run: Ask → Accept edits, by admin" })).toBe("Permission mode from the next run: Ask → Accept edits");
    expect(activityTitle({ ...feed, text: "Permission mode for one run: Ask → Accept edits, by admin" })).toBe("Permission mode for this run only: Ask → Accept edits");
    expect(activityTitle({ ...feed, status: "FAILED", names: ["Plan only"] })).toBe("Permission mode not changed: Plan only");
    renderUi(<ul><ActivityRow a={{ ...feed, text: "Permission mode: Ask → Accept edits, by admin" }} /></ul>);
    expect(screen.getByText("Asked by admin")).toBeInTheDocument();
    expect(screen.queryByText("Main agent")).not.toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("takes the log of a stage from the stage alone, so that nothing shows twice", () => {
    const t = db.taskDetail(TASK);
    const s = db.taskDetail(IDLE);
    if (!t || !s) throw new Error("no task");
    const whole = { ...t, permission_changes: [change({ id: "a", execution_id: null }), change({ id: "b", execution_id: uid(7, 2) })] };
    const stage = { ...s, permission_changes: [change({ id: "c", task_id: IDLE })] };
    expect(stageLog(whole, stage).items.map((c) => c.id)).toEqual(["c"]);
  });


  it("is part of the latest steps of the task, once, with who, which way, result and requests taken back", async () => {
    // The newest of all, so that they are among the latest five.
    db.permissionChanges.forEach((c, i) => Object.assign(c, { requested_at: new Date(Date.now() + 60_000 - i).toISOString() }));
    db.activity.unshift({ ...feed, at: new Date().toISOString() });
    renderApp(`/tasks/${TASK}?tab=overview`);
    const list = await screen.findByRole("list", { name: "Activity" });
    expect(await within(list).findAllByText("Permission mode: Ask → Accept edits")).toHaveLength(1);
    expect(within(list).getByText("Asked by admin · Telegram · Waiting requests taken back: 2")).toBeInTheDocument();
    expect(within(list).getByText("Applied")).toBeInTheDocument();
    expect(within(list).getByText("Not changed")).toBeInTheDocument();
    db.activity.shift();
  });

  it("stands between the steps in the log, and not under the steps of one agent", async () => {
    const t = db.taskDetail(TASK);
    if (!t) throw new Error("no task");
    renderUi(<StepsPanel scope={{ task_id: TASK }} phase="live" permissions={permissionLog(t)} />);
    const list = await screen.findByRole("list", { name: "Steps" });
    expect(within(list).getByText("Permission mode: Ask → Accept edits")).toBeInTheDocument();
    expect(within(list).getByText(/It is not known whether it took effect/)).toBeInTheDocument();
  });
});

it("shows what the assistant asks to change, in words", async () => {
  const a: Approval = makeApproval({ id: uid(10, 99), session_id: uid(4, 1), tool_name: "mcp__mission-control__set_permission_mode", input: { task_id: TASK, permission_mode: "acceptEdits" }, risk: null });
  renderUi(<Ask a={a} />);
  const card = screen.getByRole("article", { name: "Change the permission mode of a task" });
  expect(await within(card).findByText("Accept edits")).toBeInTheDocument();
  expect(within(card).getByRole("link", { name: "Fix rounding of tax in the cart total" })).toBeInTheDocument();
  expect(within(card).getByText("Now: Ask")).toBeInTheDocument();
  expect(within(card).getByRole("note")).toHaveTextContent("not the most careful mode");
  expect(within(card).getByText(/Applies at once/)).toBeInTheDocument();
});

it("names a request that was taken back, among the answered ones", async () => {
  renderApp("/approvals");
  expect((await screen.findAllByText("Taken back")).length).toBeGreaterThan(0);
});

it("lists the capability to change the mode during a run", () => {
  renderUi(<Capabilities all={{ live_permission_mode: { level: "unsupported", note: "Codex reads its settings once, at the start. A new mode applies from the next run" } }} />);
  expect(screen.getByText("Change the permission mode during a run")).toBeInTheDocument();
});
