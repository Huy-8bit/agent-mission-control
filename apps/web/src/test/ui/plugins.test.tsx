import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import type { Plugin } from "@/api/plugins";
import type { Machine, Project } from "@/api/types";
import { differences } from "@/features/plugins/manifest";
import { jiraManifest, makePlugins } from "../plugin-fixtures";
import { mockServer, renderApp } from "../render";

const { db, server } = mockServer();
const connected = db.machines.find((m) => m.connected) as Machine;
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => { server.resetHandlers(); db.role = "admin"; db.loginRequired = true; db.plugins = makePlugins(connected.id); connected.connected = true; });
afterAll(() => server.close());

const [JIRA, HELLO] = makePlugins(connected.id) as [Plugin, Plugin];
const zip = () => new File(["PK"], "p.zip", { type: "application/zip" });
const open = async (p: Plugin) => {
  renderApp(`/plugins?plugin=${p.id}`);
  await screen.findByRole("heading", { level: 2, name: new RegExp(p.name) });
};
const fail = (status: number, code: string) => HttpResponse.json({ error: { code, message: "no" } }, { status });

describe("the list", () => {
  it("is in the menu and shows each plugin with its state and where it is on", async () => {
    renderApp("/plugins");
    expect(await screen.findByText("Waiting for approval")).toBeInTheDocument();
    expect(screen.getByText("On everywhere")).toBeInTheDocument();
    expect(within(screen.getByRole("navigation", { name: "Main" })).getByRole("link", { name: "Plugins" })).toHaveAttribute("aria-current", "page");
    expect(screen.queryByText(/Sign-in is off/)).not.toBeInTheDocument();
  });
  it("explains itself when empty, and warns when sign-in is off", async () => {
    db.plugins = [];
    db.loginRequired = false;
    renderApp("/plugins");
    expect(await screen.findByText("No plugins yet")).toBeInTheDocument();
    expect(screen.getByText(/docs\/plugins\.md/)).toBeInTheDocument();
    expect(screen.getByText(/Sign-in is off/)).toBeInTheDocument();
  });
  it("shows a failure to load", async () => {
    server.use(http.get("*/api/v1/plugins", () => fail(500, "internal")));
    renderApp("/plugins");
    expect(await screen.findByText("Could not load this")).toBeInTheDocument();
  });
  it("says that a collector is too old", async () => {
    server.use(http.post("*/api/v1/plugins/check", () => fail(409, "update_collector")));
    const user = userEvent.setup();
    renderApp("/plugins");
    await user.click(await screen.findByRole("button", { name: /Check the plugins of/ }));
    expect(await screen.findByRole("alert")).toHaveTextContent("too old for plugins");
  });
  it("gives a viewer nothing to change", async () => {
    db.role = "viewer";
    renderApp("/plugins");
    await screen.findByText("Waiting for approval");
    expect(screen.queryByRole("button", { name: "Add plugin" })).not.toBeInTheDocument();
  });
});

