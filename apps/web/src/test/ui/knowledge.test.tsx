import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it } from "vitest";
import type { Change, Check, Entry, Issue, Overview, Preview, Scope, Tidy } from "@/api/knowledge";
import { uid } from "../fixtures";
import { mockServer, renderApp } from "../render";

const { db, server } = mockServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => server.resetHandlers());
afterAll(() => server.close());

const B = "*/api/v1";
const WS = uid(1, 1), PROJECT = uid(12, 1), MACHINE = uid(3, 1);
const now = new Date().toISOString();

const check = (p: Partial<Check> = {}): Check => ({ machine_id: MACHINE, machine_name: "workstation", checked_at: now, status: "ok", kind: "directory", documents: 2, bytes: 900, index: null, outline: [], truncated: false, reason: null, unsearched: 0, searching: false, ...p });
const entry = (path: string, p: Partial<Entry> = {}): Entry => ({ path, about: "How the shop works", title: "", group: "", first: false, full_path: `/work/storefront-web/${path}`, check: check(), ...p });
const scope = (p: Partial<Scope>): Scope => ({ kind: "project", id: PROJECT, workspace_id: WS, name: "Checkout", root: "/work/storefront-web", machine_id: MACHINE, machine_name: "workstation", entries: [], ...p });
const issue = (p: Partial<Issue>): Issue => ({ kind: "missing", severity: "error", scope_kind: "project", scope_id: PROJECT, path: "docs", other: null, detail: null, ...p });
let overview: Overview;
let changes: Change[];
let sent: { url: string; body: unknown }[];

beforeEach(() => {
  db.role = "admin";
  const p = db.projects.find((x) => x.id === PROJECT);
  if (p) p.knowledge = [{ path: "docs", about: "How the shop works" }];
  overview = { scopes: [scope({ entries: [entry("docs")] })], issues: [] };
  changes = [];
  sent = [];
  server.use(
    http.get(`${B}/knowledge`, ({ request }) => HttpResponse.json(new URL(request.url).searchParams.get("workspace_id") === WS ? overview : { scopes: [], issues: [] })),
    http.post(`${B}/knowledge/check`, () => HttpResponse.json(overview)),
    http.get(`${B}/knowledge/changes`, ({ request }) => HttpResponse.json({ items: new URL(request.url).searchParams.get("workspace_id") === WS ? changes : [] })),
    http.get(`${B}/knowledge/tidy`, () => HttpResponse.json({ items: [] })),
  );
});

const open = () => renderApp(`/knowledge?workspace=${WS}`);
const project = async () => within(await screen.findByRole("article", { name: "Checkout" }));
const change = (p: Partial<Change> = {}): Change => ({ id: uid(30, 1), kind: "import", target: { kind: "project", id: PROJECT }, name: "shop.zip", machine_id: MACHINE, folder: "/work/storefront-web/knowledge", status: "APPLIED", unsure: false, undoing: false, files: null, done_files: 0, created: 1, replaced: 0, deleted: 0, error: null, created_at: now, undone_at: null, ...p });

