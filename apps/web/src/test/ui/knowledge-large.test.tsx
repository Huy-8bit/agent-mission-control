import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it } from "vitest";
import type { Export, Import, Search } from "@/api/knowledge";
import { dropped } from "@/features/knowledge/drop-zone";
import { uid } from "../fixtures";
import { mockServer, renderApp } from "../render";

const { db, server } = mockServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => server.resetHandlers());
afterAll(() => server.close());

const B = "*/api/v1";
const WS = uid(1, 1), PROJECT = uid(12, 1), MACHINE = uid(3, 1), ID = uid(31, 1);
const now = new Date().toISOString();
let asked: URL[];

beforeEach(() => {
  db.role = "admin";
  const p = db.projects.find((x) => x.id === PROJECT);
  if (p) p.knowledge = [{ path: "docs", about: "How the shop works" }];
  asked = [];
  const check = { machine_id: MACHINE, machine_name: "workstation", checked_at: now, status: "ok", kind: "directory", documents: 2, bytes: 900, index: null, outline: [], truncated: false, reason: null, unsearched: 0, searching: false };
  server.use(
    http.get(`${B}/knowledge`, () => HttpResponse.json({ issues: [], scopes: [{ kind: "project", id: PROJECT, workspace_id: WS, name: "Checkout", root: "/work/storefront-web", machine_id: MACHINE, machine_name: "workstation", entries: [{ path: "docs", about: "How the shop works", title: "", group: "", first: false, full_path: "/work/storefront-web/docs", check }] }] })),
    http.get(`${B}/knowledge/changes`, () => HttpResponse.json({ items: [] })),
    http.get(`${B}/knowledge/tidy`, () => HttpResponse.json({ items: [] })),
    http.delete(`${B}/knowledge/imports/:id`, ({ request }) => { asked.push(new URL(request.url)); return new HttpResponse(null, { status: 204 }); }),
    http.delete(`${B}/knowledge/exports/:id`, ({ request }) => { asked.push(new URL(request.url)); return new HttpResponse(null, { status: 204 }); }),
  );
});

const imported = (p: Partial<Import> = {}): Import => ({ id: ID, kind: "files", name: "big.zip", bytes: 9, expires_at: now, from: null, sources: [], files: [{ path: "a.md", bytes: 3, unscanned: false }], excluded: [], files_total: 1, state: "READY", done_files: 0, done_bytes: 0, total_bytes: null, error: null, excluded_total: 0, unscanned_total: 0, ...p });
const exported = (p: Partial<Export> = {}): Export => ({ id: uid(32, 1), name: "shop.zip", bytes: 2048, files: 3, sources: [], excluded: [], unscanned: [], expires_at: now, state: "READY", done_files: 0, done_bytes: 0, total_bytes: null, error: null, excluded_total: 0, unscanned_total: 0, ...p });
const working = { state: "WORKING" as const, done_files: 12, done_bytes: 1024, total_bytes: 4096, files_total: null, excluded_total: null, unscanned_total: null };

async function upload(answer: () => Response) {
  server.use(http.post(`${B}/knowledge/imports`, answer));
  const user = userEvent.setup();
  renderApp(`/knowledge?workspace=${WS}`);
  await user.click(await screen.findByRole("button", { name: "Add documents to Checkout" }));
  const dialog = within(await screen.findByRole("dialog"));
  await user.click(dialog.getByRole("radio", { name: "Upload files" }));
  await user.upload(dialog.getByLabelText("Files to upload"), new File(["# A"], "a.md"));
  await user.click(dialog.getByRole("button", { name: "Look at the files" }));
  return { user, dialog };
}

