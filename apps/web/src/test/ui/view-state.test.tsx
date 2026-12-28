import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it } from "vitest";
import { useStored } from "@/lib/hooks";
import { restored } from "@/lib/view-state";
import { uid } from "../fixtures";
import { mockServer, renderApp } from "../render";

const { server } = mockServer();
/** Every request for the list of tasks. */
let asked: URLSearchParams[] = [];
beforeAll(() => {
  server.listen({ onUnhandledRequest: "error" });
  server.events.on("request:start", ({ request }) => {
    const u = new URL(request.url);
    if (u.pathname.endsWith("/api/v1/tasks")) asked.push(u.searchParams);
  });
});
beforeEach(() => { localStorage.clear(); localStorage.setItem("amc.lang", "en"); asked = []; });
afterEach(() => server.resetHandlers());
afterAll(() => server.close());

const WS1 = uid(1, 1), WS2 = uid(1, 2), REPO = uid(2, 2);
type App = ReturnType<typeof renderApp>;
const at = (app: App) => new URLSearchParams(app.router.state.location.search);
const go = (app: App, to: string | number) => act(async () => { await (typeof to === "number" ? app.router.navigate(to) : app.router.navigate(to)); });
const radio = (name: string) => screen.findByRole("radio", { name });
const chosen = async (name: string) => waitFor(async () => expect(await radio(name)).toBeChecked());

describe("what was chosen on a page is remembered", () => {
  it("keeps the board after leaving, after coming back through the sidebar and after a reload", async () => {
    const user = userEvent.setup();
    const app = renderApp("/tasks");
    await user.click(await radio("Board"));
    await go(app, "/projects?workspace=all");
    await user.click((await screen.findAllByRole("link", { name: /^Tasks/ }))[0] as HTMLElement);
    await chosen("Board");
    expect(at(app).get("view")).toBe("board");
    cleanup();
    const again = renderApp("/tasks");
    await chosen("Board");
    expect(at(again).get("view")).toBe("board");
  });

  it("asks the server once, already with the remembered filter, and shows it so that it can be removed", async () => {
    const user = userEvent.setup();
    localStorage.setItem("amc.view./tasks", JSON.stringify({ v: { status: "RUNNING", view: "board" }, ws: {} }));
    const app = renderApp("/tasks");
    await chosen("Board");
    await waitFor(() => expect(asked.length).toBeGreaterThan(0));
    expect(asked.every((q) => q.get("status") === "RUNNING")).toBe(true);
    await user.click(screen.getByRole("button", { name: /Status: .*Remove this filter/ }));
    await waitFor(() => expect(at(app).get("status")).toBeNull());
    cleanup();
    const again = renderApp("/tasks");
    await chosen("Board");
    expect(at(again).get("status")).toBeNull();
  });

  it("lets a link win without overwriting what is remembered", async () => {
    localStorage.setItem("amc.view./tasks", JSON.stringify({ v: { view: "board", provider: "codex" }, ws: {} }));
    const app = renderApp("/tasks?view=tree&status=FAILED");
    await chosen("Tree");
    // The address names a filter, so no other one is added to it.
    expect(at(app).get("provider")).toBeNull();
    await go(app, "/tasks?workspace=all");
    await chosen("Board");
    expect(at(app).get("provider")).toBe("codex");
    expect(at(app).get("status")).toBeNull();
  });

  it("remembers that the default was chosen again", async () => {
    const user = userEvent.setup();
    const app = renderApp("/tasks");
    await user.click(await radio("Board"));
    await user.click(await radio("List"));
    await go(app, "/projects?workspace=all");
    await go(app, "/tasks?workspace=all");
    await chosen("List");
    expect(at(app).get("view")).toBeNull();
  });

  it("shows the history as it was on back and forward", async () => {
    const user = userEvent.setup();
    const app = renderApp("/projects");
    await go(app, "/tasks?workspace=all");
    await go(app, "/projects?workspace=all");
    await go(app, "/tasks?workspace=all");
    await user.click(await radio("Board"));
    await go(app, -2);
    await chosen("List");
    expect(at(app).get("view")).toBeNull();
    await go(app, 2);
    await chosen("Board");
  });

  it("opens the page as usual when the memory is broken", async () => {
    for (const bad of ["{not json", "null", "[1]", JSON.stringify({ v: { view: "no-such", show: 7 }, ws: "x" })]) {
      localStorage.setItem("amc.view./tasks", bad);
      const app = renderApp("/tasks");
      await chosen("List");
      expect(at(app).get("view")).toBeNull();
      cleanup();
    }
  });

  it("keeps a repository to its workspace", async () => {
    localStorage.setItem("amc.view./tasks", JSON.stringify({ v: { status: "RUNNING" }, ws: { [WS1]: { repository: REPO } } }));
    const app = renderApp(`/tasks?workspace=${WS1}`);
    await waitFor(() => expect(at(app).get("repository")).toBe(REPO));
    await go(app, `/tasks?workspace=${WS2}`);
    await waitFor(() => expect(at(app).get("status")).toBe("RUNNING"));
    expect(at(app).get("repository")).toBeNull();
  });

  it("shares the tab between tasks, and keeps it where a task lacks it", async () => {
    const user = userEvent.setup();
    const app = renderApp(`/tasks/${uid(5, 1)}`);
    await user.click(await screen.findByRole("tab", { name: /^Brief/ }));
    await go(app, `/tasks/${uid(5, 2)}?workspace=all`);
    await waitFor(() => expect(at(app).get("tab")).toBe("brief"));
    expect(await screen.findByRole("tab", { name: /^Brief/ })).toHaveAttribute("aria-selected", "true");
    // A tab that the task does not offer falls back to the usual one and stays remembered.
    localStorage.setItem("amc.view./tasks/:id", JSON.stringify({ v: { tab: "stages" }, ws: {} }));
    await go(app, `/tasks/${uid(5, 3)}?workspace=all`);
    expect(await screen.findByRole("tab", { name: /^Progress/ })).toHaveAttribute("aria-selected", "true");
    expect(JSON.parse(localStorage.getItem("amc.view./tasks/:id") as string).v.tab).toBe("stages");
  });

  it("does not let a link to one place be moved by what is remembered", () => {
    localStorage.setItem("amc.view./tasks/:id", JSON.stringify({ v: { tab: "changes" }, ws: {} }));
    localStorage.setItem("amc.view./timeline", JSON.stringify({ v: { by: "task" }, ws: {} }));
    expect(restored("/tasks/a", "?stage=s1", undefined)).toBeNull();
    expect(restored("/tasks/a", "", undefined)).toBe("?tab=changes");
    expect(restored("/timeline", "?session=s1", undefined)).toBeNull();
  });
});

describe("useStored", () => {
  function Two({ name }: { name: string }) {
    const [a, setA] = useStored(name, "one");
    const [b] = useStored(name, "one");
    return <button type="button" onClick={() => setA("two")}>{a} {b}</button>;
  }
  it("keeps two users of a key alike, follows another key and ignores what is broken", async () => {
    localStorage.setItem("amc.test.b", "{oops");
    localStorage.setItem("amc.test.c", "7");
    const view = render(<Two name="amc.test.a" />);
    await userEvent.click(screen.getByRole("button", { name: "one one" }));
    expect(screen.getByRole("button")).toHaveTextContent("two two");
    for (const name of ["amc.test.b", "amc.test.c"]) {
      view.rerender(<Two name={name} />);
      expect(screen.getByRole("button")).toHaveTextContent("one one");
    }
    view.rerender(<Two name="amc.test.a" />);
    expect(screen.getByRole("button")).toHaveTextContent("two two");
  });
});
