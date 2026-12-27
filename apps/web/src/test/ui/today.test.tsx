import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, beforeAll, beforeEach, describe, expect, it } from "vitest";
import { useTaskDraft } from "@/features/tasks/draft";
import { makeDb } from "../fixtures";
import { makeHandlers } from "../handlers";
import { mockServer, renderApp } from "../render";

const { server } = mockServer();
let db: ReturnType<typeof makeDb>;
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
beforeEach(() => { db = makeDb(); server.resetHandlers(...makeHandlers(db)); });
afterAll(() => server.close());

const box = () => screen.findByRole("textbox", { name: "What should be done?" });

describe("today", () => {
  it("takes a request in the person's words into the dialog for a new task", async () => {
    const user = userEvent.setup();
    renderApp("/overview");
    const field = await box();
    expect(screen.getByRole("button", { name: "Hand over" })).toBeDisabled();
    await user.type(field, "Add a CSV export{Enter}With tests");
    await user.click(screen.getByRole("button", { name: "Hand over" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByLabelText(/Title/)).toHaveValue("Add a CSV export");
    expect(useTaskDraft.getState().draft?.description).toBe("Add a CSV export\nWith tests");
    await user.keyboard("{Escape}");
    await user.click(await screen.findByRole("button", { name: "Discard" }));
    await waitFor(() => expect(useTaskDraft.getState().draft).toBeNull());
  });

  it("offers no box to a viewer", async () => {
    db.role = "viewer";
    renderApp("/overview");
    expect(await screen.findByRole("region", { name: "Needs you" })).toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: "What should be done?" })).not.toBeInTheDocument();
  });

  it("leads from each number to its list", async () => {
    renderApp("/overview");
    for (const [name, path] of [[/\d+\s*Waits for you/, "/inbox"], [/\d+\s*Running/, "/tasks?show=running"], [/\d+\s*Done in 7 days/, "/tasks?show=recent"]] as const) {
      const link = await screen.findByRole("link", { name });
      expect(link.getAttribute("href")).toContain(path);
    }
  });

  it("explains what happens when nothing is open", async () => {
    db.inbox = [];
    db.tasks = [];
    renderApp("/overview");
    expect(await screen.findByRole("region", { name: "How it works" })).toBeInTheDocument();
    expect(await box()).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Waits for you/ })).not.toBeInTheDocument();
  });
});

describe("tasks", () => {
  it("switches between list and board, and shows each filter that is on with its way off", async () => {
    const user = userEvent.setup();
    const { router } = renderApp("/tasks?status=RUNNING");
    const chips = await screen.findByRole("group", { name: "Active filters" });
    await user.click(screen.getByRole("radio", { name: "Board" }));
    expect(router.state.location.search).toContain("view=board");
    expect(router.state.location.search).toContain("status=RUNNING");
    await user.click(within(screen.getByRole("group", { name: "Active filters" })).getByRole("button", { name: /^Status: Running/ }));
    expect(router.state.location.search).not.toContain("status=");
    await waitFor(() => expect(chips).not.toBeInTheDocument());
  });
});