describe("uploads that take long", () => {
  it("shows the progress and then what was found, with every list in pages", async () => {
    let state = imported(working);
    const rows = (n: number) => Array.from({ length: n }, (_, i) => ({ n: i + 1, path: `left-${i}.bin`, to: null, action: null, reason: "type", detail: null, bytes: null, unscanned: null }));
    server.use(
      http.get(`${B}/knowledge/imports/:id`, () => HttpResponse.json(state)),
      http.get(`${B}/knowledge/imports/:id/files`, ({ request }) => {
        const url = new URL(request.url);
        asked.push(url);
        const after = Number(url.searchParams.get("after"));
        return HttpResponse.json({ items: rows(701).slice(after, after + 500), next: after ? null : 500, total: 701 });
      }),
    );
    const { user, dialog } = await upload(() => HttpResponse.json(state, { status: 202 }));
    expect(await dialog.findByRole("progressbar", { name: "Looking at the files…" })).toHaveAttribute("value", "1024");
    expect(dialog.getByText("12 files · 1.0 KB of 4.0 KB")).toBeInTheDocument();
    state = imported({ files_total: 30000, excluded: rows(200).map((r) => ({ path: r.path, reason: "type" })), excluded_total: 701 });
    const left = within(await dialog.findByRole("region", { name: "Left out" }, { timeout: 3000 }));
    expect(dialog.getByText(/30000 files/)).toBeInTheDocument();
    expect(left.getByText("Showing 200 of 701")).toBeInTheDocument();
    await user.click(left.getByRole("button", { name: "Show more" }));
    expect(await left.findByText("Showing 500 of 701")).toBeInTheDocument();
    await user.click(left.getByRole("button", { name: "Show more" }));
    expect(await left.findByText("left-700.bin")).toBeInTheDocument();
    expect(left.queryByRole("button", { name: "Show more" })).not.toBeInTheDocument();
    expect(asked.map((u) => `${u.searchParams.get("part")}:${u.searchParams.get("after")}`)).toEqual(["excluded:0", "excluded:500"]);
  });
  it("can be cancelled", async () => {
    server.use(http.get(`${B}/knowledge/imports/:id`, () => HttpResponse.json(imported(working))));
    const { user, dialog } = await upload(() => HttpResponse.json(imported(working), { status: 202 }));
    await user.click(await dialog.findByRole("button", { name: "Cancel" }));
    expect(dialog.getByLabelText("Files to upload")).toBeInTheDocument();
    await waitFor(() => expect(asked.map((u) => u.pathname)).toEqual([`/api/v1/knowledge/imports/${ID}`]));
  });
  it("says why the work failed", async () => {
    const { dialog } = await upload(() => HttpResponse.json(imported({ state: "FAILED", error: "The server was stopped while it worked on this. Try it again." }), { status: 202 }));
    expect(await dialog.findByText("The server was stopped while it worked on this. Try it again.")).toBeInTheDocument();
    expect(dialog.getByRole("button", { name: "Choose other files" })).toBeInTheDocument();
  });
  it("says how much space is missing", async () => {
    const { dialog } = await upload(() => HttpResponse.json({ error: { code: "no_space", message: "There is not enough space on the disk of the server.", needed: 3 * 1024 ** 3, free: 1024 ** 2 } }, { status: 507 }));
    expect(await dialog.findByRole("alert")).toHaveTextContent("There is not enough space on the disk of the server. 3.0 GB is needed and 1.0 MB is free.");
    expect(dialog.getByRole("button", { name: "Look at the files" })).toBeInTheDocument();
  });
});

