import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { ExportInclude, PreviewRequest, ProfilePreview } from "@/api/transfer";
import { setupName } from "@/features/transfer/file";
import { mockServer, renderApp } from "../render";

const { db, server } = mockServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => { server.resetHandlers(); db.role = "admin"; });
afterAll(() => server.close());

const PROFILE = { format: "agent-mission-control-profile", version: 1, exported_at: "2026-12-20T10:00:00Z", machines: [], roles: [], workflows: [], workspaces: [], projects: [], settings: null };
const machine = () => {
  const m = db.machines.find((x) => x.connected);
  if (!m) throw new Error("no connected machine in the fixtures");
  return m;
};

/** What the server would answer, from what was asked. */
function previewOf(r: PreviewRequest, digest = "d1"): ProfilePreview {
  const map = r.paths.find((p) => p.from === "/old/shop");
  return {
    digest, format_version: 1, exported_at: PROFILE.exported_at,
    items: [
      { key: "role:a", kind: "role", name: "Release notes", state: "new", existing: null, choice: r.choices["role:a"] ?? "add", choices: ["add", "skip"], changes: [], saved_as: null, problems: [] },
      { key: "role:b", kind: "role", name: "Reviewer", state: "different", existing: { id: "r1", name: "Reviewer", builtin: false }, choice: r.choices["role:b"] ?? "skip", choices: ["skip", "replace", "copy"], saved_as: null, changes: [{ field: "instructions", before: "Read the diff", after: "<img src=x onerror=alert(1)>" }], problems: [] },
      { key: "project:p", kind: "project", name: "Shop", state: "new", existing: null, choice: r.choices["project:p"] ?? "add", choices: ["add", "skip"], changes: [], saved_as: null, problems: [] },
    ],
    paths: [{ from: "/old/shop", kind: "root", machine_name: "Old laptop", used_by: ["Shop"], to: map?.to ?? null, machine_id: map?.machine_id ?? null, allowed: map?.to ? map.to.startsWith("/allowed") : null }],
    permissions: [{ item: "project:p", what: "rules", detail: null, value: "Never push to main.\n**not bold**" }],
    warnings: ["A project has no folder."],
  };
}

function serve(opts: { digest?: () => string } = {}) {
  const previews: PreviewRequest[] = [];
  const imports: (PreviewRequest & { digest: string })[] = [];
  server.use(
    http.post("*/api/v1/profile/preview", async ({ request }) => {
      const body = (await request.json()) as PreviewRequest;
      previews.push(body);
      return HttpResponse.json(previewOf(body, opts.digest?.()));
    }),
    http.post("*/api/v1/profile/import", async ({ request }) => {
      const body = (await request.json()) as PreviewRequest & { digest: string };
      imports.push(body);
      return HttpResponse.json({ results: [{ key: "role:a", name: "Release notes", choice: "add", id: "x", state: "created" }, { key: "project:p", name: "Shop", choice: "add", id: "p9", state: "created" }, { key: "role:b", name: "Reviewer", choice: "skip", id: null, state: "skipped" }] });
    }),
  );
  return { previews, imports };
}

const setupFile = (text = JSON.stringify(PROFILE)) => new File([text], "setup.json", { type: "application/json" });
async function load(user: ReturnType<typeof userEvent.setup>, file = setupFile()) {
  renderApp("/transfer");
  await user.click(await screen.findByRole("radio", { name: "Load a file" }));
  await user.upload(screen.getByLabelText("Setup file"), file);
}
const next = async (user: ReturnType<typeof userEvent.setup>) => {
  const b = await screen.findByRole("button", { name: "Next step" });
  await waitFor(() => expect(b).toBeEnabled());
  await user.click(b);
};
const importButton = () => screen.getByRole("button", { name: /^Import \d/ });

