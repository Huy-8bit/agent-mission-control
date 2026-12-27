import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import type { WorkflowStage } from "@/api/types";
import { roleRows } from "@/features/library/role";
import { fromFile, toFile } from "@/features/library/transfer";
import { addStage, cannotConnect, connect, disconnect, problemsOf, remove, serverProblem, toDrafts, toStages, workflowRows } from "@/features/workflow/model";
import { uid } from "../fixtures";
import { mockServer, renderApp } from "../render";

const { db, server } = mockServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => server.resetHandlers());
afterAll(() => server.close());

const stage = (key: string, p: Partial<WorkflowStage> = {}): WorkflowStage => ({ key, name: key, role: "implementer", instructions: "", ...p });
const after = (l: WorkflowStage[] | null) => l?.map((s) => [s.key, s.after]);

describe("agent library", () => {
  it("saves the tools and the model of an agent", async () => {
    const user = userEvent.setup();
    renderApp("/library");
    await user.click(await screen.findByRole("button", { name: "Edit Reviewer" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("combobox", { name: "Model" }));
    await user.click(await screen.findByRole("option", { name: /Fast and cheap/ }));
    const tools = within(dialog).getByRole("group", { name: "Tools" });
    await user.click(within(tools).getByRole("button", { name: "Read" }));
    await user.type(within(tools).getByRole("textbox"), "mcp__docs__search{Enter}");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(db.factory.roles.find((r) => r.key === "reviewer")).toMatchObject({ model: "@fast", tools: ["Read", "mcp__docs__search"] }));
  });
  it("changes the model on the card and keeps the other fields", async () => {
    const user = userEvent.setup();
    renderApp("/library");
    const before = db.factory.roles.find((r) => r.key === "architect");
    await user.click(await screen.findByRole("combobox", { name: "Model of Architect" }));
    await user.click(await screen.findByRole("option", { name: /Balanced/ }));
    await waitFor(() => expect(db.factory.roles.find((r) => r.key === "architect")).toMatchObject({ model: "@balanced", instructions: before?.instructions, read_only: true }));
    expect(await within(await screen.findByRole("list", { name: "Balanced models" })).findByRole("listitem", { name: "Architect" })).toBeInTheDocument();
  });
  it("explains the way of a task, and says where a project overrides the roles", async () => {
    const project = db.projects[0];
    if (!project) throw new Error("no project in the fixtures");
    const was = project.subagent_model;
    project.subagent_model = "@fast";
    renderApp("/library");
    expect(await screen.findByRole("list", { name: "How a task is done" })).toHaveTextContent("The supervisor splits the task");
    expect(screen.getByRole("region", { name: "Supervisor" })).toHaveTextContent("strongest model");
    expect(await screen.findByRole("note")).toHaveTextContent(`In project ${project.name}, all workers use Fast and cheap. This overrides the models chosen here.`);
    project.subagent_model = was;
  });
  it("clones an agent under a free key and shows what it is told", async () => {
    const user = userEvent.setup();
    renderApp("/library");
    await user.click(await screen.findByRole("button", { name: "More for Reviewer" }));
    await user.click(await screen.findByRole("menuitem", { name: "Clone" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByRole("textbox", { name: /Key/ })).toHaveValue("reviewer-2");
    expect(within(dialog).getByRole("complementary", { name: "What the agent is told" })).toHaveTextContent("- reviewer-2:");
    await user.clear(within(dialog).getByRole("textbox", { name: /Key/ }));
    await user.type(within(dialog).getByRole("textbox", { name: /Key/ }), "architect");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(await within(dialog).findByText("Another agent has this key")).toBeInTheDocument();
  });
  it("checks a file, and never replaces an agent without saying so", async () => {
    expect(() => fromFile("roles", "{")).toThrow("not a JSON file");
    expect(() => fromFile("roles", toFile("workflows", []))).toThrow("no exported agents");
    const [bad] = roleRows([{ key: "Big Key", name: 5, description: "d", instructions: "i" }], db.factory.roles);
    expect(bad?.problems).toEqual(["Name: must be a text"]);

    const user = userEvent.setup();
    const reviewer = db.factory.roles.find((r) => r.key === "reviewer");
    const text = toFile("roles", [{ ...reviewer, instructions: "Something else" }, { key: "release-notes", name: "Release notes", description: "Tests", instructions: "Test it" }]);
    renderApp("/library");
    await user.click(await screen.findByRole("button", { name: "Import" }));
    const dialog = await screen.findByRole("dialog");
    await user.upload(within(dialog).getByLabelText("File to import"), new File([text], "agents.json", { type: "application/json" }));
    expect(await within(dialog).findByText("Exists already. Replacing it changes: How it works")).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Import 1" })); // only the new one
    await waitFor(() => expect(db.factory.roles.some((r) => r.key === "release-notes")).toBe(true));
    expect(db.factory.roles.find((r) => r.key === "reviewer")?.instructions).toBe(reviewer?.instructions);
  });
  it("makes a draft to test a sub-agent", async () => {
    const user = userEvent.setup();
    const { router } = renderApp("/library");
    const role = db.factory.roles.find((r) => r.subagent);
    await user.click(await screen.findByRole("button", { name: `More for ${role?.name}` }));
    await user.click(await screen.findByRole("menuitem", { name: "Test with a task" }));
    await user.type(within(await screen.findByRole("dialog")).getByRole("textbox"), "Look at the cart");
    await user.click(screen.getByRole("button", { name: "Create draft" }));
    await waitFor(() => expect(router.state.location.pathname).toMatch(/^\/tasks\//));
    expect(db.tasks[0]?.status).toBe("DRAFT");
  });
});

describe("stages of a workflow", () => {
  it("writes out what a stage waits for, and leaves it out again where the order says it", () => {
    const l = toDrafts([stage("a"), stage("b"), stage("c", { after: [] })]);
    expect(l.map((s) => s.after)).toEqual([[], ["a"], []]);
    expect(after(toStages(l))).toEqual([["a", undefined], ["b", undefined], ["c", []]]);
  });
  it("connects and disconnects, and puts earlier stages first", () => {
    let l = toDrafts([stage("a"), stage("b"), stage("c")]);
    l = connect(disconnect(l, "b", "c"), "a", "c"); // b and c both wait for a
    expect(after(toStages(l))).toEqual([["a", undefined], ["b", undefined], ["c", ["a"]]]);
    l = disconnect(l, "a", "b");
    l = connect(l, "c", "b");
    expect(after(toStages(l))).toEqual([["a", undefined], ["c", undefined], ["b", undefined]]);
  });
  it("refuses a circle, and a stage that waits for itself", () => {
    const l = toDrafts([stage("a"), stage("b"), stage("c")]);
    expect(cannotConnect(l, "c", "a")).toMatch(/wait for each other/);
    expect(connect(l, "c", "a")).toEqual(l);
    expect(cannotConnect(l, "a", "a")).toMatch(/itself/);
    expect(toStages(toDrafts([stage("a", { after: ["b"] }), stage("b", { after: ["a"] })]))).toBeNull();
  });
  it("closes the gap of a removed stage and adds one after the chosen one", () => {
    const l = toDrafts([stage("a"), stage("b"), stage("c")]);
    expect(remove(l, "b").map((s) => s.after)).toEqual([[], ["a"]]);
    expect(addStage(l, "a", "implementer").stages.at(-1)).toMatchObject({ key: "stage-4", after: ["a"] });
  });
  it("finds a missing agent and a double key, and places the server's complaint", () => {
    const l = toDrafts([stage("a"), stage("b", { role: "nobody" })]).map((s) => ({ ...s, key: "a" }));
    const p = problemsOf({ name: "x", description: "", stages: l }, db.factory.roles, ["X"]);
    expect(p.name).toMatch(/Another workflow/);
    expect(p.stages.b?.join()).toMatch(/same key.*nobody/);
    expect(serverProblem("Stage 2 needs a role that exists", l).uid).toBe("b");
  });
  it("checks an imported workflow", () => {
    const rows = workflowRows([{ name: "W", stages: [stage("a", { after: ["z"] })] }, { name: "Software factory", stages: [stage("a")] }], db.factory.workflows, db.factory.roles);
    expect(rows[0]?.problems).toEqual(['Stage 1 waits for "z", which is not in the workflow.']);
    expect(rows[1]).toMatchObject({ problems: [], existing: { locked: true }, copy: { name: "Software factory 2" } });
  });
});

describe("workflow builder", () => {
  it("shows a built-in workflow read-only and offers a clone", async () => {
    const user = userEvent.setup();
    renderApp("/workflows");
    await user.click(await screen.findByRole("button", { name: "Open Software factory" }));
    expect(await screen.findByText(/comes with Mission Control/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add stage" })).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Clone to change" }));
    await user.click(await screen.findByRole("radio", { name: /List/ }));
    const third = await screen.findByRole("listitem", { name: "Stage 3" });
    await user.click(within(third).getByRole("button", { name: /Review/ }));
    const waits = within(third).getByRole("group", { name: "Waits for" });
    await user.click(within(waits).getByRole("checkbox", { name: "Build" }));
    await user.click(within(waits).getByRole("checkbox", { name: "Plan" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(db.factory.workflows.some((w) => w.name === "Software factory 2")).toBe(true));
    const mine = db.factory.workflows.find((w) => w.name === "Software factory 2");
    expect(after(mine?.stages ?? null)).toEqual([["plan", undefined], ["build", undefined], ["review", ["plan"]]]);
  });
  it("shows what is missing at the stage, and asks before changes are lost", async () => {
    const user = userEvent.setup();
    const { router } = renderApp("/workflows?as=list");
    await user.click(await screen.findByRole("button", { name: "New workflow" }));
    await user.type(await screen.findByRole("textbox", { name: /^Name/ }), "Mine");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Give the stage a name of 1 to 80 characters.")).toBeInTheDocument();
    await user.click(screen.getByRole("link", { name: /Projects/ }));
    const ask = await screen.findByRole("alertdialog");
    await user.click(within(ask).getByRole("button", { name: "Cancel" }));
    expect(router.state.location.pathname).toBe("/workflows");
  });
});

describe("projects and knowledge", () => {
  it("sets up a project with knowledge from what is found in its folder", async () => {
    const user = userEvent.setup();
    renderApp(`/projects?workspace=${uid(1, 2)}&machine=${uid(3, 1)}&add=/work/new`);
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByRole("textbox", { name: "What is in docs" })).toBeInTheDocument(); // suggested, so ticked
    await user.type(within(dialog).getByRole("textbox", { name: "What is in docs" }), "Start here");
    await user.click(within(dialog).getByRole("checkbox", { name: /notes/ }));
    await user.click(within(dialog).getByRole("combobox", { name: "Reviewer" }));
    await user.click(await screen.findByRole("option", { name: /shop-reviewer/ }));
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(db.projects.at(-1)).toMatchObject({ workspace_id: uid(1, 2), root: "/work/new", name: "new", knowledge: [{ path: "docs", about: "Start here" }, { path: "notes", about: "" }], role_agents: { reviewer: "shop-reviewer" } });
  });
  it("keeps the projects of each workspace apart and shows what they share", async () => {
    renderApp("/projects");
    const shop = await screen.findByRole("region", { name: "Storefront" });
    expect(within(shop).getByText("Also uses the knowledge of Catalogue")).toBeInTheDocument();
    const data = screen.getByRole("region", { name: "Data platform" });
    expect(within(data).getByText("Ingest")).toBeInTheDocument();
    expect(await within(shop).findByText("1 waiting for you")).toBeInTheDocument();
    expect(within(data).queryByText(/Checkout|Catalogue/)).not.toBeInTheDocument();
  });
  it("says what is shared, with whom, and that contents are not sent", async () => {
    renderApp("/knowledge");
    const shop = await screen.findByRole("region", { name: "Storefront" });
    expect(within(shop).getByText("Shared by the whole workspace")).toBeInTheDocument();
    expect(within(shop).getByRole("article", { name: "Catalogue" })).toHaveTextContent("catalogue/README.md");
    await userEvent.click(within(shop).getByRole("button", { name: "How agents use this" }));
    expect(within(shop).getByText(/Not the content: the agent opens a document itself/)).toBeInTheDocument();
  });
  it("shows what a provider can do, without a key to enter", async () => {
    renderApp("/integrations");
    expect(await screen.findByText("No API key is needed.")).toBeInTheDocument();
    expect((await screen.findAllByText("Capabilities")).length).toBeGreaterThan(0);
  });
});