describe("exports", () => {
  async function collect(answer: Export) {
    server.use(http.post(`${B}/knowledge/exports`, () => HttpResponse.json(answer, { status: 202 })));
    const user = userEvent.setup();
    renderApp(`/knowledge?workspace=${WS}`);
    await user.click(await screen.findByRole("button", { name: "Export" }));
    const dialog = within(await screen.findByRole("dialog"));
    await user.click(dialog.getByRole("button", { name: "Collect the files" }));
    return { user, dialog };
  }
  it("waits for the zip and lists all that was not searched", async () => {
    let state = exported(working);
    server.use(
      http.get(`${B}/knowledge/exports/:id`, () => HttpResponse.json(state)),
      http.get(`${B}/knowledge/exports/:id/files`, ({ request }) => {
        expect(new URL(request.url).searchParams.get("unscanned")).toBe("true");
        return HttpResponse.json({ items: ["a.pdf", "b.pdf"].map((path, i) => ({ n: i + 1, path, to: null, action: null, reason: null, detail: null, bytes: 1, unscanned: true })), next: null, total: 2 });
      }),
    );
    const { user, dialog } = await collect(state);
    expect(await dialog.findByRole("progressbar", { name: "Collecting the files…" })).toBeInTheDocument();
    state = exported({ unscanned: ["a.pdf"], unscanned_total: 2 });
    expect(await dialog.findByRole("link", { name: "Download the zip" }, { timeout: 3000 })).toBeInTheDocument();
    const list = within(dialog.getByRole("region", { name: "Not searched for secrets" }));
    await user.click(list.getByRole("button", { name: "Show more" }));
    expect(await list.findByText("b.pdf")).toBeInTheDocument();
  });
  it("stops the work when the dialog is closed, and shows a failure", async () => {
    server.use(http.get(`${B}/knowledge/exports/:id`, () => HttpResponse.json(exported(working))));
    const { user, dialog } = await collect(exported(working));
    await dialog.findByRole("progressbar");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(asked.map((u) => u.pathname)).toEqual([`/api/v1/knowledge/exports/${uid(32, 1)}`]));
    server.use(http.post(`${B}/knowledge/exports`, () => HttpResponse.json(exported({ id: uid(32, 2), state: "FAILED", error: "The export failed: disk." }), { status: 202 })));
    await user.click(screen.getByRole("button", { name: "Export" }));
    const again = within(await screen.findByRole("dialog"));
    await user.click(again.getByRole("button", { name: "Collect the files" }));
    expect(await again.findByText("The export failed: disk.")).toBeInTheDocument();
  });
});

it("takes every file of a large dropped folder", async () => {
  const file = (i: number) => ({ isFile: true, fullPath: `/big/${i}.md`, file: (ok: (f: File) => void) => ok(new File(["x"], `${i}.md`)) });
  let given = 0;
  // As a browser does, the folder is answered in parts of 100.
  const folder = { isFile: false, fullPath: "/big", createReader: () => ({ readEntries: (ok: (l: unknown[]) => void) => { const part = Array.from({ length: Math.min(100, 2500 - given) }, (_, i) => file(given + i)); given += part.length; ok(part); } }) };
  const out = await dropped({ items: [{ webkitGetAsEntry: () => folder }], files: [] } as unknown as DataTransfer);
  expect(out).toHaveLength(2500);
  expect(out.at(-1)?.path).toBe("big/2499.md");
});

