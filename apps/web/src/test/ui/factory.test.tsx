import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import type { Execution } from "@/api/types";
import { makeSession, makeTask, uid } from "../fixtures";
import { mockServer, renderApp } from "../render";

const { db, server } = mockServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => server.resetHandlers());
afterAll(() => server.close());

/** A task with one finished conversation that can go on. */
function talked(n: number, p: { can_resume?: boolean; managed?: boolean; status?: "ENDED" | "IDLE" } = {}) {
  const t = makeTask({ id: uid(5, n), title: `Talk ${n}`, status: "WAITING_FOR_USER" });
  db.tasks.push(t);
  db.sessions.push(makeSession({ id: uid(4, n), status: "ENDED", managed: true, can_resume: true, task_ids: [t.id], ...p }));
  return t;
}

describe("writing on", () => {
  it("sends with Enter, in the same conversation, with the chosen model", async () => {
    const user = userEvent.setup();
    const t = talked(700);
    let body: unknown;
    server.events.on("request:start", ({ request }) => { if (request.url.endsWith("/messages")) void request.clone().json().then((b) => { body = b; }); });
    renderApp(`/tasks/${t.id}`);
    const box = await screen.findByRole("textbox", { name: "Message to the agent" });
    await user.click(await screen.findByRole("combobox", { name: "Model" }));
    await user.click(await screen.findByRole("option", { name: /Haiku/ }));
    await user.type(box, "first line{Shift>}{Enter}{/Shift}second");
    fireEvent.keyDown(box, { key: "Enter", isComposing: true }); // an input method finishes a word
    expect(box).toHaveValue("first line\nsecond");
    await user.type(box, "{Enter}");
    await waitFor(() => expect(box).toHaveValue(""));
    expect(body).toEqual({ id: expect.any(String), session_id: uid(4, 700), text: "first line\nsecond", model: "haiku", mechanism: "resume" });
  });
  it("reaches the agent while it works, from below any view of the task", async () => {
    const user = userEvent.setup();
    const t = db.tasks.find((x) => x.active_execution_id && db.sessions.some((s) => s.task_ids.includes(x.id)));
    renderApp(`/tasks/${t?.id}?tab=steps`);
    await user.type(await screen.findByRole("textbox", { name: "Message to the agent" }), "also this");
    expect(await screen.findByText("Goes to the running agent")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Stop and send" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Send" }));
    const talk = within(await screen.findByRole("list", { name: "Conversation" }));
    expect(await talk.findByText("also this")).toBeInTheDocument();
    expect(db.messages.at(-1)).toMatchObject({ text: "also this", mechanism: "direct", status: "ACKNOWLEDGED" });
  });
  it("says why nothing can be sent", async () => {
    const t = talked(701, { can_resume: false, managed: false, status: "IDLE" });
    renderApp(`/tasks/${t.id}`);
    expect(await screen.findByText(/open outside Mission Control/)).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Message to the agent" })).toBeDisabled();
  });
});

describe("plan and assignments", () => {
  it("shows what each sub-agent was asked and what it reported, and then only its steps", async () => {
    const user = userEvent.setup();
    const session = uid(4, 1);
    const sub = db.agents.find((a) => a.session_id === session && !a.is_main && db.toolCalls.some((c) => c.agent_id === a.id));
    if (!sub) throw new Error("the fixtures have no sub-agent with steps");
    Object.assign(sub, { description: "# Goal\n\nFind the **rounding** error", result: "It is in total.ts", status: "COMPLETED" });
    renderApp(`/sessions/${session}?tab=assignments`);
    expect(await screen.findByRole("heading", { name: "Goal" })).toBeInTheDocument();
    expect(screen.getByText("It is in total.ts")).toBeInTheDocument();
    const card = screen.getByRole("heading", { name: "Goal" }).closest("section");
    await user.click(within(card as HTMLElement).getByRole("button", { name: "See its steps" }));
    expect(await screen.findByRole("button", { name: /Show all$/ })).toBeInTheDocument();
  });
});

describe("workflow", () => {
  it("creates a task with stages and lets a person approve or send back", async () => {
    const user = userEvent.setup();
    let body: { workflow_id?: string; stage_models?: Record<string, string> } = {};
    server.events.on("request:start", ({ request }) => { if (request.method === "POST" && request.url.endsWith("/tasks")) void request.clone().json().then((b) => { body = b as typeof body; }); });
    renderApp("/tasks");
    await user.click((await screen.findAllByRole("button", { name: /New task/ }))[0] as HTMLElement);
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByRole("textbox", { name: /Title/ }), "Build a page");
    await user.click(within(dialog).getByRole("radio", { name: "Software factory" }));
    expect(within(within(dialog).getByRole("list", { name: "Stages" })).getAllByRole("listitem")).toHaveLength(3);
    await user.click(within(dialog).getByRole("combobox", { name: "Model for Build" }));
    await user.click(await screen.findByRole("option", { name: /Haiku/ }));
    await user.click(within(dialog).getByRole("button", { name: "Create and run" }));
    const strip = await screen.findByRole("list", { name: "Stages" });
    expect(within(strip).getAllByRole("button")).toHaveLength(3);
    expect(body).toMatchObject({ workflow_id: db.factory.workflows[0]?.id, stage_models: { build: "haiku" } });

    const parent = db.tasks.find((t) => t.title === "Build a page");
    const stages = db.tasks.filter((t) => t.parent_task_id === parent?.id);
    const [plan, build, review] = stages;
    if (!plan || !build || !review) throw new Error("no stages");
    for (const s of [plan, build]) Object.assign(s, { status: "COMPLETED" });
    Object.assign(review, { status: "WAITING_FOR_USER", allowed_transitions: ["COMPLETED"] });
    db.detail[review.id] = { ...db.detail[review.id], result: "A bug\n\nVERDICT: CHANGES" };
    renderApp(`/tasks/${parent?.id}`);
    expect(await screen.findByText(/VERDICT: CHANGES/)).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Approve the result" }).length).toBeGreaterThan(0);
    await user.click(screen.getByRole("button", { name: "Send back" }));
    const back = await screen.findByRole("dialog");
    expect(within(back).getByRole("combobox", { name: "To stage" })).toHaveTextContent("2. Build");
    await user.click(within(back).getByRole("button", { name: "Send back" }));
    await waitFor(() => expect(build.status).toBe("QUEUED"));
  });
});

