import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it } from "vitest";
import { useAssistant } from "@/features/assistant/store";
import { useDrafts } from "@/features/chat/drafts";
import { useUi } from "@/stores/ui";
import { makeMessage, makeSession, makeTask, uid } from "../fixtures";
import { mockServer, renderApp } from "../render";

const { db, server } = mockServer();
const TASK = `/tasks/${uid(5, 1)}`;
type Body = Record<string, unknown>;
let sent: { method: string; path: string; body: Body }[] = [];
beforeAll(() => {
  server.listen({ onUnhandledRequest: "error" });
  server.events.on("request:start", ({ request }) => {
    const { method, url } = request;
    if (method === "GET" || !request.headers.get("content-type")?.includes("json")) return;
    void request.clone().json().then((body) => { sent.push({ method, path: new URL(url).pathname, body: body as Body }); }, () => undefined);
  });
});
beforeEach(() => { sent = []; });
afterEach(() => { server.resetHandlers(); useUi.setState({ assistant: { open: false } }); useAssistant.setState({ mode: "floating", focus: undefined }); useDrafts.setState(useDrafts.getInitialState()); });
afterAll(() => server.close());

const bodies = (end: string) => sent.filter((x) => x.path.endsWith(end)).map((x) => x.body);
const box = () => screen.findByRole("textbox", { name: "Message to the agent" });
const chat = async () => within(await screen.findByRole("list", { name: "Conversation" }));
const picture = (name = "shot.png") => new File(["picture"], name, { type: "image/png" });
const attached = async () => within(await screen.findByRole("list", { name: "Attached files" }));
const drag = (files: File[]) => ({ dataTransfer: { types: ["Files"], files, dropEffect: "none" } });

/** A task whose conversation has ended and can go on. */
function ended(n: number) {
  const t = makeTask({ id: uid(5, n), title: `Talk ${n}`, status: "WAITING_FOR_USER", workspace_id: uid(1, 1) });
  db.tasks.push(t);
  db.sessions.push(makeSession({ id: uid(4, n), status: "ENDED", managed: true, can_resume: true, task_ids: [t.id] }));
  return t;
}

describe("stop and send", () => {
  it("waits for the end of the run, then starts a new one with the message", async () => {
    const user = userEvent.setup();
    const channel = db.channel({ task_id: uid(5, 1) });
    let over = false;
    server.use(http.get("*/api/v1/channel", () => HttpResponse.json(over ? { ...channel, mechanism: "resume", starts_run: true, execution_id: null } : channel)),
      http.post("*/api/v1/tasks/:id/messages", () => HttpResponse.json({ id: uid(23, 900), status: "DELIVERED" }, { status: 202 })));
    renderApp(TASK);
    await user.type(await box(), "Do it differently");
    await user.click(screen.getByRole("button", { name: "Stop and send" }));
    expect(await screen.findByText(/Your message goes out when it has ended/)).toBeInTheDocument();
    expect(bodies("/messages")).toHaveLength(0);
    over = true;
    await waitFor(() => expect(bodies("/messages")).toMatchObject([{ text: "Do it differently", mechanism: "resume" }]), { timeout: 12_000 }); // the page asks every few seconds
  }, 20_000);
});