describe("overview", () => {
  it("shows the state of each source, and says what is unknown", async () => {
    const user = userEvent.setup();
    overview.scopes = [scope({ entries: [entry("docs", { check: null })] })];
    open();
    const p = await project();
    expect(await p.findByText("Not checked yet")).toBeInTheDocument();
    expect(p.getByText("Documents: unknown")).toBeInTheDocument();
    expect(p.queryByRole("button", { name: "Look inside docs" })).not.toBeInTheDocument();
    overview = { scopes: [scope({ entries: [entry("docs")] })], issues: [] };
    await user.click(screen.getByRole("button", { name: "Check again" }));
    expect(await p.findByText("2 documents")).toBeInTheDocument();
    expect(p.getByRole("button", { name: "Look inside docs" })).toBeInTheDocument();
  });
  it("lists problems and acts on them", async () => {
    const user = userEvent.setup();
    overview.issues = [issue({ kind: "no_about", severity: "hint" }), issue({ kind: "missing" })];
    let saved: unknown;
    server.use(http.put(`${B}/projects/:id`, async ({ request }) => { saved = await request.json(); return HttpResponse.json(db.projects[0]); }));
    open();
    const box = within(await screen.findByRole("region", { name: "Problems" }));
    expect(box.getByText("The path does not exist")).toBeInTheDocument();
    await user.click(box.getByRole("button", { name: "Write a note: docs" }));
    const form = within(await screen.findByRole("form", { name: "Edit docs" }));
    await user.type(form.getByRole("textbox", { name: "Name of the source" }), "Shop guide");
    await user.type(form.getByRole("textbox", { name: "Group" }), "Guides");
    await user.click(form.getByRole("checkbox", { name: "Agents read this first" }));
    await user.click(form.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(saved).toMatchObject({ knowledge: [{ path: "docs", about: "How the shop works", title: "Shop guide", group: "Guides", first: true }] }));
    await user.click(box.getByRole("button", { name: "Remove: docs" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(saved).toMatchObject({ knowledge: [] }));
  });
  it("keeps the sources on screen when the overview cannot be loaded", async () => {
    server.use(http.get(`${B}/knowledge`, () => HttpResponse.json({ error: { code: "internal", message: "database is away" } }, { status: 500 })));
    open();
    expect(await screen.findByText("database is away")).toBeInTheDocument();
    expect((await project()).getByText("docs")).toBeInTheDocument();
  });
  it("gives a viewer nothing that changes something", async () => {
    db.role = "viewer";
    overview.issues = [issue({})];
    changes = [change()];
    open();
    const p = await project();
    expect(await p.findByRole("button", { name: "Look inside docs" })).toBeInTheDocument();
    expect(await screen.findByText("shop.zip")).toBeInTheDocument();
    for (const name of [/^Add/, /^Edit/, /Export/, /Check again/, /Undo/, /Tidy/, /Remove/, /^Share/]) expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
  });
});

describe("reading", () => {
  it("opens folders and documents, keeps the place in the address and hides secrets", async () => {
    const user = userEvent.setup();
    const file = (name: string, excluded: string | null = null) => ({ name, path: name, kind: "file" as const, bytes: 40, title: "", excluded });
    server.use(
      http.get(`${B}/knowledge/folder`, ({ request }) => HttpResponse.json({ path: new URL(request.url).searchParams.get("path"), truncated: false, entries: [file("guide.md"), file("passwords.txt", "secret_name")] })),
      http.get(`${B}/knowledge/document`, () => HttpResponse.json({ path: "/work/storefront-web/docs/guide.md", name: "guide.md", bytes: 40, sha256: "a", mime: "text/markdown", text: "# Checkout guide\n\n<script>bad()</script>", truncated: false, excluded: null })),
    );
    const { router } = open();
    await user.click(await (await project()).findByRole("button", { name: "Look inside docs" }));
    const dialog = within(await screen.findByRole("dialog"));
    expect(await dialog.findByText("passwords.txt")).toBeInTheDocument();
    expect(dialog.getByText("Its name says that it holds a secret")).toBeInTheDocument();
    expect(dialog.queryByRole("button", { name: /passwords/ })).not.toBeInTheDocument();
    await user.click(dialog.getByRole("button", { name: "guide.md" }));
    expect(await dialog.findByRole("heading", { name: "Checkout guide" })).toBeInTheDocument();
    expect(document.querySelector("script")).toBeNull();
    expect(new URLSearchParams(router.state.location.search).get("doc")).toBe("/work/storefront-web/docs/guide.md");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(router.state.location.search).not.toContain("doc="));
  });
  it("shows only the reason of a hidden document that is opened by its address", async () => {
    server.use(http.get(`${B}/knowledge/document`, () => HttpResponse.json({ path: "/work/.env", name: ".env", bytes: 12, sha256: "", mime: "", text: null, truncated: false, excluded: { path: "/work/.env", reason: "secret_name" } })));
    renderApp(`/knowledge?workspace=${WS}&read=/work/.env&at=${MACHINE}&doc=/work/.env`);
    expect(await screen.findByText("Not shown: Its name says that it holds a secret")).toBeInTheDocument();
  });
});

describe("adding", () => {
  const preview = (p: Partial<Preview> = {}): Preview => ({ digest: "d1", folder: "/work/storefront-web/knowledge", problems: [], files: [{ path: "guide.md", to: "guide.md", action: "create", reason: null, bytes: 7 }], files_total: 1, counts: { create: 1 }, sources: [{ path: "knowledge", title: "", about: "", group: "", first: false, action: "add" }], ...p });

  it("adds a path to a project", async () => {
    const user = userEvent.setup();
    let saved: unknown;
    server.use(http.put(`${B}/projects/:id`, async ({ request }) => { saved = await request.json(); return HttpResponse.json(db.projects[0]); }));
    open();
    await user.click(await screen.findByRole("button", { name: "Add documents to Checkout" }));
    const dialog = within(await screen.findByRole("dialog"));
    await user.type(dialog.getByRole("textbox", { name: /Path of a folder or file/ }), "docs");
    expect(dialog.getByText("This path is listed already.")).toBeInTheDocument();
    expect(dialog.getByRole("button", { name: "Add the source" })).toBeDisabled();
    await user.type(dialog.getByRole("textbox", { name: /Path of a folder or file/ }), "/design");
    await user.click(dialog.getByRole("button", { name: "Add the source" }));
    await waitFor(() => expect(saved).toMatchObject({ knowledge: [{ path: "docs" }, { path: "docs/design", about: "" }] }));
  });
  it("uploads, shows what is left out, previews, and imports only after that; a change leads to a new preview", async () => {
    const user = userEvent.setup();
    let previews = 0, applies = 0;
    server.use(
      http.post(`${B}/knowledge/imports`, () => HttpResponse.json({ id: uid(31, 1), kind: "files", name: "guide.md", bytes: 7, expires_at: now, from: null, sources: [], files: [{ path: "guide.md", bytes: 7, unscanned: false }, { path: "plan.pdf", bytes: 70, unscanned: true }], excluded: [{ path: "token.txt", reason: "secret_content", detail: "token, line 1" }] }, { status: 201 })),
      http.post(`${B}/knowledge/imports/:id/preview`, async ({ request }) => { sent.push({ url: "preview", body: await request.json() }); previews++; return HttpResponse.json(preview({ digest: `d${previews}` })); }),
      http.post(`${B}/knowledge/imports/:id/apply`, async ({ request }) => {
        sent.push({ url: "apply", body: await request.json() });
        return ++applies === 1 ? HttpResponse.json({ error: { code: "changed", message: "changed" } }, { status: 409 }) : HttpResponse.json({ change: change() });
      }),
      http.delete(`${B}/knowledge/imports/:id`, () => new HttpResponse(null, { status: 204 })),
    );
    open();
    await user.click(await screen.findByRole("button", { name: "Add documents to Checkout" }));
    const dialog = within(await screen.findByRole("dialog"));
    await user.click(dialog.getByRole("radio", { name: "Upload files" }));
    await user.upload(dialog.getByLabelText("Files to upload"), new File(["# Guide"], "guide.md", { type: "text/markdown" }));
    await user.click(dialog.getByRole("button", { name: "Look at the files" }));
    const left = within(await dialog.findByRole("region", { name: "Left out" }));
    expect(left.getByText("token.txt")).toBeInTheDocument();
    expect(within(dialog.getByRole("region", { name: "Not searched for secrets" })).getByText("plan.pdf")).toBeInTheDocument();
    expect(dialog.getByRole("textbox", { name: /Folder on the machine/ })).toHaveValue("/work/storefront-web/knowledge");
    expect(dialog.queryByRole("button", { name: "Import now" })).not.toBeInTheDocument();
    await user.click(dialog.getByRole("button", { name: "Preview" }));
    await user.click(await dialog.findByRole("button", { name: "Import now" }));
    expect(await dialog.findByText(/Something changed since the preview/)).toBeInTheDocument();
    await waitFor(() => expect(previews).toBe(2));
    await user.click(await dialog.findByRole("button", { name: "Import now" }));
    expect(await dialog.findByText(/Imported: 1 new, 0 replaced/)).toBeInTheDocument();
    expect(sent.at(-1)).toEqual({ url: "apply", body: { target: { kind: "project", id: PROJECT }, machine_id: MACHINE, folder: "/work/storefront-web/knowledge", on_conflict: "skip", digest: "d2" } });
  });
});

describe("export and history", () => {
  it("shows what is in the zip and what was left out before the download", async () => {
    const user = userEvent.setup();
    server.use(http.post(`${B}/knowledge/exports`, async ({ request }) => {
      sent.push({ url: "export", body: await request.json() });
      return HttpResponse.json({ id: uid(32, 1), name: "storefront.zip", bytes: 2048, files: 3, sources: [{ key: "s1", kind: "directory", scope: "project", project: "Checkout", title: "Shop guide", about: "", group: "", first: false, files: 3 }], excluded: [{ path: "docs/.env", reason: "secret_name" }], unscanned: [], expires_at: now }, { status: 201 });
    }));
    open();
    await user.click(await screen.findByRole("button", { name: "Export" }));
    const dialog = within(await screen.findByRole("dialog"));
    await user.click(dialog.getByRole("checkbox", { name: "Project Catalogue" }));
    await user.click(dialog.getByRole("button", { name: "Collect the files" }));
    expect(await dialog.findByText("docs/.env")).toBeInTheDocument();
    expect(dialog.getByText("Shop guide")).toBeInTheDocument();
    expect(dialog.getByRole("link", { name: "Download the zip" })).toHaveAttribute("href", `/api/v1/knowledge/exports/${uid(32, 1)}/content`);
    expect(sent[0]?.body).toEqual({ workspace_id: WS, include_workspace: true, project_ids: [PROJECT] });
  });
  it("undoes a change after asking", async () => {
    const user = userEvent.setup();
    changes = [change()];
    server.use(http.post(`${B}/knowledge/changes/:id/undo`, () => { changes = [change({ status: "UNDONE", undone_at: now })]; return HttpResponse.json(changes[0]); }));
    open();
    const history = within(await screen.findByRole("region", { name: "History of changes" }));
    await user.click(await history.findByRole("button", { name: "Undo" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Undo" }));
    expect(await history.findByText("Undone")).toBeInTheDocument();
  });
});

describe("tidy with AI", () => {
  const base: Tidy = { id: uid(33, 1), status: "PREPARED", unsure: false, target: { kind: "project", id: PROJECT }, path: "docs", machine_id: MACHINE, machine_name: "workstation", folder: "/work/storefront-web/docs", note: "", provider: null, model: null, files: [{ path: "a.md", title: "A", bytes: 10 }], bytes: 10, excluded: [{ path: "key.pem", reason: "secret_name" }], error: null, task_id: null, change_id: null, digest: null, created_at: now, updated_at: now, proposal: null };
  const ready: Tidy = { ...base, status: "READY", digest: "t1", proposal: { summary: "One guide instead of two", source: { title: "Guide", about: "The shop", group: "" }, operations: [{ kind: "move", from: ["a.md"], to: ["guide.md"], why: "A clear name" }], documents: [{ path: "guide.md", title: "Guide", about: "The shop", group: "" }], changes: [{ path: "guide.md", before: "a.md", action: "rename", diff: "--- a/a.md\n+++ b/guide.md\n@@ -1 +1 @@\n-old\n+new\n", truncated: false }] } };

  it("sends nothing before the person says so, then applies and undoes", async () => {
    const user = userEvent.setup();
    let t = base;
    server.use(
      http.post(`${B}/knowledge/tidy`, async ({ request }) => { sent.push({ url: "prepare", body: await request.json() }); return HttpResponse.json(t, { status: 201 }); }),
      http.get(`${B}/knowledge/tidy/:id`, () => HttpResponse.json(t)),
      http.post(`${B}/knowledge/tidy/:id/start`, () => { sent.push({ url: "start", body: null }); t = ready; return HttpResponse.json(t); }),
      http.post(`${B}/knowledge/tidy/:id/apply`, async ({ request }) => { sent.push({ url: "apply", body: await request.json() }); t = { ...ready, status: "APPLIED", change_id: uid(30, 2) }; return HttpResponse.json(t); }),
      http.post(`${B}/knowledge/changes/:id/undo`, () => { t = { ...t, status: "UNDONE" }; return HttpResponse.json(change({ status: "UNDONE" })); }),
    );
    open();
    await user.click(await (await project()).findByRole("button", { name: "Tidy docs with AI" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Show what would be sent" }));
    expect(await screen.findByText("Nothing has been sent to an AI yet.")).toBeInTheDocument();
    const dialog = within(screen.getByRole("dialog"));
    expect(dialog.getByRole("region", { name: "Would be sent to the AI" })).toHaveTextContent("a.md");
    expect(dialog.getByRole("region", { name: "Not sent" })).toHaveTextContent("key.pem");
    expect(sent.map((s) => s.url)).toEqual(["prepare"]);
    await user.click(dialog.getByRole("button", { name: "Send to the AI" }));
    expect(await dialog.findByText("One guide instead of two")).toBeInTheDocument();
    expect(dialog.getByText("Model: unknown")).toBeInTheDocument();
    expect(dialog.getByText(/Nothing changes before you press Apply/)).toBeInTheDocument();
    expect(dialog.getByText("new")).toBeInTheDocument(); // the one diff is open
    await user.click(dialog.getByRole("button", { name: "Apply" }));
    expect(await dialog.findByText("Applied. The originals are kept.")).toBeInTheDocument();
    expect(sent.at(-1)?.body).toEqual({ digest: "t1" });
    await user.click(dialog.getByRole("button", { name: "Undo" }));
    expect(await dialog.findByText("Undone. The files are as they were.")).toBeInTheDocument();
  });

  it("says that the files are being written, and offers nothing until then", async () => {
    server.use(http.get(`${B}/knowledge/tidy/:id`, () => HttpResponse.json({ ...ready, change_id: uid(30, 2) })));
    renderApp(`/knowledge?workspace=${WS}&tidy=${base.id}`);
    const dialog = within(await screen.findByRole("dialog"));
    expect(await dialog.findByText(/The files are being written/)).toBeInTheDocument();
    expect(dialog.queryByRole("button", { name: /Apply|Discard|Undo/ })).not.toBeInTheDocument();
  });
  it("offers Undo when the machine did not say whether it finished", async () => {
    const user = userEvent.setup();
    let undone = "";
    server.use(
      http.get(`${B}/knowledge/tidy/:id`, () => HttpResponse.json({ ...ready, status: "FAILED", unsure: true, change_id: uid(30, 2), error: "The machine did not answer. Is its collector up to date?" })),
      http.post(`${B}/knowledge/changes/:id/undo`, ({ params }) => { undone = String(params.id); return HttpResponse.json(change({ status: "FAILED", unsure: true, undoing: true })); }),
    );
    renderApp(`/knowledge?workspace=${WS}&tidy=${base.id}`);
    const dialog = within(await screen.findByRole("dialog"));
    expect(await dialog.findByText("The machine did not say whether it finished.")).toBeInTheDocument();
    await user.click(dialog.getByRole("button", { name: "Undo" }));
    expect(await dialog.findByText("Undo asked. It happens when the machine answers.")).toBeInTheDocument();
    expect(dialog.queryByRole("button", { name: "Undo" })).not.toBeInTheDocument();
    expect(undone).toBe(uid(30, 2));
  });
  it("does not call a difference that was thrown away unchanged", async () => {
    server.use(http.get(`${B}/knowledge/tidy/:id`, () => HttpResponse.json({ ...ready, status: "APPLIED", proposal: { ...ready.proposal, changes: [{ path: "guide.md", before: null, action: "modify", diff: "", truncated: true }] } })));
    renderApp(`/knowledge?workspace=${WS}&tidy=${base.id}`);
    expect(await screen.findByText("The difference is no longer kept.")).toBeInTheDocument();
    expect(screen.queryByText("The text stays the same.")).not.toBeInTheDocument();
  });
});

describe("history of a change that is not settled", () => {
  it("offers Undo for an unsure failure and waits while the machine is at work", async () => {
    changes = [change({ status: "FAILED", unsure: true, name: "unsure.zip" }), change({ id: uid(30, 3), status: "APPLYING", name: "writing.zip" }), change({ id: uid(30, 4), undoing: true, name: "back.zip" })];
    open();
    const history = within(await screen.findByRole("region", { name: "History of changes" }));
    expect(await history.findByText("unsure.zip")).toBeInTheDocument();
    expect(history.getByText("Being written")).toBeInTheDocument();
    expect(history.getByText("Being undone")).toBeInTheDocument();
    expect(history.getAllByRole("button", { name: "Undo" })).toHaveLength(1);
  });
});