describe("search", () => {
  const found = (p: Partial<Search> = {}): Search => ({ hits: [], complete: true, indexing: { done: 5, total: 5 }, skipped: 0, not_searchable: 0, unavailable: [], matched: null, next: null, ...p });
  const hit = (name: string, line: number) => ({ machine_id: MACHINE, path: `/work/storefront-web/docs/${name}`, line, heading: "Refunds", snippet: `the refund rule of ${name}` });
  async function search(user: ReturnType<typeof userEvent.setup>, words: string) {
    const box = within(await screen.findByRole("region", { name: /^Search in the documents of/ }));
    await user.type(box.getByRole("searchbox", { name: "Words to look for" }), words);
    await user.click(box.getByRole("button", { name: "Search" }));
    return box;
  }

  it("says what was not searched, searches further, and opens a hit at its line", async () => {
    const user = userEvent.setup();
    let tries = 0;
    server.use(
      http.get(`${B}/knowledge/search`, ({ request }) => {
        const url = new URL(request.url);
        asked.push(url);
        return HttpResponse.json(url.searchParams.get("cursor")
          ? found({ hits: [hit("b.md", 3)] })
          : found({ hits: [hit("a.md", 120)], complete: false, next: "c1", skipped: 2, not_searchable: 1, matched: "without_accents", indexing: { done: 3, total: 5 }, unavailable: [{ path: "/work/other", machine_id: MACHINE, machine_name: "laptop", reason: "offline" }] }));
      }),
      http.get(`${B}/knowledge/document`, ({ request }) => {
        const url = new URL(request.url);
        asked.push(url);
        if (++tries === 1) return HttpResponse.json({ error: { code: "indexing", message: "This document is new or changed." } }, { status: 409 });
        const from = Number(url.searchParams.get("from_line"));
        return HttpResponse.json({ path: "/work/storefront-web/docs/a.md", name: "a.md", bytes: 9000, sha256: null, mime: "text/plain", text: from === 120 ? "first part" : "second part", truncated: from === 120, excluded: null, from_line: from, total_lines: 900, next_line: from === 120 ? 520 : null });
      }),
      http.get(`${B}/knowledge/toc`, () => HttpResponse.json({ files: [], complete: true, indexing: { done: 0, total: 0 }, skipped: 0, next: null })),
    );
    const { router } = renderApp(`/knowledge?workspace=${WS}`);
    const box = await search(user, "refund");
    expect(await box.findByText("the refund rule of a.md")).toBeInTheDocument();
    expect(box.getByText("line 120")).toBeInTheDocument();
    expect(box.getByText("Files left out because of secrets or links: 2")).toBeInTheDocument();
    expect(box.getByText("Files without text, such as PDF and pictures: 1")).toBeInTheDocument();
    expect(box.getByText("The words were found only without their accents.")).toBeInTheDocument();
    expect(box.getByText("The machine is still reading the files: 3 of 5 are ready.")).toBeInTheDocument();
    expect(box.getByText("/work/other")).toBeInTheDocument();
    expect(asked[0]?.searchParams.get("workspace_id")).toBe(WS);
    await user.click(box.getByRole("button", { name: "Search further" }));
    expect(await box.findByText("the refund rule of b.md")).toBeInTheDocument();
    expect(box.getByText("the refund rule of a.md")).toBeInTheDocument();
    expect(asked[1]?.searchParams.get("cursor")).toBe("c1");

    await user.click(box.getByRole("button", { name: /the refund rule of a.md/ }));
    expect(new URLSearchParams(router.state.location.search).get("line")).toBe("120");
    const dialog = within(await screen.findByRole("dialog"));
    expect(await dialog.findByText("The machine is still looking at this document. It is asked again.")).toBeInTheDocument();
    expect(await dialog.findByText("first part", {}, { timeout: 4000 })).toBeInTheDocument();
    expect(dialog.getByText("From line 120 of 900")).toBeInTheDocument();
    await user.click(dialog.getByRole("button", { name: "Load the next part" }));
    expect(await dialog.findByText(/first part\s+second part/)).toBeInTheDocument();
    expect(asked.at(-1)?.searchParams.get("from_line")).toBe("520");
  }, 15000);

  it("does not say that nothing exists while files are not read yet", async () => {
    const user = userEvent.setup();
    server.use(http.get(`${B}/knowledge/search`, ({ request }) => { asked.push(new URL(request.url)); return HttpResponse.json(found({ complete: false, indexing: { done: 0, total: 40 } })); }));
    renderApp(`/knowledge?workspace=${WS}`);
    const box = await search(user, "refund");
    expect(await box.findByText("Nothing found so far.")).toBeInTheDocument();
    await user.click(box.getByRole("button", { name: "Search again" }));
    await waitFor(() => expect(asked).toHaveLength(2));
  });
});

it("reads a large folder in pages and opens a heading from the table of contents", async () => {
  const user = userEvent.setup();
  const file = (name: string) => ({ name, path: name, kind: "file", bytes: 4, title: "", excluded: null, unsearched: false, searching: false });
  server.use(
    http.get(`${B}/knowledge/folder`, ({ request }) => HttpResponse.json(new URL(request.url).searchParams.get("offset")
      ? { path: "d", entries: [file("z.md")], truncated: false }
      : { path: "d", entries: [file("a.md")], truncated: true, next: 1000 })),
    http.get(`${B}/knowledge/toc`, () => HttpResponse.json({ files: [{ path: "/work/storefront-web/docs/a.md", title: "Guide", size: 4, lines: 80, searchable: true, headings: [{ level: 2, text: "Refunds", line: 42 }], headings_total: 1 }], complete: true, indexing: { done: 1, total: 1 }, skipped: 0, next: null })),
    http.get(`${B}/knowledge/document`, ({ request }) => { asked.push(new URL(request.url)); return HttpResponse.json({ path: "p", name: "a.md", bytes: 4, sha256: null, mime: "text/plain", text: "body", truncated: false, excluded: null }); }),
  );
  renderApp(`/knowledge?workspace=${WS}`);
  await user.click(await screen.findByRole("button", { name: "Look inside docs" }));
  const dialog = within(await screen.findByRole("dialog"));
  await user.click(await dialog.findByRole("button", { name: "Show more" }));
  expect(await dialog.findByRole("button", { name: "z.md" })).toBeInTheDocument();
  expect(dialog.getByRole("button", { name: "a.md" })).toBeInTheDocument();
  await user.click(dialog.getByRole("radio", { name: "Table of contents" }));
  await user.click(await dialog.findByRole("button", { name: "Refunds" }));
  expect(await dialog.findByText("body")).toBeInTheDocument();
  expect(asked.at(-1)?.searchParams.get("from_line")).toBe("42");
});