describe("files of a message", () => {
  it("takes files by button, paste and drop, and sends them with the words", async () => {
    const user = userEvent.setup({ applyAccept: false });
    renderApp(TASK);
    const input = await box();
    await user.upload(screen.getByTestId("file-input"), picture("button.png"));
    fireEvent.paste(input, { clipboardData: { files: [picture("paste.png")], getData: () => "" } });
    fireEvent.drop(input, drag([picture("drop.png")]));
    const list = await attached();
    for (const name of ["button.png", "paste.png", "drop.png"]) expect(await list.findByRole("button", { name: `Preview ${name}` })).toBeInTheDocument();
    await user.type(input, "Look at these{Enter}");
    await waitFor(() => expect(input).toHaveValue(""));
    expect(screen.queryByRole("list", { name: "Attached files" })).not.toBeInTheDocument();
    const [body] = bodies("/messages");
    expect(body).toMatchObject({ text: "Look at these", mechanism: "direct", session_id: uid(4, 1) });
    expect(body?.attachment_ids).toHaveLength(3);
    expect(body?.id).toMatch(/^[0-9a-f-]{36}$/);
    expect(body).not.toHaveProperty("model"); // a running agent keeps its model

    // The message stands once in the thread, although the session has recorded it too, with its files and its state.
    const talk = await chat();
    await waitFor(() => expect(talk.getAllByText("Look at these")).toHaveLength(1));
    const mine = within(talk.getByText("Look at these").closest("li") as HTMLElement);
    expect(mine.getByRole("button", { name: "Preview drop.png" })).toBeInTheDocument();
    expect(mine.getByText(/Received by the agent/)).toBeInTheDocument();
  });
  it("does not send while a file has failed, until it is removed", async () => {
    const user = userEvent.setup({ applyAccept: false });
    renderApp(TASK);
    const input = await box();
    await user.upload(screen.getByTestId("file-input"), new File(["x"], "all.zip"));
    expect(await (await attached()).findByText(/Archives are not accepted/)).toBeInTheDocument();
    await user.type(input, "With the archive{Enter}");
    expect(input).toHaveValue("With the archive");
    expect(screen.getByRole("button", { name: "Send" })).toHaveAttribute("aria-disabled", "true");
    expect(bodies("/messages")).toHaveLength(0);
    await user.click(screen.getByRole("button", { name: "Remove all.zip" }));
    await user.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(bodies("/messages")).toHaveLength(1));
    expect(bodies("/messages")[0]).not.toHaveProperty("attachment_ids");
  });
});

describe("how a message travels", () => {
  it("keeps the words and the file when the way has changed meanwhile, and says so", async () => {
    const user = userEvent.setup({ applyAccept: false });
    renderApp(TASK);
    const input = await box();
    await screen.findByText("Goes to the running agent");
    await user.upload(screen.getByTestId("file-input"), picture());
    await (await attached()).findByRole("button", { name: "Preview shot.png" });
    let asked = 0;
    server.events.on("request:start", ({ request }) => { if (new URL(request.url).pathname.endsWith("/channel")) asked++; });
    server.use(http.post("*/tasks/:id/messages", () => HttpResponse.json({ error: { code: "channel_changed", message: "The run has ended. Send again to start a new one." } }, { status: 409 }), { once: true }));
    await user.type(input, "Still there?{Enter}");
    expect(await screen.findByText("The run has ended. Send again to start a new one.")).toHaveAttribute("role", "alert");
    expect(input).toHaveValue("Still there?");
    expect(screen.getByRole("button", { name: "Preview shot.png" })).toBeInTheDocument();
    await waitFor(() => expect(asked).toBeGreaterThan(0));
    await user.type(input, "{Enter}");
    await waitFor(() => expect(input).toHaveValue(""));
    const [first, second] = bodies("/messages");
    expect(second?.id).toBe(first?.id); // the same message, so it can arrive only once
  });
  it("writes to a sub-agent through the main agent", async () => {
    const user = userEvent.setup();
    const sub = db.agents.find((a) => a.id === uid(6, 3));
    if (!sub?.name) throw new Error("no sample sub-agent");
    renderApp(TASK);
    const input = await box();
    await user.click(await screen.findByRole("combobox", { name: "Write to" }));
    await user.click(await screen.findByRole("option", { name: new RegExp(sub.name) }));
    expect(await screen.findByText(/^Goes through the supervisor/)).toBeInTheDocument();
    await user.type(input, "Use the table test{Enter}");
    await waitFor(() => expect(bodies("/messages")).toHaveLength(1));
    expect(bodies("/messages")[0]).toMatchObject({ agent_id: uid(6, 3), mechanism: "parent_agent", text: "Use the table test" });
  });
  it("says that a message starts a new run, and offers a model only then", async () => {
    const user = userEvent.setup();
    const t = ended(800);
    renderApp(`/tasks/${t.id}`);
    const input = await box();
    expect(await screen.findByRole("button", { name: "Start a new run" })).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByText("Starts a new run")).toBeInTheDocument();
    expect(await screen.findByRole("combobox", { name: "Model" })).toBeInTheDocument();
    await user.type(input, "Now the footer");
    await user.click(screen.getByRole("button", { name: "Start a new run" }));
    await waitFor(() => expect(bodies("/messages")[0]).toMatchObject({ mechanism: "resume", session_id: uid(4, 800) }));
    // The run has begun: the next message is for the running agent.
    expect(await screen.findByText("Goes to the running agent")).toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Model" })).not.toBeInTheDocument();
  });
  it("takes a waiting message back, and lets a failed one be changed", async () => {
    const user = userEvent.setup();
    const t = ended(801);
    db.messages.push({ ...makeMessage({ id: uid(23, 801), text: "Not yet", session_id: uid(4, 801), status: "QUEUED", mechanism: null }), task_id: t.id }, { ...makeMessage({ id: uid(23, 802), text: "Once more", session_id: uid(4, 801), status: "FAILED", error: "The machine was off" }), task_id: t.id });
    renderApp(`/tasks/${t.id}`);
    const talk = await chat();
    expect(await talk.findByText("The machine was off")).toBeInTheDocument();
    await user.click(within(talk.getByText("Not yet").closest("li") as HTMLElement).getByRole("button", { name: "Take back" }));
    await waitFor(() => expect(talk.queryByText("Not yet")).not.toBeInTheDocument());
    await user.click(talk.getByRole("button", { name: "Edit and send again" }));
    expect(await box()).toHaveValue("Once more");
  });
  it("keeps what was typed when the page is left", async () => {
    const user = userEvent.setup();
    const { unmount } = renderApp(TASK);
    await user.type(await box(), "half a thought");
    unmount();
    renderApp(TASK);
    expect(await box()).toHaveValue("half a thought");
  });
});

