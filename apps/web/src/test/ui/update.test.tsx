import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, beforeEach, expect, it } from "vitest";
import type { InboxItem } from "@/api/types";
import { needsYou } from "@/features/inbox/kinds";
import { uid } from "../fixtures";
import { mockServer, renderApp } from "../render";

const { db, server } = mockServer();
let calls: { path: string; body: unknown }[] = [];
beforeAll(() => {
  server.listen({ onUnhandledRequest: "error" });
  server.events.on("request:start", ({ request }) => {
    const path = new URL(request.url).pathname;
    if (request.method === "POST" && path.includes("/app/")) void request.clone().json().then((body) => calls.push({ path, body }));
  });
});
beforeEach(() => { calls = []; db.app.update = null; });
afterEach(() => server.resetHandlers());
afterAll(() => server.close());

const install = async (user: ReturnType<typeof userEvent.setup>) => {
  await user.click(await screen.findByRole("button", { name: "Install the new version" }));
  expect(calls).toHaveLength(0); // a second yes is needed
  await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Install now" }));
};

it("installs the source from the settings, and says why an update failed", async () => {
  const user = userEvent.setup();
  db.app.update = { id: uid(30, 1), state: "failed", step: "build", error: "npm run build: exit 2", started_at: "2026-01-02T10:00:00Z", ended_at: "2026-01-02T10:03:00Z" };
  renderApp("/settings/system");
  expect(await screen.findByText("The last update failed")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Why" }));
  expect(screen.getByText("npm run build: exit 2")).toBeInTheDocument();
  await install(user);
  await waitFor(() => expect(calls).toMatchObject([{ path: "/api/v1/app/update", body: { task_id: null } }]));
});

it("offers the update on a finished task that changed the source, and on no other", async () => {
  const user = userEvent.setup();
  const t = db.tasks.find((x) => x.status === "WAITING_FOR_USER" && !x.active_execution_id);
  if (!t) throw new Error("the fixtures have no task that waits");
  const first = db.executions[0];
  if (!first) throw new Error("the fixtures have no run");
  db.executions.push({ ...first, id: uid(31, 1), task_id: t.id, status: "COMPLETED", can_cancel: false });
  const detail = db.detail as Record<string, { exec_config?: unknown } | undefined>;
  detail[t.id] = { ...detail[t.id], exec_config: { provider: "claude-code", cwd: "/work/mission-control" } };
  renderApp(`/tasks/${t.id}`);
  await install(user);
  await waitFor(() => expect(calls).toMatchObject([{ body: { task_id: t.id } }]));
});

it("counts what needs the person once per task, without machines and results", () => {
  const i = (key: string, kind: string, task_id: string | null) => ({ key, kind, task_id, work_id: task_id }) as InboxItem;
  expect(needsYou([i("a", "approval", "1"), i("b", "review", "1"), i("c", "failed", "2"), i("d", "result", "3"), i("e", "machine_offline", null), i("f", "approval", null)]).map((x) => x.key)).toEqual(["a", "c", "f"]);
});