it("shows what was not searched for secrets, in the source and in its folder", async () => {
  const user = userEvent.setup();
  const check = { machine_id: MACHINE, machine_name: "workstation", checked_at: now, status: "ok", kind: "directory", documents: 9, bytes: 900, index: null, outline: [], truncated: false, reason: "2 files or folders are left out; 3 documents are not searched for secrets completely", unsearched: 4, searching: true };
  const file = (name: string, unsearched: boolean, searching: boolean) => ({ name, path: name, kind: "file", bytes: 4, title: "", excluded: null, unsearched, searching });
  server.use(
    http.get(`${B}/knowledge`, () => HttpResponse.json({ issues: [], scopes: [{ kind: "project", id: PROJECT, workspace_id: WS, name: "Checkout", root: "/work/storefront-web", machine_id: MACHINE, machine_name: "workstation", entries: [{ path: "docs", about: "x", title: "", group: "", first: false, full_path: "/work/storefront-web/docs", check }] }] })),
    http.get(`${B}/knowledge/folder`, () => HttpResponse.json({ path: "d", entries: [file("a.md", false, false), file("b.md", true, true), file("c.pdf", true, false)], truncated: false })),
  );
  renderApp(`/knowledge?workspace=${WS}`);
  expect(await screen.findByText("2 files or folders are left out")).toBeInTheDocument();
  expect(screen.getByText("Not searched for secrets, or not to the end, as with a PDF: 4 documents")).toBeInTheDocument();
  expect(screen.getByText(/The machine is still searching/)).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Look inside docs" }));
  const dialog = within(await screen.findByRole("dialog"));
  expect(await dialog.findByRole("button", { name: /^b\.md/ })).toHaveTextContent("Waits to be searched for secrets");
  expect(dialog.getByRole("button", { name: /^c\.pdf/ })).toHaveTextContent("Not searched for secrets to its end");
  expect(dialog.getByRole("button", { name: "a.md" })).toBeInTheDocument();
});

it("counts the files while an import is being written", async () => {
  const change = { id: uid(30, 1), kind: "import", target: { kind: "project", id: PROJECT }, name: "big.zip", machine_id: MACHINE, folder: "/work/storefront-web/knowledge", status: "APPLYING", unsure: false, undoing: false, files: 40, done_files: 7, created: 0, replaced: 0, deleted: 0, error: null, created_at: now, undone_at: null };
  let began = false, end: () => void = () => undefined;
  server.use(
    http.get(`${B}/knowledge/changes`, () => HttpResponse.json({ items: began ? [change] : [] })),
    http.post(`${B}/knowledge/imports/:id/preview`, () => HttpResponse.json({ digest: "d", folder: change.folder, files: [], files_total: 41, counts: { create: 40, same: 1 }, sources: [], problems: [] })),
    http.post(`${B}/knowledge/imports/:id/apply`, async () => { began = true; await new Promise<void>((r) => { end = r; }); return HttpResponse.json({ change: { ...change, status: "APPLIED", created: 40 } }); }),
  );
  const { user, dialog } = await upload(() => HttpResponse.json(imported({ files_total: 41 }), { status: 201 }));
  await user.click(await dialog.findByRole("button", { name: "Preview" }));
  await user.click(await dialog.findByRole("button", { name: "Import now" }));
  expect(await dialog.findByText("Files to write: 40")).toBeInTheDocument();
  expect(await dialog.findByText("The machine looked at 7 of 40 files.", undefined, { timeout: 3000 })).toBeInTheDocument();
  end();
  expect(await dialog.findByText(/^Imported: 40 new/)).toBeInTheDocument();
});