describe("a task from a conversation", () => {
  it("starts with the words, the files, the project and the conversation, and keeps them editable", async () => {
    const user = userEvent.setup({ applyAccept: false });
    renderApp(TASK);
    await user.click(await screen.findByRole("button", { name: "Assistant" }));
    const panel = within(await screen.findByRole("complementary", { name: "Assistant" }));
    await user.upload(panel.getByTestId("file-input"), picture("receipt-new.png"));
    await panel.findByRole("button", { name: "Preview receipt-new.png" });
    await user.type(panel.getByRole("textbox", { name: "Message to the assistant" }), "Round the receipt too{Shift>}{Enter}{/Shift}It shows one cent more.{Enter}");
    await panel.findByRole("link", { name: "Fix rounding of tax" });
    expect(bodies("/conversations")[0]).toMatchObject({ text: "Round the receipt too\nIt shows one cent more.", scope: { workspace_id: uid(1, 1), project_id: uid(12, 1), task_id: uid(5, 1) } });
    const conversation = db.tasks.find((t) => t.tags.includes("assistant"));
    const file = db.attachments.find((a) => a.name === "receipt-new.png");
    if (!conversation || !file) throw new Error("the mock did not store the conversation or the file");
    if (!file.task_ids.includes(conversation.id)) file.task_ids.push(conversation.id); // as the server does; the mock leaves it out
    await user.type(panel.getByRole("textbox", { name: "Message to the assistant" }), "Thanks{Enter}");
    await (await within(panel.getByRole("list", { name: "Conversation" }))).findByText("Thanks");

    await user.click(await panel.findByRole("button", { name: "Make a task from this" }));
    const dialog = within(await screen.findByRole("dialog", { name: "New task" }));
    const title = dialog.getByRole("textbox", { name: /Title/ });
    expect(title).toHaveValue("Round the receipt too");
    expect((dialog.getByRole("textbox", { name: "What should be done" }) as HTMLTextAreaElement).value).toContain("It shows one cent more.");
    expect(dialog.getByRole("combobox", { name: "Project" })).toHaveTextContent("Checkout");
    expect(dialog.getByRole("button", { name: "Preview receipt-new.png" })).toBeInTheDocument();
    await user.clear(title);
    await user.type(title, "Round the receipt");
    await user.click(dialog.getByRole("button", { name: "Create, run later" }));
    await waitFor(() => expect(bodies("/tasks")).toHaveLength(1));
    expect(bodies("/tasks")[0]).toMatchObject({ title: "Round the receipt", workspace_id: uid(1, 1), project_id: uid(12, 1), conversation_id: conversation.id, attachment_ids: [file.id] });
  });
  it("gives a run only the knowledge that is chosen, and says beforehand what will happen", async () => {
    const user = userEvent.setup();
    renderApp("/tasks");
    await user.click((await screen.findAllByRole("button", { name: /New task/ }))[0] as HTMLElement);
    const dialog = within(await screen.findByRole("dialog"));
    const pick = async (field: string, option: RegExp) => { await user.click(dialog.getByRole("combobox", { name: field })); await user.click(await screen.findByRole("option", { name: option })); };
    await pick("Workspace", /Storefront/);
    await pick("Project", /Checkout/);
    await user.type(dialog.getByRole("textbox", { name: /Title/ }), "Tidy up");
    await user.click(dialog.getByRole("button", { name: "More options" }));
    await user.click(dialog.getByRole("radio", { name: "Choose projects" }));
    const only = dialog.getByRole("checkbox", { name: /Catalogue/ });
    if (!(only as HTMLInputElement).checked && only.getAttribute("aria-checked") !== "true") await user.click(only);
    const own = dialog.getByRole("checkbox", { name: /Checkout/ });
    if ((own as HTMLInputElement).checked || own.getAttribute("aria-checked") === "true") await user.click(own);
    const summary = within(dialog.getByRole("region", { name: "What will happen" }));
    expect(summary.getByText("/work/storefront-web")).toBeInTheDocument();
    await user.click(dialog.getByRole("button", { name: "Create, run later" }));
    await waitFor(() => expect(bodies("/tasks")[0]).toMatchObject({ exec_config: { knowledge_projects: [uid(12, 2)] } }));
  });
});