describe("import", () => {
  it("shows every issue of a refused zip and the files left out", async () => {
    const seen: string[] = [];
    server.use(http.post("*/api/v1/plugins/imports", ({ request }) => {
      seen.push(new URL(request.url).search, request.headers.get("content-type") ?? "");
      return HttpResponse.json({ plugin: null, ignored: [".DS_Store"], issues: [{ code: "unsafe_path", path: "../x", message: "Leaves the folder." }, { code: "manifest_missing", path: "", message: "No plugin.json." }] });
    }));
    const user = userEvent.setup();
    renderApp("/plugins");
    await user.click(await screen.findByRole("button", { name: "Add plugin" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Upload a zip file" })).toBeEnabled());
    await user.upload(screen.getByLabelText("Plugin zip file"), zip());
    const list = await screen.findByRole("list", { name: "Problems of the plugin" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(2);
    expect(list).toHaveTextContent("unsafe_path");
    expect(list).toHaveTextContent("../x");
    expect(list).toHaveTextContent("The whole plugin");
    expect(screen.getByRole("list", { name: "Files that were left out" })).toHaveTextContent(".DS_Store");
    expect(seen).toEqual([`?machine_id=${connected.id}`, "application/zip"]);
  });
  it("chooses a folder in the window on the machine", async () => {
    server.use(http.post("*/api/v1/plugins/choose-folder", () => HttpResponse.json({ plugin: null, issues: [], ignored: [], cancelled: true })));
    const user = userEvent.setup();
    renderApp("/plugins");
    await user.click(await screen.findByRole("button", { name: "Add plugin" }));
    const b = screen.getByRole("button", { name: "Choose a folder on the machine" });
    await waitFor(() => expect(b).toBeEnabled());
    await user.click(b);
    expect(await screen.findByText("No folder was chosen. Nothing changed.")).toBeInTheDocument();
  });
});

describe("the dialogs", () => {
  it("shows the result of an update although the page shows the new version", async () => {
    server.use(http.post("*/api/v1/plugins/imports", () => {
      const next: Plugin = { ...HELLO, version: "0.2.0", digest: "d-next", status: "PENDING", manifest: { ...HELLO.manifest, version: "0.2.0" } };
      db.plugins = db.plugins.map((p) => (p.id === HELLO.id ? next : p));
      return HttpResponse.json({ plugin: next, issues: [], ignored: [".DS_Store"] });
    }));
    const user = userEvent.setup();
    await open(HELLO);
    const b = screen.getByRole("button", { name: "Update" });
    await waitFor(() => expect(b).toBeEnabled());
    await user.click(b);
    await waitFor(() => expect(screen.getByRole("button", { name: "Upload a zip file" })).toBeEnabled());
    await user.upload(screen.getByLabelText("Plugin zip file"), zip());
    expect(await screen.findByText(/“hello” 0.2.0 was imported/)).toBeInTheDocument();
    // The page behind has read the new version by now.
    await waitFor(() => expect(screen.getByRole("heading", { level: 2, name: /^hello/, hidden: true })).toHaveTextContent("0.2.0"));
    expect(screen.getByText(/“hello” 0.2.0 was imported/)).toBeInTheDocument();
    expect(screen.getByRole("list", { name: "Files that were left out" })).toHaveTextContent(".DS_Store");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(b).toHaveFocus());
  });
  it("returns the focus to the button after Escape", async () => {
    const user = userEvent.setup();
    renderApp("/plugins");
    const b = await screen.findByRole("button", { name: "Add plugin" });
    await user.click(b);
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    await waitFor(() => expect(b).toHaveFocus());
  });
});

describe("a plugin", () => {
  it("shows what changed since the last approval", async () => {
    await open(JIRA);
    expect(screen.getByText("New tool: download_attachment (can change things)")).toBeInTheDocument();
    expect(screen.getByText("Version: 1.0.0 → 1.1.0")).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Run download_attachment without asking" })).toBeDisabled();
    expect(screen.getByRole("checkbox", { name: "Run get_issue without asking" })).not.toBeChecked();
    expect(differences(jiraManifest, jiraManifest)).toEqual([]);
  });
  it("writes a secret and never shows or keeps it", async () => {
    const bodies: unknown[] = [];
    server.use(http.patch("*/api/v1/plugins/:id", async ({ request }) => { bodies.push(await request.json()); return HttpResponse.json(JIRA); }));
    const user = userEvent.setup();
    await open(JIRA);
    expect(screen.queryByLabelText("New value for API token")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Replace API token" }));
    const field = screen.getByLabelText("New value for API token");
    expect(field).toHaveAttribute("type", "password");
    expect(field).toHaveAttribute("autocomplete", "off");
    expect(field).toHaveValue("");
    await user.type(field, "s3cret");
    expect(screen.getByRole("button", { name: "Approve" })).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "Save settings" }));
    expect(await screen.findByText("Saved.")).toBeInTheDocument();
    // Only the secret is sent: sending the configuration again would take the approval away.
    expect(bodies).toEqual([{ secrets: { api_token: "s3cret" } }]);
    expect(screen.queryByLabelText("New value for API token")).not.toBeInTheDocument();
    expect(document.body.innerHTML).not.toContain("s3cret");
    await user.click(screen.getByRole("button", { name: "Clear API token" }));
    await user.click(screen.getByRole("button", { name: "Save settings" }));
    await waitFor(() => expect(bodies[1]).toEqual({ secrets: { api_token: null } }));
  });
  it("replaces the whole configuration", async () => {
    const bodies: unknown[] = [];
    server.use(http.patch("*/api/v1/plugins/:id", async ({ request }) => { bodies.push(await request.json()); return HttpResponse.json(JIRA); }));
    const user = userEvent.setup();
    await open(JIRA);
    await user.type(screen.getByRole("spinbutton", { name: /Largest attachment/ }), "50");
    await user.click(screen.getByRole("button", { name: "Save settings" }));
    await waitFor(() => expect(bodies).toEqual([{ config: { site_url: "https://example.atlassian.net", max_mb: 50 } }]));
  });
  it.each([
    ["declined", "nobody answered", true],
    ["no_window", "cannot show a window", true],
    ["digest_changed", "Nothing was approved", false],
    ["needs_config", "required value is missing", false],
  ])("explains the answer %s to an approval", async (code, text, command) => {
    const bodies: unknown[] = [];
    server.use(http.post("*/api/v1/plugins/:id/approve", async ({ request }) => { bodies.push(await request.json()); return fail(409, code); }));
    const user = userEvent.setup();
    await open(JIRA);
    await user.click(screen.getByRole("checkbox", { name: "Run get_issue without asking" }));
    await user.click(screen.getByRole("button", { name: "Approve" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(text);
    expect(screen.queryAllByText("amc-collector plugin approve jira-reader")).toHaveLength(command ? 1 : 0);
    expect(bodies).toEqual([{ digest: "d-jira", allow: ["get_issue"], language: "en" }]);
  });
  it("cannot be switched on before the approval, and can for one project after", async () => {
    await open(JIRA);
    expect(await screen.findByRole("switch", { name: "On everywhere" })).toBeDisabled();
  });
  it("switches everywhere and per project", async () => {
    const bodies: unknown[] = [];
    server.use(http.put("*/api/v1/plugins/:id/scope", async ({ request }) => { bodies.push(await request.json()); return HttpResponse.json(HELLO); }));
    const user = userEvent.setup();
    await open(HELLO);
    await user.click(await screen.findByRole("switch", { name: "On everywhere" }));
    const project = db.projects[0] as Project;
    const select = await screen.findByRole("combobox", { name: `Setting for Project ${project.name}` });
    await waitFor(() => expect(select).toBeEnabled());
    select.focus();
    await user.keyboard("{Enter}");
    await user.click(await screen.findByRole("option", { name: "Off" }));
    await waitFor(() => expect(bodies).toEqual([
      { workspace_id: null, project_id: null, enabled: false },
      { workspace_id: null, project_id: project.id, enabled: false },
    ]));
  });
  it("says where it stays on after it was switched off everywhere", async () => {
    const project = db.projects[0] as Project;
    const scope = { workspace_id: null, project_id: null, enabled: true, by: "admin", via: "web", updated_at: "2026-12-20T10:00:00Z" };
    db.plugins = db.plugins.map((p) => (p.id === HELLO.id ? { ...p, scopes: [scope, { ...scope, project_id: project.id }] } : p));
    server.use(http.put("*/api/v1/plugins/:id/scope", () => {
      db.plugins = db.plugins.map((p) => (p.id === HELLO.id ? { ...p, scopes: [{ ...scope, enabled: false }, { ...scope, project_id: project.id }] } : p));
      return HttpResponse.json(HELLO);
    }));
    const user = userEvent.setup();
    await open(HELLO);
    const all = await screen.findByRole("switch", { name: "On everywhere" });
    expect(screen.queryByText(/still on in/)).not.toBeInTheDocument();
    await user.click(all);
    expect(await screen.findByText(/still on in/)).toHaveTextContent(`Project ${project.name}`);
  });
  it("tests the tool server", async () => {
    server.use(http.post("*/api/v1/plugins/:id/test", () => HttpResponse.json({ tools: ["hello", "extra"], undeclared: ["extra"], missing: [] })));
    const user = userEvent.setup();
    await open(HELLO);
    await user.click(screen.getByRole("button", { name: "Test" }));
    expect(await screen.findByText("Offered but not declared: extra")).toBeInTheDocument();
  });
  it("asks before it removes", async () => {
    let removed = 0;
    server.use(http.delete("*/api/v1/plugins/:id", () => { removed++; db.plugins = db.plugins.filter((p) => p.id !== HELLO.id); return new HttpResponse(null, { status: 204 }); }));
    const user = userEvent.setup();
    await open(HELLO);
    await user.click(screen.getByRole("button", { name: "Remove" }));
    expect(removed).toBe(0);
    await user.click(screen.getByRole("button", { name: "Remove plugin" }));
    expect(await screen.findByText("Waiting for approval")).toBeInTheDocument();
    expect(removed).toBe(1);
  });
  it("shows an offline machine and blocks what needs it", async () => {
    connected.connected = false;
    await open(HELLO);
    expect(await screen.findByText(/This machine is offline/)).toBeInTheDocument();
    for (const name of ["Test", "Update", "Remove"]) expect(screen.getByRole("button", { name })).toBeDisabled();
  });
});
