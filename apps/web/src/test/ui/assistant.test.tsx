import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import { Ask, Used } from "@/features/assistant/answers";
import { useAssistant } from "@/features/assistant/store";
import { useDrafts } from "@/features/chat/drafts";
import { useUi } from "@/stores/ui";
import { makeApproval, uid } from "../fixtures";
import { mockServer, renderApp, renderUi } from "../render";

const { db, server } = mockServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => { server.resetHandlers(); useUi.setState({ assistant: { open: false } }); useAssistant.setState({ mode: "floating", focus: undefined }); useDrafts.setState(useDrafts.getInitialState()); });
afterAll(() => server.close());

const open = async (path = "/tasks") => {
  const user = userEvent.setup();
  const app = renderApp(path);
  await user.click(await screen.findByRole("button", { name: "Assistant" }));
  return { user, app, panel: within(await screen.findByRole("complementary", { name: "Assistant" })) };
};

describe("the assistant", () => {
  it("answers a question, with links into the app only", async () => {
    let body: { text?: string; scope?: object } = {};
    server.events.on("request:start", ({ request }) => { if (request.method === "POST" && request.url.endsWith("/conversations")) void request.clone().json().then((b) => { body = b as typeof body; }); });
    const { user, app, panel } = await open(`/tasks/${uid(5, 1)}`);
    await user.click(await panel.findByRole("button", { name: "How far is this task?" }));
    const link = await panel.findByRole("link", { name: "Fix rounding of tax" });
    expect(body.text).toBe("How far is this task?"); // what "this" means is said apart from the words
    expect(body.scope).toMatchObject({ task_id: uid(5, 1), workspace_id: uid(1, 1), page: `/tasks/${uid(5, 1)}` });
    const talk = within(panel.getByRole("list", { name: "Conversation" }));
    expect(talk.getAllByText("How far is this task?")).toHaveLength(1);
    expect(talk.getByText("Look at what runs now")).toBeInTheDocument();
    expect(panel.queryByRole("link", { name: "a page" })).not.toBeInTheDocument();
    await user.click(link);
    expect(app.router.state.location.pathname).toBe(`/tasks/${uid(5, 1)}`);

    await user.type(panel.getByRole("textbox", { name: "Message to the assistant" }), "And the others?{Enter}");
    expect(await talk.findByText("And the others?")).toBeInTheDocument();
    expect(await talk.findByText("Waiting for your machine")).toBeInTheDocument();
    await user.click(panel.getByRole("button", { name: "New conversation" }));
    expect(await panel.findByText(/Before each change it asks you/)).toBeInTheDocument();
  });
  it("shows a change in full and waits for a yes", async () => {
    const { user, panel } = await open();
    await user.type(await panel.findByRole("textbox", { name: "Message to the assistant" }), "Create a task that checks the links{Enter}");
    const card = within(await panel.findByRole("article", { name: "Create a task" }));
    for (const x of ["Check the links", "Open each document and check its links.", "/work/storefront-web", "At once"]) expect(card.getByText(x)).toBeInTheDocument();
    await user.click(card.getByRole("button", { name: "Approve" }));
    await waitFor(() => expect(db.approvals.at(-1)?.status).toBe("APPROVED"));
    await waitFor(() => expect(panel.queryByRole("article")).not.toBeInTheDocument());
  });
  it("is a button in the top bar that opens a window, which can grow and closes with Esc", async () => {
    const { user, panel } = await open();
    expect(screen.getByRole("button", { name: "Assistant" })).toHaveAttribute("aria-expanded", "true");
    await user.click(panel.getByRole("button", { name: "Make the chat bigger" }));
    expect(useUi.getState().assistant.big).toBe(true);
    await user.click(panel.getByRole("button", { name: "Make the chat smaller" }));
    await user.type(panel.getByRole("textbox", { name: "Message to the assistant" }), "x{Escape}");
    expect(screen.queryByRole("complementary", { name: "Assistant" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Assistant" })).toHaveFocus();
  });
  it("changes its size by dragging its corner, and keeps it", async () => {
    const { user, panel } = await open();
    const size = () => useUi.getState().assistant.size;
    const corner = panel.getByRole("button", { name: "Change the size of the chat" });
    fireEvent.pointerDown(corner, { button: 0, clientX: 600, clientY: 400 });
    fireEvent.pointerMove(corner, { clientX: 100, clientY: 0 });
    expect(size()).toBeUndefined(); // kept when the button is released
    fireEvent.pointerUp(corner);
    expect(size()).toEqual({ w: 500, h: 400 }); // the test page draws nothing, so the window starts at 0
    fireEvent.pointerMove(corner, { clientX: 0, clientY: 0 });
    expect(size()).toEqual({ w: 500, h: 400 });
    corner.focus();
    await user.keyboard("{ArrowRight}");
    expect(size()).toEqual({ w: 320, h: 360 });
    await user.dblClick(corner);
    expect(size()).toBeUndefined();
  });
  it("shows on the button that a change waits", async () => {
    const { user, panel } = await open();
    await user.type(await panel.findByRole("textbox", { name: "Message to the assistant" }), "Create a task that checks the links{Enter}");
    await panel.findByRole("article", { name: "Create a task" });
    await user.click(panel.getByRole("button", { name: "Close the assistant" }));
    expect(await screen.findByRole("button", { name: "Assistant, 1 waiting for you" })).toBeInTheDocument();
  });
  it("stands beside the page when that is chosen, and can be a page of its own", async () => {
    const { user, app, panel } = await open();
    const place = async (name: string) => { await user.click(await screen.findByRole("button", { name: "Where the chat is shown" })); await user.click(await screen.findByRole("menuitem", { name })); };
    expect(panel.getByRole("button", { name: "Change the size of the chat" })).toBeInTheDocument();
    await place("Beside the page");
    expect(useAssistant.getState().mode).toBe("docked");
    expect(await screen.findByRole("separator", { name: "Change the width of the chat" })).toBeInTheDocument();
    await place("Full page");
    await waitFor(() => expect(app.router.state.location.pathname).toBe("/assistant"));
    expect(await screen.findByRole("navigation", { name: "Earlier conversations" })).toBeInTheDocument();
    expect(screen.queryByRole("complementary", { name: "Assistant" })).not.toBeInTheDocument(); // not twice
  });
  it("sends no scope that the person has taken away", async () => {
    let body: { scope?: object } = {};
    server.events.on("request:start", ({ request }) => { if (request.method === "POST" && request.url.endsWith("/conversations")) void request.clone().json().then((b) => { body = b as typeof body; }); });
    const { user, panel } = await open(`/tasks/${uid(5, 1)}`);
    await user.click(await panel.findByRole("button", { name: /^Remove “.*” from the message$/ }));
    await user.type(panel.getByRole("textbox", { name: "Message to the assistant" }), "What runs?{Enter}");
    await panel.findByRole("link", { name: "Fix rounding of tax" });
    expect(body.scope ?? {}).not.toHaveProperty("task_id");
  });
  it("says what is missing when no machine can answer", async () => {
    const before = db.targets.map((t) => t.available);
    for (const t of db.targets) t.available = false;
    const { panel } = await open();
    expect(await panel.findByRole("note")).toHaveTextContent(/Type amc in a terminal/);
    expect(panel.getByRole("textbox", { name: "Message to the assistant" })).toBeDisabled();
    db.targets.forEach((t, i) => { t.available = before[i] ?? false; });
  });
  it("says so when the tools that can run are unable to be the assistant", async () => {
    const before = db.targets.map((t) => t.assistant);
    for (const t of db.targets) t.assistant = false;
    const { panel } = await open();
    expect(await panel.findByRole("note")).toHaveTextContent(/No connected AI tool can run the assistant/);
    db.targets.forEach((t, i) => { t.assistant = before[i] ?? false; });
  });
});

it("says in words what the assistant does with the knowledge", async () => {
  const project = db.projects[0];
  if (!project) throw new Error("no project in the fixtures");
  const input = { project_id: project.id, name: "deploy.md", text: "# Deploy", about: "How we ship", replace: true };
  renderUi(<><Ask a={makeApproval({ id: uid(10, 91), tool_name: "mcp__mission-control__add_knowledge", input })} />
    <ul>{["list_knowledge", "read_knowledge"].map((name) => <Used key={name} c={{ name, status: "SUCCEEDED", error: null } as unknown as Parameters<typeof Used>[0]["c"]} />)}</ul></>);
  const card = within(screen.getByRole("article", { name: "Add a document to the knowledge" }));
  await card.findByText("# Deploy");
  for (const x of ["# Deploy", "How we ship", "deploy.md", "Yes", "Text of the document"]) expect(card.getByText(x)).toBeInTheDocument();
  expect(await card.findByText(project.name)).toBeInTheDocument();
  expect(screen.getByText("Look at the knowledge")).toBeInTheDocument();
  expect(screen.getByText("Read a document of the knowledge")).toBeInTheDocument();
});