describe("changing the request of a running task", () => {
  it("tells the running agent only when asked to, and shows the earlier versions", async () => {
    const user = userEvent.setup();
    renderApp(TASK);
    const edit = async () => {
      await user.click(await screen.findByRole("button", { name: "More actions" }));
      await user.click(await screen.findByRole("menuitem", { name: /Edit/ }));
      return within(await screen.findByRole("dialog"));
    };
    let dialog = await edit();
    await user.click(dialog.getByRole("button", { name: /Earlier versions of the request \(1\)/ }));
    await user.click(await dialog.findByRole("button", { name: /replaced by admin/ }));
    expect(dialog.getByText("Fix tax rounding")).toBeInTheDocument();
    expect(await dialog.findByRole("switch", { name: /Tell the running agent/ })).not.toBeChecked();
    await user.type(dialog.getByRole("textbox", { name: /Title/ }), " and receipt");
    await user.click(dialog.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(sent.find((x) => x.method === "PATCH")?.body).not.toHaveProperty("tell_agent");

    dialog = await edit();
    await user.type(dialog.getByRole("textbox", { name: "Description" }), " Also the receipt.");
    await user.click(await dialog.findByRole("switch", { name: /Tell the running agent/ }));
    await user.click(dialog.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent.filter((x) => x.method === "PATCH").at(-1)?.body).toMatchObject({ tell_agent: true }));
    expect(sent.some((x) => x.path.endsWith("/cancel"))).toBe(false); // the run goes on
  });
});

describe("the files page", () => {
  it("uploads, finds and deletes files, and marks those that nobody uses", async () => {
    const user = userEvent.setup({ applyAccept: false });
    renderApp("/files");
    const list = within((await screen.findByRole("list", { name: "Files" })).parentElement as HTMLElement); // the list itself goes when nothing fits
    expect(list.getByRole("button", { name: "Preview receipt.png" })).toBeInTheDocument();
    await user.upload(screen.getByTestId("upload-input"), new File(["notes"], "notes.md"));
    expect(await list.findByRole("link", { name: "Download notes.md" })).toBeInTheDocument();
    await user.click(screen.getByRole("radio", { name: "Not used" }));
    await waitFor(() => expect(list.queryByRole("button", { name: "Preview receipt.png" })).not.toBeInTheDocument());
    const row = list.getByRole("link", { name: "Download notes.md" }).closest("li") as HTMLElement; // every row has the same button
    await user.click(within(row).getByRole("button", { name: "Delete the file" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Delete the file" }));
    await waitFor(() => expect(db.attachments.some((a) => a.name === "notes.md")).toBe(false));
  });
});
