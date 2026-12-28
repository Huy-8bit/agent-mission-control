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
  it("shows the supervisor first, then the workers by state with their model, and opens one", async () => {
    const user = userEvent.setup();
    const { router } = renderApp(TEAM);
    const rows = (await team()).getAllByRole("button").map((b) => b.textContent ?? "");
    expect(rows).toHaveLength(5);
    expect(rows[0]).toMatch(/^Supervisor.*Running.*claude-opus-5-6/);
    expect(rows[1]).toMatch(/Build the export endpoint.*Implementer.*Running.*claude-sonnet-5-6.*Is changing files/);
    // What the provider has not reported is not filled in from the plan.
    expect(rows[2]).toMatch(/Add the download button.*Model unknown/);
    expect(rows[3]).toMatch(/Check the column names.*Error.*The finance report template was not found/);
    expect(rows[4]).toMatch(/Find where orders are listed.*The list is built in src\/orders\/list\.tsx\./);
    expect(screen.getByText("1 of 4 workers finished")).toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "Ready to be called on, not started" })).not.toBeInTheDocument();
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
    expect(screen.getByText("Chosen automatically")).toBeInTheDocument();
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
  it("shows the planned crew as available while no worker has started", async () => {
    const kept = db.agents;
    db.agents = kept.filter((a) => a.session_id !== uid(4, 7) || a.is_main);
    renderApp(TEAM);
    expect(await screen.findByText("The supervisor is still reading and planning. No worker has started yet.")).toBeInTheDocument();
    const ready = within(screen.getByRole("list", { name: "Ready to be called on, not started" }));
    expect(ready.getAllByRole("listitem").map((x) => x.textContent)).toEqual(["ArchitectStrongestOpus", "ImplementerNo model fixed", "ReviewerStrongestOpus"]);
    expect(ready.queryByRole("button")).not.toBeInTheDocument();
    expect(screen.queryByText(/workers finished/)).not.toBeInTheDocument();
    db.agents = kept;
  });
  it("says that a run gave no work away, and that one agent does it", async () => {
    const kept = db.agents;
    db.agents = kept.filter((a) => a.session_id !== uid(4, 7) || a.is_main);
    const run = db.executions.find((x) => x.id === uid(7, 5));
    const task = db.tasks.find((t) => t.id === uid(5, 15));
    if (!run || !task) throw new Error("fixture");
    const before = { ...task }, config = { ...run.config };
    Object.assign(task, { status: "WAITING_FOR_USER", active_execution_id: null });
    run.status = "COMPLETED";
    const first = renderApp(TEAM);
    expect(await screen.findByText("No work was given to a worker")).toBeInTheDocument();
    first.unmount();
    run.config = { ...config, team: "solo" };
    renderApp(TEAM);
    expect(await screen.findByText("One agent does this work")).toBeInTheDocument();
    Object.assign(task, before);
    Object.assign(run, { status: "RUNNING", config });
    db.agents = kept;
  });
  it("shows who would do a task that has not run", async () => {
    renderApp(`/tasks/${uid(5, 5)}`);
    expect(await screen.findByRole("heading", { name: "The team for this task" })).toBeInTheDocument();
    const roles = within(screen.getByRole("list", { name: "Workers it can call on" }));
    expect(roles.getAllByRole("listitem")).toHaveLength(10);
    expect(screen.queryByRole("button", { name: "Adjust models" })).not.toBeInTheDocument();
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
  const made = () => db.detail[db.tasks[0]?.id ?? ""]?.exec_config;
  it("is a supervisor with workers unless the person chooses otherwise", async () => {
    const { user, dialog } = await open();
    expect(dialog.getByRole("radio", { name: "Supervisor + workers" })).toBeChecked();
    const crew = within(dialog.getByRole("list", { name: "Workers it can call on" })).getAllByRole("listitem").map((x) => x.textContent ?? "");
    expect(crew).toHaveLength(10);
    expect(crew[0]).toMatch(/^Explorer.*Haiku/);
    expect(crew[3]).toMatch(/^Implementer.*Sonnet/);
    expect(crew[7]).toMatch(/^Reviewer.*Opus/);
    await user.click(dialog.getByRole("checkbox", { name: "Use the team even for one short question" }));
    await user.click(dialog.getByRole("button", { name: "Create, run later" }));
    await waitFor(() => expect(made()).toMatchObject({ team: "lead", permission_mode: "default" }));
  });
  it("takes a model per role, and from a preset", async () => {
    const { user, dialog } = await open();
    await user.click(dialog.getByRole("button", { name: "Adjust models" }));
    expect(dialog.getByRole("button", { name: "Recommended" })).toHaveAttribute("aria-pressed", "true");
    await user.click(dialog.getByRole("button", { name: "Economy" }));
    expect(dialog.getByRole("combobox", { name: "Model of the supervisor" })).toHaveTextContent("Balanced");
    await user.click(dialog.getByRole("button", { name: "Best quality" }));
    await user.click(dialog.getByRole("combobox", { name: "Model for Implementer" }));
    await user.click(await screen.findByRole("option", { name: /^Haiku/ }));
    await user.click(dialog.getByRole("button", { name: "Create, run later" }));
    await waitFor(() => expect(made()).toMatchObject({ model: "@strong", role_models: { architect: "@strong", implementer: "haiku", reviewer: "@strong", explorer: "@strong" } }));
  });
  it("says when one model is set for all workers, and lets it go for this task", async () => {
    const { user, dialog } = await open();
    await user.click(dialog.getByRole("button", { name: "More options" }));
    await user.click(dialog.getByRole("combobox", { name: "One model for all workers" }));
    await user.click(await screen.findByRole("option", { name: /^Haiku/ }));
    expect(dialog.getByRole("note")).toHaveTextContent("One model is set for all workers: Haiku.");
    await user.click(dialog.getByRole("button", { name: "Remove for this task" }));
    expect(dialog.queryByRole("note")).not.toBeInTheDocument();
  });
  it("leaves the roles open where the project sets one model for all, and says what a choice changes", async () => {
    const project = db.projects.find((p) => p.id === uid(12, 1));
    if (!project) throw new Error("fixture");
    project.subagent_model = "haiku";
    const { user, dialog } = await open();
    await user.click(dialog.getByRole("combobox", { name: "Workspace" }));
    await user.click(await screen.findByRole("option", { name: /Storefront/ }));
    await user.click(dialog.getByRole("combobox", { name: "Project" }));
    await user.click(await screen.findByRole("option", { name: /Checkout/ }));
    expect(dialog.getByRole("note")).toHaveTextContent("sets Haiku for all workers");
    await user.click(dialog.getByRole("button", { name: "Adjust models" }));
    await user.click(dialog.getByRole("combobox", { name: "Model for Reviewer" }));
    await user.click(await screen.findByRole("option", { name: /^Opus/ }));
    expect(dialog.getByRole("note")).toHaveTextContent("is only the default of the other roles");
    expect(dialog.getByRole("combobox", { name: "Model for Implementer" })).toHaveTextContent("Haiku");
    project.subagent_model = "";
  });
  it("is named by the first line of what should be done when it has no title", async () => {
    const user = userEvent.setup();
    renderApp("/tasks");
    await user.click((await screen.findAllByRole("button", { name: /New task/ }))[0] as HTMLElement);
    const dialog = within(await screen.findByRole("dialog"));
    await user.type(dialog.getByRole("textbox", { name: "What should be done" }), "Round the prices{Enter}in the cart");
    await user.click(dialog.getByRole("button", { name: "Create, run later" }));
    await waitFor(() => expect(db.tasks[0]?.title).toBe("Round the prices"));
  });
  it("offers no workers where the tool reports no sub-agents", async () => {
    for (const p of db.providers) if (p.descriptor.id === "claude-code") p.descriptor.capabilities.agent_definitions = { level: "unsupported" };
    const { dialog } = await open();
    await waitFor(() => expect(dialog.queryByRole("radio", { name: "Supervisor + workers" })).not.toBeInTheDocument());
    expect(dialog.getByRole("radio", { name: "One agent" })).toBeChecked();
    expect(dialog.queryByRole("list", { name: "Workers it can call on" })).not.toBeInTheDocument();
  });
  it("keeps the workers of a collector that does not name agent definitions yet", async () => {
    for (const p of db.providers) if (p.descriptor.id === "claude-code") delete p.descriptor.capabilities.agent_definitions;
    const { dialog } = await open();
    expect(await dialog.findByRole("radio", { name: /Supervisor \+ workers/ })).toBeChecked();
  });
});
