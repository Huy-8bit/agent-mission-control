import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import type { ToolCall } from "@/api/types";
import { Md, RichText } from "@/components/markdown";
import { stepTitle } from "@/features/panels/steps";
import { uid } from "../fixtures";
import { mockServer, renderApp } from "../render";

const { db, server } = mockServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => { server.resetHandlers(); localStorage.removeItem("amc.steps.full"); });
afterAll(() => server.close());

const S1 = uid(4, 1);

describe("steps", () => {
  it("shows what went in and what came out, and what runs now", async () => {
    localStorage.setItem("amc.steps.full", "true");
    renderApp(`/sessions/${S1}`);
    const list = await screen.findByRole("list", { name: "Steps" });
    const failed = db.toolCalls.find((c) => c.status === "FAILED" && c.command);
    expect(within(list).getAllByText("Input").length).toBeGreaterThan(5);
    expect(within(list).getAllByText(/12 passed, 0 failed/).length).toBeGreaterThan(0);
    expect(within(list).getAllByText(/The content of files is not stored/).length).toBeGreaterThan(0);
    expect(within(list).getAllByText("The rounding happens twice. I will move it to one place.").length).toBeGreaterThan(0);
    if (failed) expect(within(list).getAllByText(/unknown helper 'currency'/).length).toBeGreaterThan(0);
    expect(within(list).getAllByText(/Still running/).length).toBe(db.toolCalls.filter((c) => c.status === "RUNNING").length);
  });
  it("hides commands and errors until somebody opens a step, and remembers the choice to show them", async () => {
    const user = userEvent.setup();
    renderApp(`/sessions/${S1}`);
    const list = await screen.findByRole("list", { name: "Steps" });
    expect(within(list).queryByText("Input")).not.toBeInTheDocument();
    expect(within(list).queryByText(/unknown helper 'currency'/)).not.toBeInTheDocument();
    await user.click(within(list).getAllByRole("button", { expanded: false })[0] as HTMLElement);
    expect(within(list).getAllByText(/^(Input|Assignment)$/)).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "Show input and output" }));
    expect(localStorage.getItem("amc.steps.full")).toBe("true");
  });
  it("names a step from its input only", () => {
    const call = (x: Partial<ToolCall>) => stepTitle({ name: "X", kind: "other", input: null, ...x } as ToolCall);
    expect(call({ kind: "command", input: { command: "ls", description: "List the files" } })).toBe("List the files");
    expect(call({ kind: "command", input: { command: "ls" } })).toBe("Run a command");
    expect(call({ kind: "file_read", input: { file_path: "/a/b/c.ts" } })).toBe("Read b/c.ts");
    expect(call({ name: "Skill", input: { skill: "review" } })).toBe("Use the skill review");
    expect(call({ name: "Other" })).toBe("Use Other");
  });
});

describe("formatted text", () => {
  it("formats, and keeps HTML, pictures and odd links harmless", () => {
    const { container } = render(<Md text={"## Head\n\n**bold** and `code`\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n<img src=x onerror=alert(1)>\n\n![pic](https://example.com/p.png) [bad](javascript:alert(1)) [good](https://example.com/)"} />);
    expect(screen.getByRole("heading", { name: "Head" })).toBeInTheDocument();
    expect(screen.getByRole("table")).toBeInTheDocument();
    expect(container.querySelector("img, script")).toBeNull();
    expect([...container.querySelectorAll("a")].map((a) => a.getAttribute("href"))).toEqual(["https://example.com/"]);
  });
  it("shows the original text on request", async () => {
    render(<RichText text="**bold**" />);
    expect(screen.queryByText("**bold**")).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole("radio", { name: "Original text" }));
    expect(screen.getByText("**bold**")).toBeInTheDocument();
  });
});

describe("folder", () => {
  const open = async () => {
    const user = userEvent.setup();
    renderApp("/tasks");
    await user.click((await screen.findAllByRole("button", { name: /new task/i }))[0] as HTMLElement);
    const dialog = await screen.findByRole("dialog");
    // The folder lives under the options, which open by themselves only when something is missing.
    const more = within(dialog).getByRole("button", { name: "More options" });
    if (more.getAttribute("aria-expanded") === "false") await user.click(more);
    return { user, dialog };
  };
  it("takes the folder that was chosen on the machine", async () => {
    const { user, dialog } = await open();
    await user.click(await within(dialog).findByRole("button", { name: "Choose folder…" }));
    await waitFor(() => expect(within(dialog).getByLabelText(/^Directory/)).toHaveValue("/chosen/project"));
    await user.click(within(dialog).getByRole("button", { name: "Create and run" }));
    expect(within(dialog).queryByText(/Must be inside/)).not.toBeInTheDocument();
    await user.keyboard("{Escape}");
  });
  it("keeps the folder when the window was closed", async () => {
    server.use(http.post("*/api/v1/machines/:id/choose-directory", () => HttpResponse.json({ directory: null })));
    const { user, dialog } = await open();
    const before = (within(dialog).getByLabelText(/^Directory/) as HTMLInputElement).value;
    await user.click(within(dialog).getByRole("button", { name: "Choose folder…" }));
    await waitFor(() => expect(within(dialog).getByRole("button", { name: "Choose folder…" })).toBeEnabled());
    expect(within(dialog).getByLabelText(/^Directory/)).toHaveValue(before);
    await user.keyboard("{Escape}");
  });
  it("is the only thing to do when nothing is allowed yet", async () => {
    for (const x of db.targets) Object.assign(x, { available: false, allowed_roots: [], reason: "The collector has no allowed directories." });
    const { user, dialog } = await open();
    expect(await within(dialog).findByText("Choose the folder that the agent may work in")).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Choose folder…" }));
    await waitFor(() => expect(within(dialog).getByLabelText(/^Directory/)).toHaveValue("/chosen/project"));
    expect(within(dialog).getByRole("button", { name: "Create and run" })).not.toHaveAttribute("aria-disabled", "true");
  });
});