describe("the project of a task", () => {
  it("runs a task in the folder of its project, and warns about a folder of another workspace", async () => {
    const user = userEvent.setup();
    renderApp("/tasks");
    await user.click((await screen.findAllByRole("button", { name: /New task/ }))[0] as HTMLElement);
    const dialog = await screen.findByRole("dialog");
    const pick = async (field: string, option: RegExp) => { await user.click(within(dialog).getByRole("combobox", { name: field })); await user.click(await screen.findByRole("option", { name: option })); };
    await pick("Workspace", /Storefront/);
    await pick("Project", /Catalogue/);
    await user.click(within(dialog).getByRole("button", { name: "More options" }));
    const directory = within(dialog).getByLabelText(/^Directory/);
    await waitFor(() => expect(directory).toHaveValue("/work/storefront-web"));
    expect(within(dialog).getByText(/Knowledge of Catalogue: catalogue\/README.md/)).toHaveTextContent("Shared in the workspace: Checkout.");
    await user.type(within(dialog).getByRole("textbox", { name: /Title/ }), "Sort the prices");
    await user.click(within(dialog).getByRole("button", { name: "Create, run later" }));
    await waitFor(() => expect(db.tasks[0]).toMatchObject({ title: "Sort the prices", workspace_id: uid(1, 1), project_id: uid(12, 2) }));

    await user.click((await screen.findAllByRole("button", { name: /New task/ }))[0] as HTMLElement);
    const again = await screen.findByRole("dialog");
    await user.click(within(again).getByRole("button", { name: "More options" }));
    await user.click(within(again).getByRole("combobox", { name: "Workspace" }));
    await user.click(await screen.findByRole("option", { name: /Data platform/ }));
    await user.clear(within(again).getByLabelText(/^Directory/));
    await user.type(within(again).getByLabelText(/^Directory/), "/work/storefront-web");
    expect(await within(again).findByRole("alert")).toHaveTextContent("belongs to the project");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });
});

describe("a run that did not reach its end", () => {
  const run = (n: number, p: Partial<Execution>): Execution => {
    const [base] = db.executions;
    if (!base) throw new Error("no sample run");
    const x = { ...base, id: uid(7, n), task_id: uid(5, n), attempt: 1, machine_id: uid(3, 1), provider: "claude-code", session_id: uid(4, n), resume: false, can_cancel: false, cancel_requested_at: null, error: null, ...p };
    db.executions.push(x);
    return x;
  };
  it("goes on in the same conversation with one click", async () => {
    const user = userEvent.setup();
    const t = talked(710);
    t.status = "INTERRUPTED"; t.allowed_transitions = ["QUEUED", "COMPLETED"]; t.attempt_count = 1;
    run(710, { status: "INTERRUPTED", status_reason: "The collector was shut down during the run" });
    let body: { session_id?: string; text?: string } = {};
    server.events.on("request:start", ({ request }) => { if (request.url.endsWith("/messages")) void request.clone().json().then((b) => { body = b as typeof body; }); });
    renderApp(`/tasks/${t.id}`);
    expect(await screen.findByText("Attempt 1 was interrupted.")).toHaveTextContent("Stopped halfway, because the machine or Mission Control was turned off");
    expect(screen.getByRole("button", { name: /Start over|Set up and run/ })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Run again" })).not.toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: "Continue" })).toHaveAttribute("aria-disabled", "false"));
    await user.click(screen.getByRole("button", { name: "Continue" }));
    await waitFor(() => expect(body.session_id).toBe(uid(4, 710)));
    expect(body.text).toMatch(/^Continue from where you stopped/);
  });
  it("does not offer it after a person settled the task", async () => {
    const t = talked(711);
    t.status = "COMPLETED";
    run(711, { status: "FAILED" });
    renderApp(`/tasks/${t.id}`);
    await screen.findByRole("textbox", { name: "Message to the agent" });
    expect(screen.queryByRole("button", { name: "Continue" })).not.toBeInTheDocument();
  });
  it("says why a queued attempt does not start", async () => {
    const t = talked(712);
    const target = db.targets.find((x) => !x.available);
    if (!target) throw new Error("no sample target");
    const x = run(712, { status: "QUEUED", can_cancel: true, session_id: null, machine_id: target.machine_id, provider: target.provider });
    t.status = "QUEUED"; t.active_execution_id = x.id;
    renderApp(`/tasks/${t.id}`);
    expect(await screen.findByText(/Attempt 1 waits\./)).toHaveTextContent(/type amc in a terminal/);
  });
});
