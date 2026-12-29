import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterAll, beforeAll, beforeEach, describe, expect, it } from "vitest";
import type { Task } from "@/api/types";
import { makeDb, makeTask, uid } from "../fixtures";
import { makeHandlers } from "../handlers";
import { needsYou } from "@/features/inbox/kinds";
import { mockServer, renderApp } from "../render";

const { server } = mockServer();
let db: ReturnType<typeof makeDb>;
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
beforeEach(() => { db = makeDb(); server.resetHandlers(...makeHandlers(db)); });
afterAll(() => server.close());

const TAX = "Fix rounding of tax in the cart total";
const detail = () => screen.findByRole("article");

describe("inbox", () => {
  it("answers a permission request and goes on to the next item", async () => {
    const user = userEvent.setup();
    const { router } = renderApp(`/inbox?item=approval:${uid(10, 1)}`);
    await user.click(await within(await detail()).findByRole("button", { name: /^Approve/ }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Approve and run" }));
    await waitFor(() => expect(db.approvals.find((a) => a.id === uid(10, 1))?.status).toBe("APPROVED"));
    await waitFor(() => expect(router.state.location.search).toContain("item=question"));
    await waitFor(() => expect(screen.queryByRole("button", { name: new RegExp(TAX) })).not.toBeInTheDocument());
  });

  it("offers no answer where only the provider's own window can take one", async () => {
    renderApp("/inbox?item=question:1");
    const pane = await detail();
    expect(await within(pane).findByText(/runs in its own window/)).toBeInTheDocument();
    expect(within(pane).getByText("Which schema should I start with?")).toBeInTheDocument();
    expect(within(pane).queryByRole("textbox")).not.toBeInTheDocument();
  });

  it("puts an item aside by keyboard, and brings it back", async () => {
    const user = userEvent.setup();
    const { router } = renderApp("/inbox?item=blocked:4");
    await within(await detail()).findByText("The template helper is missing");
    await user.keyboard("e");
    await waitFor(() => expect(db.inbox.find((i) => i.key === "blocked:4")?.dismissed).toBe(true));
    expect(router.state.location.search).toContain("machine");
    await act(() => router.navigate("/inbox?group=aside"));
    await user.click(await screen.findByRole("button", { name: /Bring back/ }));
    await waitFor(() => expect(db.inbox.find((i) => i.key === "blocked:4")?.dismissed).toBe(false));
  });

  it("says that a reply starts a run, sends how it was meant to travel, and explains when that changed", async () => {
    const user = userEvent.setup();
    const sent: { mechanism?: string; text: string; id?: string }[] = [];
    server.use(http.post("*/api/v1/tasks/:id/messages", async ({ request }) => {
      sent.push((await request.json()) as (typeof sent)[number]);
      return HttpResponse.json({ error: { code: "channel_changed", message: "The agent changed its state meanwhile." } }, { status: 409 });
    }));
    renderApp("/inbox?item=review:10");
    const pane = await detail();
    // Without a layout, the handle between the panels lies over everything and takes the click that would set the focus.
    (await within(pane).findByRole("textbox")).focus();
    await user.keyboard("Also check the totals");
    await user.click(within(pane).getByRole("button", { name: "Start a new run" }));
    expect(await within(pane).findByRole("alert")).toHaveTextContent(/nothing was sent/);
    expect(sent[0]).toMatchObject({ mechanism: "resume", text: "Also check the totals" });
    expect(within(pane).getByRole("textbox")).toHaveValue("Also check the totals");
    server.resetHandlers(...makeHandlers(db));
    await user.click(within(pane).getByRole("button", { name: "Start a new run" }));
    await waitFor(() => expect(db.messages).toHaveLength(1));
    expect(db.messages[0]?.id).toBe(sent[0]?.id);
  });
});

describe("tasks", () => {
  it("keeps guesses out of the default list, and shows them where they were asked for", async () => {
    const user = userEvent.setup();
    const { router } = renderApp("/tasks");
    expect(await screen.findByRole("link", { name: "Release the checkout fix" })).toBeInTheDocument();
    const guess = db.tasks.find((t) => t.origin === "inferred" && t.status === "UNKNOWN");
    if (!guess) throw new Error("fixture");
    expect(screen.queryByRole("link", { name: guess.title })).not.toBeInTheDocument();
    const bar = screen.getByRole("group", { name: "Which tasks" });
    expect(within(bar).getAllByRole("button").map((b) => b.textContent?.replace(/\d+$/, ""))).toEqual(["Needs you", "Running", "Just done", "All"]);
    await user.click(screen.getByRole("button", { name: /^More/ }));
    await user.click(within(await screen.findByRole("region", { name: "Other lists" })).getByRole("button", { name: /^Guessed from sessions/ }));
    expect(await screen.findByRole("link", { name: guess.title })).toBeInTheDocument();
    expect(router.state.location.search).toBe("?workspace=all&show=inferred");
  });

  it("leaves running guesses out of the board and says so", async () => {
    renderApp("/tasks?view=board&show=focus");
    expect(await screen.findByText(/only guessed from sessions/)).toBeInTheDocument();
    const guess = db.tasks.find((t) => t.origin === "inferred" && t.status === "RUNNING");
    expect(screen.queryByRole("link", { name: guess?.title })).not.toBeInTheDocument();
  });

  it("confirms and archives what was selected", async () => {
    const user = userEvent.setup();
    renderApp("/tasks?show=inferred");
    const boxes = () => screen.findAllByRole("checkbox", { name: /^Select “/ });
    const all = (await boxes()).length;
    const guesses = db.tasks.filter((t) => t.origin === "inferred" && !t.confirmed);
    await user.click(screen.getByRole("checkbox", { name: `Select “${guesses[0]?.title}”` }));
    await user.click(within(screen.getByRole("toolbar")).getByRole("button", { name: /This is real work/ }));
    await waitFor(() => expect(guesses[0]?.confirmed).toBe(true));
    await waitFor(async () => expect(await boxes()).toHaveLength(all - 1));
    expect(screen.queryByRole("toolbar")).not.toBeInTheDocument();
    await user.click(screen.getByRole("checkbox", { name: `Select “${guesses[1]?.title}”` }));
    await user.click(within(screen.getByRole("toolbar")).getByRole("button", { name: /Archive/ }));
    await waitFor(() => expect(guesses[1]?.archived).toBe(true));
  });

  it("shows the stages of a task with a workflow, and links to each", async () => {
    const parent = makeTask({ id: uid(5, 80), title: "Add gift cards", status: "RUNNING", workflow: "Software factory" });
    const stage = (n: number, name: string, status: Task["status"]) => makeTask({ id: uid(5, 80 + n), title: name, status, parent_task_id: parent.id, stage: { index: n, total: 2, name, gate: n === 1, position: n } as unknown as Task["stage"] });
    db.tasks.push(parent, stage(1, "Plan", "WAITING_FOR_USER"), stage(2, "Build", "BLOCKED"));
    renderApp("/tasks?view=workflow");
    const list = await screen.findByRole("list", { name: "Stages" });
    expect(within(list).getByRole("link", { name: /Plan/ })).toHaveAttribute("href", expect.stringContaining(`stage=${uid(5, 81)}`));
    // A later stage is "blocked" only because it is not its turn. That is no problem to report.
    expect(within(list).getByRole("link", { name: /Build/ })).toHaveTextContent("Not its turn yet");
  });

  it("shows the selection and the details of every row only when asked", async () => {
    const user = userEvent.setup();
    renderApp("/tasks");
    await screen.findByRole("link", { name: "Release the checkout fix" });
    expect(screen.queryByRole("checkbox", { name: "Select all" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /^More/ }));
    await user.click(await screen.findByRole("button", { name: "Select several" }));
    await user.keyboard("{Escape}");
    expect(screen.getByRole("checkbox", { name: "Select all" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.queryByRole("checkbox", { name: "Select all" })).not.toBeInTheDocument();
  });

  it("gives a viewer nothing to select", async () => {
    db.role = "viewer";
    renderApp("/tasks");
    await screen.findByRole("link", { name: "Release the checkout fix" });
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
  });
});

describe("overview and shell", () => {
  it("lists every task once, and leads from what needs the person to its answer", async () => {
    const user = userEvent.setup();
    const { router } = renderApp("/overview");
    const needs = await screen.findByRole("region", { name: "Needs you" });
    expect(await within(needs).findByRole("link", { name: TAX })).toBeInTheDocument();
    // The first link of a row is the title of its task.
    const rows = within(screen.getByRole("main")).getAllByRole("listitem").map((x) => /\/tasks\/([0-9a-f-]{36})/.exec(within(x).queryAllByRole("link")[0]?.getAttribute("href") ?? "")?.[1]).filter(Boolean);
    expect(rows.length).toBeGreaterThan(4);
    expect(new Set(rows).size).toBe(rows.length);
    await user.click(within(needs).getAllByRole("link", { name: /^Answer/ })[0] as HTMLElement);
    expect(router.state.location.pathname).toBe("/inbox");
    expect(router.state.location.search).toContain("approval");
  });

  it("offers the next step when there is nothing at all", async () => {
    db.inbox = [];
    db.tasks = [];
    renderApp("/overview");
    // The sidebar has it; the empty page may offer it too.
    expect((await screen.findAllByRole("button", { name: "New task" })).length).toBeGreaterThan(0);
  });

  it("has the places under their headings, and a new task at the top", async () => {
    const user = userEvent.setup();
    const { router } = renderApp("/overview");
    const nav = await screen.findByRole("navigation", { name: "Main" });
    const group = (name: string) => within(within(nav).getByRole("group", { name })).getAllByRole("link").map((l) => l.getAttribute("href")?.split("?")[0]);
    expect(group("Work")).toEqual(["/overview", "/tasks", "/projects"]);
    expect(group("AI team")).toEqual(["/library", "/workflows", "/plugins", "/config"]);
    await waitFor(() => expect(within(nav).getByRole("link", { name: /Tasks/ })).toHaveTextContent(/\d+ running/));
    await user.click(within(nav).getByRole("link", { name: "Monitoring" }));
    expect(router.state.location.pathname).toBe("/agents");
    await user.click(await within(nav).findByRole("button", { name: "New task" }));
    expect(await screen.findByRole("dialog", { name: /New task/i })).toBeInTheDocument();
    await user.keyboard("{Escape}"); // the store would keep the dialog for the next test
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });

  it("gives a phone a bar at the bottom in place of the sidebar", async () => {
    const before = window.matchMedia;
    window.matchMedia = ((query: string) => ({ ...before(query), matches: query.includes("max-width: 767px") })) as typeof window.matchMedia;
    try {
      const user = userEvent.setup();
      const { router } = renderApp("/overview");
      const bar = await screen.findByRole("navigation", { name: "Main" });
      expect(screen.getAllByRole("navigation", { name: "Main" })).toHaveLength(1);
      expect(within(bar).getAllByRole("link").map((l) => l.getAttribute("href")?.split("?")[0])).toEqual(["/overview", "/tasks", "/library"]);
      expect(await within(bar).findByRole("button", { name: "New task" })).toBeInTheDocument();
      await user.click(within(bar).getByRole("button", { name: "Menu" }));
      await user.click(await screen.findByRole("menuitem", { name: "Workflows" }));
      expect(router.state.location.pathname).toBe("/workflows");
    } finally {
      window.matchMedia = before;
    }
  });

  it("shows on a running task what its main agent and its workers do", async () => {
    renderApp("/overview");
    const running = await screen.findByRole("region", { name: "Running" });
    const card = (await within(running).findByRole("link", { name: "Add a CSV export to the order list" })).closest("li") as HTMLElement;
    const team = await within(card).findByRole("list", { name: "Agents at work" });
    // The supervisor stands first, the workers below it, each with what it does now.
    const rows = within(team).getAllByRole("listitem");
    expect(rows).toHaveLength(3);
    for (const [n, words] of [["Supervisor", "Has given work to a sub-agent"], ["Build the export endpoint", "Is changing files"], ["Add the download button", "Is running a command"]].entries()) for (const w of words) expect(rows[n]).toHaveTextContent(w);
  });

  it("counts in the sidebar only what needs the person", async () => {
    renderApp("/overview");
    const nav = await screen.findByRole("navigation", { name: "Main" });
    const need = needsYou(db.inbox).length;
    expect(need).toBeLessThan(db.inbox.length);
    await waitFor(() => expect(within(nav).getByRole("link", { name: /Today/ })).toHaveTextContent(new RegExp(`${need} waiting for you`)));
  });

  it("opens the search with /, and a new task with n", async () => {
    const user = userEvent.setup();
    renderApp("/overview");
    await screen.findByRole("link", { name: TAX });
    await user.keyboard("/");
    expect(await screen.findByPlaceholderText(/Find a task/)).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByPlaceholderText(/Find a task/)).not.toBeInTheDocument());
    await user.keyboard("n");
    expect(await screen.findByRole("dialog", { name: /New task/i })).toBeInTheDocument();
    await user.keyboard("{Escape}");
  });
});

it("moves a repository to another workspace", async () => {
  const user = userEvent.setup();
  renderApp("/repositories");
  const r = db.repositories.find((x) => x.name === "storefront-api");
  await user.click(await screen.findByRole("combobox", { name: "Workspace of storefront-api" }));
  await user.click(await screen.findByRole("option", { name: "Data platform" }));
  await waitFor(() => expect(r?.workspace_id).toBe(uid(1, 2)));
});
