import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http, HttpResponse } from "msw";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import type { ApprovalChange } from "@/api/approval-change";
import { InvalidationBatcher } from "@/api/invalidation";
import { makeQueryClient } from "@/api/queries";
import { Ask } from "@/features/assistant/answers";
import { wordDiff } from "@/lib/word-diff";
import { makeApproval, uid } from "../fixtures";
import { mockServer, renderUi } from "../render";

const { db, server } = mockServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => { server.resetHandlers(); db.previews = {}; });
afterAll(() => server.close());

let n = 200;
/** A card for a change that the server describes like this. */
function ask(tool: string, change: Partial<ApprovalChange> | null, input: Record<string, unknown> = {}) {
  const a = makeApproval({ id: uid(10, ++n), tool_name: `mcp__mission-control__${tool}`, input, risk: null });
  if (change) db.previews[a.id] = { kind: "update", target: { type: "workflow", id: uid(21, 1), name: "Release" }, rows: [], used_by: [], notes: [], problem: null, ...change };
  renderUi(<Ask a={a} />);
  return { a, card: () => within(screen.getByRole("article")) };
}
const row = (field: string, before: unknown, after: unknown, group: string | null = null) => ({ field, group, before, after });
/** The value under "Before" or "After" of one field. */
const side = (scope: HTMLElement, field: string, title: "Before" | "After") => {
  const dt = within(scope).getByText(field, { selector: "dt, dt span" }).closest("dt") as HTMLElement;
  return within(dt.parentElement as HTMLElement).getByText(title).parentElement as HTMLElement;
};

