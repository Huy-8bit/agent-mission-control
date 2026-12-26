import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { useUi } from "@/stores/ui";
import { uid } from "../fixtures";
import { mockServer, renderApp } from "../render";

const { db, server } = mockServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => { server.resetHandlers(); useUi.setState(useUi.getInitialState()); vi.restoreAllMocks(); });
afterAll(() => server.close());

const TEAM = `/tasks/${uid(5, 15)}`;
const team = async () => within(await screen.findByRole("list", { name: "The team" }));

describe("the team of a task", () => {
  it("shows the main agent first, then the workers at work, then the finished ones, and opens one", async () => {
    const user = userEvent.setup();
    const { router } = renderApp(TEAM);
    const rows = (await team()).getAllByRole("button").map((b) => b.textContent ?? "");
    expect(rows).toHaveLength(5);
    expect(rows[0]).toMatch(/^Main agent.*Running/);
    expect(rows[1]).toMatch(/Build the export endpoint.*implementer.*Running · Is changing files/);
    expect(rows[3]).toMatch(/Check the column names.*Error · The finance report template was not found/);
    expect(rows[4]).toMatch(/Find where orders are listed.*The list is built in src\/orders\/list\.tsx\./);
    expect(screen.getByText("2 working · 1 finished · 1 with an error")).toBeInTheDocument();
    await user.click((await team()).getByRole("button", { name: /Add the download button/ }));
    expect(router.state.location.search).toContain(`agent=${uid(6, 52)}`);
  });
  it("folds many finished workers and says when the server chose the team", async () => {
    const user = userEvent.setup();
    const done = db.agents.find((a) => a.id === uid(6, 53));
    if (!done) throw new Error("fixture");
    const before = db.agents.length;
    for (let i = 0; i < 6; i++) db.agents.push({ ...done, id: uid(6, 900 + i), name: `Done ${i}` });
    const run = db.executions.find((x) => x.id === uid(7, 5));
    Object.assign(run?.config ?? {}, { team_auto: true });
    renderApp(TEAM);
    const fold = await screen.findByRole("button", { name: "7 workers finished" });
    expect((await team()).queryByRole("button", { name: /Done 0/ })).not.toBeInTheDocument();
    expect(screen.getByText("Chosen automatically by the size of the work")).toBeInTheDocument();
    await user.click(fold);
    expect((await team()).getByRole("button", { name: /Done 0/ })).toBeInTheDocument();
    db.agents.splice(before);
  });
  it("keeps one card per permission request when the conversation stands beside the work", async () => {
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(1200);
    renderApp(`/tasks/${uid(5, 1)}`);
    expect(await screen.findByText("A permission request is waiting. It is shown under Progress.")).toBeInTheDocument();
    expect(screen.getAllByRole("article", { name: "Remove the old build and build again" })).toHaveLength(1);
    expect(screen.getByRole("button", { name: "Stop execution" })).toBeInTheDocument();
  });
  it("keeps the old addresses", async () => {
    renderApp(`/tasks/${uid(5, 1)}?tab=files`);
    expect(await screen.findByRole("tab", { name: "Changes", selected: true })).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "Files" })).toBeChecked();
  });
});

describe("who does a new task", () => {
  const open = async () => {
    const user = userEvent.setup();
    renderApp("/tasks");
    await user.click((await screen.findAllByRole("button", { name: /New task/ }))[0] as HTMLElement);
    const dialog = within(await screen.findByRole("dialog"));
    await user.type(dialog.getByRole("textbox", { name: /Title/ }), "Sort the prices");
    return { user, dialog };
  };
  it("is decided by the size of the work unless the person chooses", async () => {
    const { user, dialog } = await open();
    expect(dialog.getByRole("radio", { name: "Automatic (recommended)" })).toBeChecked();
    await user.click(dialog.getByRole("radio", { name: "Main agent + workers" }));
    await user.click(dialog.getByRole("button", { name: "Create, run later" }));
    await waitFor(() => expect(db.detail[db.tasks[0]?.id ?? ""]?.exec_config).toMatchObject({ team: "lead", permission_mode: "default" }));
  });
  it("offers no workers where the tool reports no sub-agents", async () => {
    for (const p of db.providers) if (p.descriptor.id === "claude-code") delete p.descriptor.capabilities.subagent_observation;
    const { dialog } = await open();
    await waitFor(() => expect(dialog.queryByRole("radio", { name: "Main agent + workers" })).not.toBeInTheDocument());
    expect(dialog.getByRole("radio", { name: "One agent" })).toBeInTheDocument();
  });
});