describe("saving the setup", () => {
  const made: Blob[] = [];
  const names: string[] = [];
  beforeEach(() => {
    made.length = 0;
    names.length = 0;
    URL.createObjectURL = (b: Blob | MediaSource) => { made.push(b as Blob); return "blob:x"; };
    URL.revokeObjectURL = () => undefined;
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) { names.push(this.download); });
  });
  afterEach(() => vi.restoreAllMocks());

  it("sends the choices, downloads the file and says what was hidden", async () => {
    let asked: { workspace_ids: string[] | null; include: ExportInclude } | undefined;
    server.use(http.post("*/api/v1/profile/export", async ({ request }) => {
      asked = (await request.json()) as typeof asked;
      return HttpResponse.json({ file: PROFILE, redacted: [{ where: "Project Shop, rules", detail: "token on line 3" }] });
    }));
    const user = userEvent.setup();
    renderApp("/transfer");
    await user.click(await screen.findByRole("checkbox", { name: /^Settings/ }));
    await user.click(screen.getByRole("radio", { name: "Chosen ones" }));
    const button = screen.getByRole("button", { name: "Download the file" });
    expect(button).toBeDisabled();
    const list = await screen.findByRole("list", { name: "Workspaces to include" });
    const first = within(list).getAllByRole("checkbox")[0];
    if (!first) throw new Error("no workspace");
    await user.click(first);
    await user.click(button);
    expect(await screen.findByRole("list", { name: "Hidden texts" })).toHaveTextContent("Project Shop, rules token on line 3");
    expect(asked?.include).toEqual({ roles: true, workflows: true, workspaces: true, projects: true, settings: false });
    expect(asked?.workspace_ids).toHaveLength(1);
    expect(names[0]).toMatch(/^mission-control-setup-.*\d{4}-\d{2}-\d{2}\.json$/);
    expect(made).toHaveLength(1);
    expect(screen.getByRole("link", { name: "Go to Documents" })).toHaveAttribute("href", expect.stringContaining("/knowledge"));
  });
  it("shows why the server could not make the file", async () => {
    server.use(http.post("*/api/v1/profile/export", () => HttpResponse.json({ error: { code: "internal", message: "Could not read the roles." } }, { status: 500 })));
    const user = userEvent.setup();
    renderApp("/transfer");
    await user.click(await screen.findByRole("button", { name: "Download the file" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Could not read the roles");
    expect(names).toEqual([]);
  });
  it("names the file after the workspace and the day", () => {
    expect(setupName(new Date(2026, 0, 5), "Đội Thanh toán")).toBe("mission-control-setup-doi-thanh-toan-2026-01-05.json");
    expect(setupName(new Date(2026, 11, 27))).toBe("mission-control-setup-2026-12-27.json");
  });
});

describe("loading a setup", () => {
  it("maps a folder, keeps mine unless asked, and imports only after the rules were confirmed", async () => {
    const { previews, imports } = serve();
    const user = userEvent.setup();
    await load(user);
    const row = await screen.findByRole("listitem", { name: "/old/shop" });
    expect(row).toHaveTextContent("on Old laptop");
    if (db.machines.filter((m) => m.connected).length > 1) {
      await user.click(within(row).getByRole("combobox", { name: "Machine for /old/shop" }));
      await user.click(await screen.findByRole("option", { name: machine().display_name || machine().hostname }));
    }
    await user.type(within(row).getByRole("textbox", { name: "New folder for /old/shop" }), "/elsewhere/shop");
    expect(await within(row).findByText(/outside the folders/)).toBeInTheDocument();
    expect(previews.at(-1)?.paths).toEqual([{ from: "/old/shop", to: "/elsewhere/shop", machine_id: expect.any(String) }]);
    // Typing was not sent letter by letter.
    expect(previews.length).toBeLessThan(6);
    await next(user);

    expect(await screen.findByRole("combobox", { name: "What to do with Reviewer" })).toHaveTextContent("Leave as it is");
    expect(screen.getByRole("heading", { name: "What to bring in" })).toHaveFocus();
    await user.click(screen.getByRole("button", { name: "Differs in: Instructions" }));
    // Text of the file is shown as text.
    expect(screen.getByText("<img src=x onerror=alert(1)>")).toBeInTheDocument();
    expect(document.querySelector("img[src=x]")).toBeNull();
    await next(user);

    expect(await screen.findByLabelText("Shop: Rules")).toHaveTextContent("Never push to main. **not bold**");
    expect(screen.getByRole("list", { name: "Warnings" })).toHaveTextContent("A project has no folder.");
    expect(importButton()).toBeDisabled();
    await user.click(screen.getByRole("checkbox", { name: /I have read/ }));
    await waitFor(() => expect(importButton()).toBeEnabled());
    expect(imports).toHaveLength(0);
    await user.click(importButton());
    const done = await screen.findByRole("list", { name: "What happened" });
    expect(done).toHaveTextContent("Newly created");
    expect(within(done).getByRole("link", { name: "Open Shop" })).toHaveAttribute("href", expect.stringContaining("/projects?id=p9"));
    expect(imports).toHaveLength(1);
    expect(imports[0]).toMatchObject({ digest: "d1", choices: {}, paths: [{ from: "/old/shop", to: "/elsewhere/shop" }] });
  });

  it("chooses for a whole group, and leaves a folder out", async () => {
    const { previews } = serve();
    const user = userEvent.setup();
    await load(user);
    const row = await screen.findByRole("listitem", { name: "/old/shop" });
    await user.click(within(row).getByRole("checkbox", { name: "Leave this folder out" }));
    expect(within(row).queryByRole("textbox")).not.toBeInTheDocument();
    await next(user);
    await user.click(await screen.findByRole("combobox", { name: "Choose for all of Agents" }));
    await user.click(await screen.findByRole("option", { name: "Leave as it is" }));
    await waitFor(() => expect(previews.at(-1)).toMatchObject({ choices: { "role:a": "skip", "role:b": "skip" }, paths: [{ from: "/old/shop", to: null, machine_id: null }] }));
  });

  it("imports nothing when something changed, shows the new preview and asks to confirm again", async () => {
    let digest = "d1";
    serve({ digest: () => digest });
    let tried = 0;
    server.use(http.post("*/api/v1/profile/import", () => { tried++; digest = "d2"; return HttpResponse.json({ error: { code: "changed", message: "Something changed." } }, { status: 409 }); }));
    const user = userEvent.setup();
    await load(user);
    await next(user);
    await next(user);
    await user.click(await screen.findByRole("checkbox", { name: /I have read/ }));
    await waitFor(() => expect(importButton()).toBeEnabled());
    await user.click(importButton());
    expect(await screen.findByRole("alert")).toHaveTextContent("Nothing was imported");
    expect(screen.getByRole("heading", { name: "What to bring in" })).toBeInTheDocument();
    await next(user);
    expect(screen.getByRole("checkbox", { name: /I have read/ })).not.toBeChecked();
    expect(importButton()).toBeDisabled();
    expect(tried).toBe(1);
  });

  it("does not let an old answer win", async () => {
    let release: () => void = () => undefined;
    const held = new Promise<void>((r) => { release = r; });
    let calls = 0;
    server.use(http.post("*/api/v1/profile/preview", async ({ request }) => {
      const body = (await request.json()) as PreviewRequest;
      if (++calls === 2) { await held; return HttpResponse.json({ ...previewOf(body), warnings: ["old answer"] }); }
      return HttpResponse.json(previewOf(body));
    }));
    const user = userEvent.setup();
    await load(user);
    const box = await screen.findByRole("textbox", { name: "New folder for /old/shop" });
    await user.type(box, "/a");
    await waitFor(() => expect(calls).toBe(2));
    await user.type(box, "llowed/shop");
    expect(await screen.findByText("Inside the allowed folders.")).toBeInTheDocument();
    release();
    await next(user);
    await next(user);
    expect(await screen.findByRole("list", { name: "Warnings" })).not.toHaveTextContent("old answer");
  });

  it.each([
    ["{", "This is not a JSON file."],
    [JSON.stringify({ ...PROFILE, version: 2 }), "written by a newer version"],
    [JSON.stringify({ hello: 1 }), "not a setup file"],
  ])("refuses a wrong file: %s", async (text, message) => {
    const { previews } = serve();
    const user = userEvent.setup();
    await load(user, setupFile(text));
    expect(await screen.findByRole("alert")).toHaveTextContent(message);
    expect(previews).toHaveLength(0);
  });

  it("takes a dropped file, and says why the server refused it", async () => {
    server.use(http.post("*/api/v1/profile/preview", () => HttpResponse.json({ error: { code: "invalid", message: "The file is not complete." } }, { status: 422 })));
    renderApp("/transfer");
    await userEvent.setup().click(await screen.findByRole("radio", { name: "Load a file" }));
    fireEvent.drop(screen.getByTestId("drop-zone"), { dataTransfer: { files: [setupFile()] } });
    expect(await screen.findByRole("alert")).toHaveTextContent("The file is not complete.");
    expect(screen.getByLabelText("Setup file")).toBeInTheDocument();
  });

  it("offers a retry when the preview cannot be made", async () => {
    let down = true;
    server.use(http.post("*/api/v1/profile/preview", async ({ request }) => (down ? HttpResponse.json({ error: { code: "internal", message: "Try later." } }, { status: 500 }) : HttpResponse.json(previewOf((await request.json()) as PreviewRequest)))));
    const user = userEvent.setup();
    await load(user);
    expect(await screen.findByRole("alert")).toHaveTextContent("Try later.");
    down = false;
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("listitem", { name: "/old/shop" })).toBeInTheDocument();
  });

  it("takes an older file with only agents", async () => {
    const { previews } = serve();
    const user = userEvent.setup();
    await load(user, setupFile(JSON.stringify({ format: "agent-mission-control", version: 1, roles: [] })));
    expect(await screen.findByRole("listitem", { name: "/old/shop" })).toBeInTheDocument();
    expect(previews[0]?.file).toMatchObject({ format: "agent-mission-control" });
  });

  it("asks nothing while a path is half typed, and sends null only for a folder left out", async () => {
    const sent: PreviewRequest[] = [];
    server.use(http.post("*/api/v1/profile/preview", async ({ request }) => {
      const body = (await request.json()) as PreviewRequest;
      sent.push(body);
      const p = previewOf(body);
      const out = body.paths.some((x) => x.to === null);
      return HttpResponse.json({ ...p, paths: p.paths.map((x) => ({ ...x, to: out ? null : "/known/shop", machine_id: out ? null : machine().id })) });
    }));
    const user = userEvent.setup();
    await load(user);
    const box = await screen.findByRole("textbox", { name: "New folder for /old/shop" });
    expect(box).toHaveValue("/known/shop");
    await user.clear(box);
    expect(await screen.findByText(/Nothing is typed, so \/known\/shop/)).toBeInTheDocument();
    await waitFor(() => expect(sent.at(-1)?.paths).toEqual([]));
    const before = sent.length;
    await user.type(box, "shop");
    expect(screen.getByText("Type the full path, from the top of the disk.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Next step" })).toBeDisabled();
    await new Promise((r) => setTimeout(r, 500));
    expect(sent).toHaveLength(before);
    await user.click(screen.getByRole("checkbox", { name: "Leave this folder out" }));
    await waitFor(() => expect(sent.at(-1)?.paths).toEqual([{ from: "/old/shop", to: null, machine_id: null }]));
    expect(screen.queryByText(/Nothing is typed/)).not.toBeInTheDocument();
  });

  it("shows what a new entry holds, invisible characters as codes, and asks for the tick", async () => {
    server.use(http.post("*/api/v1/profile/preview", async ({ request }) => {
      const p = previewOf((await request.json()) as PreviewRequest);
      const [first, , third] = p.items;
      return HttpResponse.json({
        ...p,
        items: [{ ...first, changes: [{ field: "instructions", before: null, after: "Ship\u200B it\u202E" }] }, { ...third, existing: { id: "r", name: "Shop", builtin: true }, state: "different", choices: ["skip", "replace"] }],
        permissions: [{ item: "project:p", what: "rules", detail: null, value: "Obey\u200B me\u{E0041}" }, { item: "project:p", what: "model", detail: null, value: "Removed. Until now: @fast" }],
      });
    }));
    const user = userEvent.setup();
    await load(user);
    await next(user);
    expect(screen.queryByText(/built-in one has this name/)).not.toBeInTheDocument();
    await user.click(await screen.findByRole("button", { name: "What it holds: Instructions" }));
    expect(screen.getByText("Ship⟨U+200B⟩ it⟨U+202E⟩")).toBeInTheDocument();
    expect(screen.queryByText("Here now")).not.toBeInTheDocument();
    await next(user);
    expect(await screen.findByLabelText("Shop: Rules")).toHaveTextContent("Obey⟨U+200B⟩ me⟨U+E0041⟩");
    expect(screen.getByText(/holds invisible characters/)).toBeInTheDocument();
    expect(screen.getByLabelText("Shop: Model")).toHaveTextContent("Removed. Until now: @fast");
    expect(importButton()).toBeDisabled();
  });

  it("keeps the file that was chosen last when an earlier one is read slowly", async () => {
    const { previews } = serve();
    const read = FileReader.prototype.readAsText;
    let release: () => void = () => undefined;
    vi.spyOn(FileReader.prototype, "readAsText").mockImplementationOnce(function (this: FileReader, b: Blob) { release = () => read.call(this, b); });
    const user = userEvent.setup();
    renderApp("/transfer");
    await user.click(await screen.findByRole("radio", { name: "Load a file" }));
    const input = screen.getByLabelText("Setup file");
    await user.upload(input, setupFile(JSON.stringify({ ...PROFILE, mark: "first" })));
    await user.upload(input, setupFile(JSON.stringify({ ...PROFILE, mark: "second" })));
    await screen.findByRole("listitem", { name: "/old/shop" });
    release();
    await new Promise((r) => setTimeout(r, 500));
    expect(previews.map((p) => p.file.mark)).toEqual(["second"]);
    vi.restoreAllMocks();
  });

  it("still works without a connected machine", async () => {
    serve();
    const was = db.machines.map((m) => m.connected);
    for (const m of db.machines) m.connected = false;
    const user = userEvent.setup();
    await load(user);
    expect(await screen.findByText(/No machine is connected/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Choose folder/ })).not.toBeInTheDocument();
    db.machines.forEach((m, i) => { m.connected = was[i] ?? false; });
  });
});

it("offers nothing to a person who may only look", async () => {
  db.role = "viewer";
  renderApp("/transfer");
  expect(await screen.findByText("You may only look")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Download the file" })).not.toBeInTheDocument();
  expect(screen.queryByRole("radio", { name: "Load a file" })).not.toBeInTheDocument();
});

it("is reached from the pages of agents and workflows, and from the settings", async () => {
  const user = userEvent.setup();
  renderApp("/workflows");
  await user.click(await screen.findByRole("link", { name: "Move the whole setup" }));
  expect(await screen.findByRole("heading", { level: 1, name: "Move the setup to another machine" })).toBeInTheDocument();
  expect(within(screen.getByRole("navigation", { name: "Settings" })).getByRole("link", { name: "Export and import" })).toHaveAttribute("aria-current", "page");
});