describe("what a yes would change", () => {
  it("shows something new with its values after, in words", async () => {
    const { card } = ask("create_workflow", { kind: "create", rows: [row("description", null, "Ship it"), row("gate", null, true, "Build"), row("verdict", null, false, "Build"), row("waits_for", null, [], "Build"), row("model", null, "", "Build")] });
    const stage = await card().findByRole("region", { name: "Stage Build" });
    expect(card().getByText("New")).toBeInTheDocument();
    expect(card().queryByText("Before")).not.toBeInTheDocument();
    expect(side(stage, "I approve the result before the next stage", "After")).toHaveTextContent("Yes");
    expect(side(stage, "Go on only after a clear PASS", "After")).toHaveTextContent("No");
    expect(side(stage, "Waits for", "After")).toHaveTextContent("Nothing: it starts at once");
    expect(side(stage, "Model", "After")).toHaveTextContent("As its role says");
    expect(card().getByText("Ship it")).toBeInTheDocument();
  });

  it("groups a changed stage and puts before and after side by side", async () => {
    const { card } = ask("update_workflow", { rows: [row("name", "Release", "Release train"), row("gate", false, true, "Review"), row("role", "reviewer", "tester", "Review"), row("waits_for", ["Plan"], ["Plan", "Build"], "Review"), row("effort", "", "high", "Review")] });
    const stage = await card().findByRole("region", { name: "Stage Review" });
    const gate = "I approve the result before the next stage";
    expect(side(stage, gate, "Before")).toHaveTextContent("No");
    expect(side(stage, gate, "After")).toHaveTextContent("Yes");
    await waitFor(() => expect(side(stage, "Who does it", "After")).toHaveTextContent("Tester"));
    expect(side(stage, "Who does it", "Before")).toHaveTextContent("Reviewer");
    expect(within(side(stage, "Waits for", "After")).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["Plan", "Build(added)"]);
    expect(side(stage, "Effort", "Before")).toHaveTextContent("As its role says");
    expect(side(card().getByText("Name", { selector: "dt" }).closest("dl") as HTMLElement, "Name", "After")).toHaveTextContent("Release train");
    expect(within(stage).queryByText("Name", { selector: "dt" })).not.toBeInTheDocument();
  });

  it("says that a stage is new or removed, and shows only its side", async () => {
    const { card } = ask("update_workflow", { rows: [row("role", null, "tester", "Test"), row("gate", true, null, "Old")] });
    const added = await card().findByRole("region", { name: "Stage Test" });
    expect(added).toHaveTextContent("new stage");
    expect(within(added).queryByText("Before")).not.toBeInTheDocument();
    const removed = card().getByRole("region", { name: "Stage Old" });
    expect(removed).toHaveTextContent("removed stage");
    expect(within(removed).queryByText("After")).not.toBeInTheDocument();
  });

  it("says prominently what still uses a thing that is deleted, with links where there is a page", async () => {
    const user = userEvent.setup();
    const { a, card } = ask("delete_role", {
      kind: "delete", target: { type: "role", id: uid(20, 1), name: "auditor" }, rows: [row("description", "Checks the books", null)],
      used_by: [{ type: "task", id: uid(5, 1), name: "Fix rounding" }, { type: "something_new", id: null, name: "A thing" }],
    });
    const used = within(await card().findByRole("region", { name: "Used by" }));
    expect(used.getByRole("heading")).toHaveTextContent("Still in use by:");
    expect(used.getByRole("link", { name: "Fix rounding" })).toHaveAttribute("href", `/tasks/${uid(5, 1)}`);
    expect(used.getByText("A thing").closest("li")).toHaveTextContent("something_new: A thing");
    expect(card().getByText("Will be deleted")).toBeInTheDocument();
    expect(card().getByText("Checks the books")).toBeInTheDocument();
    expect(card().queryByText("After")).not.toBeInTheDocument();
    await user.click(card().getByRole("button", { name: "Full input" }));
    expect(card().getByText(a.tool_name)).toBeInTheDocument();
  });

  it("says when nothing uses it", async () => {
    const { card } = ask("delete_workflow", { kind: "delete" });
    expect(await card().findByText("Nothing that uses it was found.")).toBeInTheDocument();
  });

  it("warns that a yes would be refused, and shows server text as text only", async () => {
    const { card } = ask("update_role", { problem: "A role with this key exists <b>already</b>", notes: ["[click](https://example.com)"], rows: [row("name", "a", "**b**")] });
    expect(await card().findByRole("alert")).toHaveTextContent("A yes would be refused. A role with this key exists <b>already</b>");
    expect(card().getByText("[click](https://example.com)")).toBeInTheDocument();
    expect(card().getByText("**b**")).toBeInTheDocument();
    expect(card().queryByRole("link")).not.toBeInTheDocument();
  });

  it("holds the yes while it reads, and says so", async () => {
    server.use(http.get("*/approvals/:id/change", async () => { await delay("infinite"); return HttpResponse.json({}); }));
    const { card } = ask("delete_workflow", null);
    expect(card().getByRole("status")).toHaveTextContent("Reading what would change…");
    expect(await card().findByRole("button", { name: "Reject…" })).toBeEnabled();
    expect(card().getByRole("button", { name: "Approve" })).toBeDisabled();
    expect(card().getByRole("button", { name: "Full input" })).toBeInTheDocument();
  });

  it("stays as before when there is no preview", async () => {
    const { card } = ask("create_task", null, { title: "Check the links", run: true });
    await waitFor(() => expect(card().getByRole("button", { name: "Approve" })).toBeEnabled());
    expect(card().getByText("Check the links")).toBeInTheDocument();
    expect(card().getByText("At once")).toBeInTheDocument();
    expect(card().queryByRole("alert")).not.toBeInTheDocument();
    expect(card().queryByRole("button", { name: "Full input" })).not.toBeInTheDocument();
  });

  it("says that the change could not be shown, keeps the input visible, and can try again", async () => {
    const user = userEvent.setup();
    server.use(http.get("*/approvals/:id/change", () => HttpResponse.json({ error: { code: "x", message: "boom" } }, { status: 500 }), { once: true }));
    const { card } = ask("delete_workflow", { kind: "delete" }, { workflow_id: "w-123" });
    expect(await card().findByRole("alert")).toHaveTextContent("The change could not be shown. Refuse it");
    expect(card().getByText(/"w-123"/)).toBeInTheDocument();
    card().getByRole("button", { name: "Try again" }).focus();
    await user.keyboard("{Enter}");
    expect(await card().findByText("Will be deleted")).toBeInTheDocument();
    expect(card().queryByRole("alert")).not.toBeInTheDocument();
  });

  it("marks the changed part of a long text and keeps both texts in full", async () => {
    const user = userEvent.setup();
    const start = "Read the request with care. ".repeat(20), end = " Then report what you saw.".repeat(20);
    const before = `${start}Never push.${end}`, after = `${start}Push when asked.${end}`;
    const { card } = ask("update_role", { target: { type: "role", id: null, name: "r" }, rows: [row("instructions", before, after)] });
    const diff = await card().findByRole("group", { name: "Changes in How it works" });
    expect(diff.querySelector("del")).toHaveTextContent("removed: Never push.");
    expect(diff.querySelector("ins")).toHaveTextContent("added: Push when asked.");
    expect(diff).toHaveTextContent(/\[\d+ characters unchanged\]/);
    expect(diff.textContent?.length).toBeLessThan(400);
    expect(diff).toHaveAttribute("tabindex", "0");
    const full = card().getByRole("button", { name: "Show the full texts, before and after" });
    expect(full).toHaveAttribute("aria-expanded", "false");
    full.focus();
    await user.keyboard("{Enter}");
    expect(card().getByRole("group", { name: "Before" }).textContent).toBe(before);
    expect(card().getByRole("group", { name: "After" }).textContent).toBe(after);
  });

  it("folds a long new text, which can be opened", async () => {
    const user = userEvent.setup();
    const text = `${"word ".repeat(200)}THE END`;
    const { card } = ask("create_role", { kind: "create", target: { type: "role", id: null, name: "r" }, rows: [row("instructions", null, text)] });
    await user.click(await card().findByRole("button", { name: /^Show all/ }));
    expect(card().getByText(/THE END/)).toBeInTheDocument();
  });

  it("shows a field that it does not know by its own name", async () => {
    const { card } = ask("update_settings", { target: { type: "settings", id: null, name: "" }, rows: [row("brand_new_field", { a: 1 }, null), row("retention_days", 30, 0), row("notify.approval", true, false)] });
    expect(await card().findByText("brand_new_field")).toBeInTheDocument();
    const list = card().getByText("brand_new_field").closest("dl") as HTMLElement;
    expect(side(list, "brand_new_field", "Before")).toHaveTextContent('"a": 1');
    expect(side(list, "brand_new_field", "After")).toHaveTextContent("Not set");
    expect(side(list, "Keep events, days", "After")).toHaveTextContent("0: kept forever");
    expect(side(list, "Notify: approval requested", "After")).toHaveTextContent("Off");
  });

  it("keeps the warning about a looser permission mode below the change", async () => {
    const { card } = ask("set_permission_mode", { kind: "action", target: { type: "task", id: uid(5, 1), name: "Fix rounding" }, rows: [row("default_permission_mode", "default", "acceptEdits")] }, { task_id: uid(5, 1), permission_mode: "acceptEdits" });
    expect(await card().findByRole("note")).toHaveTextContent("not the most careful mode");
  });

  it("is read again when what it names has changed", async () => {
    const client = makeQueryClient();
    const key = ["approval-change", { id: "a" }];
    for (const kind of ["factory", "settings", "tasks", "workspaces", "projects", "machines"]) {
      client.setQueryData(key, {});
      const b = new InvalidationBatcher(client, 0);
      b.kinds([kind]);
      await waitFor(() => expect(client.getQueryState(key)?.isInvalidated, kind).toBe(true));
      b.dispose();
    }
  });
});

it("gives back both texts from the parts of a difference", () => {
  for (const [a, b] of [["one two three", "one 2 three four"], ["", "new"], ["all of it", ""], ["same", "same"], ["a\n\nb c", "a\nb d c"]] as const) {
    const parts = wordDiff(a, b);
    expect(parts.filter((p) => p.type !== "add").map((p) => p.text).join("")).toBe(a);
    expect(parts.filter((p) => p.type !== "del").map((p) => p.text).join("")).toBe(b);
  }
});
