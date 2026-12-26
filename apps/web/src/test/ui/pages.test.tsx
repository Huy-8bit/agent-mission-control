import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { uid } from "../fixtures";
import { mockServer, renderApp } from "../render";

const { db, server } = mockServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
beforeEach(() => { vi.spyOn(console, "error").mockImplementation((...a) => { throw new Error(`console.error: ${a.map(String).join(" ").slice(0, 400)}`); }); });
afterEach(() => server.resetHandlers());
afterAll(() => server.close());

const S1 = uid(4, 1);
describe("pages render the mock data", () => {
  it.each<[string, RegExp]>([
    ["/overview", /Needs you|Attention/i], ["/sessions", /Audit every dbt model/], [`/sessions/${S1}`, /Fix rounding of tax/], ["/tasks", /Release the checkout fix/], ["/tasks?view=no-such-view", /Release the checkout fix/], ["/tasks?view=table", /Release the checkout fix/], ["/tasks?view=tree", /Release the checkout fix/], ["/tasks?view=timeline", /Fix rounding of tax/], ["/tasks?view=graph", /Release the checkout fix/],
    [`/tasks/${uid(5, 1)}`, /Fix rounding of tax/], [`/agents?session=${S1}`, /Find every price calculation/], [`/timeline?session=${S1}`, /Find every price calculation/], ["/live", /Bash npm run build: exit code 1/], ["/live?mode=history", /Bash npm run build: exit code 1/], [`/live?mode=replay&session=${S1}`, /Nothing is executed/], ["/changes", /total\.test\.ts/],
    ["/approvals", /rm -rf dist/], ["/analytics", /Tasks with an error/], ["/inbox", /To review/], ["/tasks?view=board", /Release the checkout fix/], ["/tasks?view=workflow", /No task with a workflow/], ["/repositories", /storefront-api/], ["/workspaces", /Data platform/], [`/workspaces/${uid(1, 1)}`, /Fix rounding of tax/],
    ["/settings", /Compact shows more rows/], ["/settings/appearance", /Follow the system/], ["/settings/machines", /build-02/], ["/settings/execution", /Approval timeout/], ["/settings/retention", /Keep files/], ["/settings/notifications", /Machine offline/], ["/settings/tokens", /chat client/], ["/settings/audit", /approval\.reject/], ["/settings/dead-letters", /24 hours in the future/], ["/settings/system", /dispatcher/],
  ])("%s", async (path, text) => {
    renderApp(path);
    expect((await screen.findAllByText(text, undefined, { timeout: 4000 })).length).toBeGreaterThan(0);
  });
});

it("shows an error with a retry instead of an empty page", async () => {
  server.use(http.get("*/api/v1/sessions", () => HttpResponse.json({ error: { code: "internal", message: "The database is not reachable" } }, { status: 400 })));
  renderApp("/sessions");
  expect(await screen.findByText(/database is not reachable/)).toBeInTheDocument();
  server.resetHandlers();
  await userEvent.click(screen.getByRole("button", { name: /try again|retry/i }));
  expect(await screen.findByText(/Audit every dbt model/)).toBeInTheDocument();
});

it("sends a signed-out visitor to the login and back", async () => {
  server.use(http.get("*/api/v1/auth/me", () => HttpResponse.json({ error: { code: "unauthorized", message: "Sign in" } }, { status: 401 })));
  const { router } = renderApp("/approvals");
  await waitFor(() => expect(router.state.location.pathname).toBe("/login"));
  expect(router.state.location.search).toContain(encodeURIComponent("/approvals"));
});

it("creates a task only when it is valid, and shows the server's complaint at the field", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/tasks");
  await user.click((await screen.findAllByRole("button", { name: /new task/i }))[0] as HTMLElement);
  const dialog = await screen.findByRole("dialog");
  const count = db.tasks.length;
  await user.click(within(dialog).getByRole("button", { name: "Create and run" }));
  expect(within(dialog).getByText("Give the task a title.")).toBeInTheDocument();
  // The only place that can run it, its directory and the most careful mode are chosen already.
  expect(within(dialog).queryByText("Choose where the task runs.")).not.toBeInTheDocument();
  expect(within(dialog).getByLabelText(/^Directory/)).toHaveValue(db.targets[0]?.allowed_roots[0]);
  await user.type(within(dialog).getByLabelText(/Title/), "refuse me");
  await user.click(within(dialog).getByRole("button", { name: "Create, run later" }));
  expect(await within(dialog).findByText("This title is refused by the server")).toBeInTheDocument();
  expect(db.tasks).toHaveLength(count);
  await user.type(within(dialog).getByLabelText(/Title/), " not");
  await user.click(within(dialog).getByRole("button", { name: "Create, run later" }));
  await waitFor(() => expect(router.state.location.pathname).toMatch(/^\/tasks\/.+/));
  expect(db.tasks).toHaveLength(count + 1);
});

it("says how to allow running tasks when no machine can", async () => {
  const user = userEvent.setup();
  for (const x of db.targets) Object.assign(x, { available: false, reason: "The machine is offline." });
  renderApp("/tasks");
  await user.click((await screen.findAllByRole("button", { name: /new task/i }))[0] as HTMLElement);
  const dialog = await screen.findByRole("dialog");
  expect(await within(dialog).findByText("Tasks cannot run yet")).toBeInTheDocument();
  expect(within(dialog).getByText(/amc-collector allow/)).toBeInTheDocument();
  expect(within(dialog).getByRole("button", { name: "Create and run" })).toHaveAttribute("aria-disabled", "true");
  await user.keyboard("{Escape}");
});

it("needs no login page and no account when the server runs without a login", async () => {
  db.loginRequired = false;
  const { router } = renderApp("/login");
  await waitFor(() => expect(router.state.location.pathname).toBe("/overview"));
  await userEvent.click(await screen.findByRole("button", { name: "Display" }));
  expect(await screen.findByRole("menuitemcheckbox", { name: "Tiếng Việt" })).toBeInTheDocument();
  await userEvent.keyboard("{Escape}");
  expect(screen.queryByRole("button", { name: "Account" })).not.toBeInTheDocument();
});

it("shows a new token's secret once", async () => {
  const user = userEvent.setup();
  renderApp("/settings/tokens");
  await user.click(await screen.findByRole("button", { name: "New token" }));
  await user.type(screen.getByLabelText(/Name/), "laptop");
  await user.click(screen.getByRole("button", { name: "Create token" }));
  expect(await screen.findByDisplayValue("example-not-a-real-token")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Done" }));
  expect(await screen.findByText("laptop")).toBeInTheDocument();
  expect(screen.queryByDisplayValue("example-not-a-real-token")).not.toBeInTheDocument();
});

it("marks the current page in the sidebar, and the main page of a detailed view", async () => {
  const { router } = renderApp("/tasks");
  const nav = await screen.findByRole("navigation", { name: "Main" });
  expect(within(nav).getByRole("link", { current: "page" })).toHaveAccessibleName(/Tasks/);
  // Approvals have no line of their own: they are part of what waits today.
  await act(() => router.navigate("/approvals"));
  expect(within(nav).queryByRole("link", { current: "page" })).not.toBeInTheDocument();
  expect(within(nav).getByRole("link", { current: true })).toHaveAccessibleName(/Today/);
});

it("sends the old address of the integrations to their page", async () => {
  const { router } = renderApp("/settings/integrations");
  await waitFor(() => expect(router.state.location.pathname).toBe("/integrations"));
});
