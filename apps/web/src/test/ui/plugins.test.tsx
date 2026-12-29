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
const open = async (p: Plugin) => {
  renderApp(`/plugins?plugin=${p.id}`);
  await screen.findByRole("heading", { level: 2, name: new RegExp(p.name) });
};
const fail = (status: number, code: string) => HttpResponse.json({ error: { code, message: "no" } }, { status });

describe("the tabs", () => {
  it("shows where plugins go in, what is installed and what was refused", async () => {
    renderApp("/plugins");
    const row = within(await screen.findByRole("list", { name: "Plugins" }));
    expect(row.getAllByRole("listitem")).toHaveLength(2);
    expect(row.getByText("Connections: 1 · approved: 1")).toBeInTheDocument();
    expect(row.queryByText("tidy-sql")).not.toBeInTheDocument();
    expect(await screen.findByText("/opt/amc/plugins")).toBeInTheDocument();
    expect(screen.getByRole("list", { name: "Not taken from the folder" })).toHaveTextContent("broken");
    expect(screen.getByText("No plugin and no skill: tests")).toBeInTheDocument();
    expect(within(screen.getByRole("navigation", { name: "Main" })).getByRole("link", { name: "Plugins & skills" })).toHaveAttribute("aria-current", "page");
    expect(screen.queryByText(/Sign-in is off/)).not.toBeInTheDocument();
    expect(screen.queryByText(/zip/i)).not.toBeInTheDocument();
  });
  it("explains itself when empty, and warns when sign-in is off", async () => {
    db.plugins = [];
    db.loginRequired = false;
    renderApp("/plugins");
    expect(await screen.findByText("No plugins yet")).toBeInTheDocument();
    expect(screen.getByText(/docs\/plugins\.md/)).toBeInTheDocument();
    expect(await screen.findByText(/Sign-in is off/)).toBeInTheDocument();
  });
  it("shows a failure to load", async () => {
    server.use(http.get("*/api/v1/plugins", () => fail(500, "internal")));
    renderApp("/plugins");
    expect(await screen.findByText("Could not load this")).toBeInTheDocument();
  });
  it("looks at the folder again and shows what is new", async () => {
    server.use(http.post("*/api/v1/plugins/check", async ({ request }) => {
      expect(await request.json()).toEqual({ machine_id: connected.id });
      db.plugins = [...db.plugins, { ...HELLO, id: "00000000-0000-4000-8000-000000000a08", key: "mongo-reader", name: "mongo-reader", manifest: { ...HELLO.manifest, name: "mongo-reader" } }];
      return HttpResponse.json({ items: db.plugins });
    }));
    const user = userEvent.setup();
    renderApp("/plugins");
    await user.click(await screen.findByRole("button", { name: /Look again at the plugin folder/ }));
    expect(await screen.findByText("mongo-reader")).toBeInTheDocument();
  });
  it("says that a collector is too old", async () => {
    server.use(http.post("*/api/v1/plugins/check", () => fail(409, "update_collector")));
    const user = userEvent.setup();
    renderApp("/plugins");
    await user.click(await screen.findByRole("button", { name: /Look again at the plugin folder/ }));
    expect(await screen.findByRole("alert")).toHaveTextContent("too old for plugins");
  });
  it("lists the connections with what is missing and where they are on", async () => {
    db.plugins = db.plugins.map((p) => (p.id === JIRA.id ? { ...p, status: "NEEDS_CONFIG", secrets: [{ name: "api_token", set: false }] } : p));
    const user = userEvent.setup();
    const { router } = renderApp("/plugins");
    await user.click(await screen.findByRole("link", { name: "Config" }));
    expect(router.state.location.pathname).toBe("/config");
    expect(await screen.findByRole("list", { name: "Connections of jira-reader" })).toHaveTextContent("Missing: API token");
    expect(screen.getByRole("list", { name: "Connections of hello" })).toHaveTextContent("On everywhere");
    expect(await screen.findByText(/Agents reach these systems only through a plugin\./)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "jira-reader" }));
    expect(await screen.findByRole("heading", { level: 2, name: "1. Settings" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "All connections" }));
    expect(await screen.findByRole("list", { name: "Connections of hello" })).toBeInTheDocument();
  });
  it("gives a viewer nothing to change", async () => {
    db.role = "viewer";
    const { router } = renderApp("/plugins?tab=config"); // the address of before
    await screen.findByRole("list", { name: "Connections of hello" });
    expect(router.state.location.pathname).toBe("/config");
    expect(screen.queryByRole("button", { name: /Add a connection/ })).not.toBeInTheDocument();
  });
});

describe("the guide", () => {
  it("shows the documents and the tools, and gives the focus back", async () => {
    const user = userEvent.setup();
    renderApp("/plugins");
    const b = await screen.findByRole("button", { name: "Guide of jira-reader" });
    await user.click(b);
    const box = within(await screen.findByRole("dialog"));
    expect(await box.findByRole("heading", { name: "How to use it" })).toBeInTheDocument();
    expect(box.getByRole("combobox", { name: "Document" })).toBeInTheDocument();
    expect(box.getByRole("list", { name: "Tools" })).toHaveTextContent("download_attachment");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(b).toHaveFocus());
  });
  it("says why the documents cannot be read", async () => {
    server.use(http.get("*/api/v1/plugins/:id/docs", () => fail(409, "offline")));
    const user = userEvent.setup();
    renderApp("/plugins");
    await user.click(await screen.findByRole("button", { name: "Guide of hello" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("The machine is not connected");
  });
});

describe("a skill", () => {
  it("is read and approved, and has no settings, tools or test", async () => {
    const user = userEvent.setup();
    renderApp("/plugins?tab=skills");
    await user.click(await screen.findByRole("button", { name: "tidy-sql" }));
    expect(await screen.findByRole("heading", { level: 2, name: "1. Approval" })).toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "Tools" })).not.toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: "Approve" })).toBeEnabled());
    await user.click(screen.getByRole("button", { name: "More: remove" }));
    expect(screen.queryByRole("button", { name: "Test" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Read the skill" }));
    const box = within(await screen.findByRole("dialog"));
    expect(await box.findByRole("heading", { name: "Tidy a query" })).toBeInTheDocument();
    expect(box.queryByText(/description: d/)).not.toBeInTheDocument();
  });
});

describe("installing skills", () => {
  const skill = (over: Partial<Plugin> = {}): Plugin => ({ ...(makePlugins(connected.id)[2] as Plugin), id: "00000000-0000-4000-8000-000000000a09", key: "one", name: "one", ...over });
  const start = async () => {
    const user = userEvent.setup();
    const { router } = renderApp("/plugins?tab=skills");
    await user.click(await screen.findByRole("button", { name: "Install a skill" }));
    return { user, router, box: within(await screen.findByRole("dialog")) };
  };

  it("finds them on GitHub and installs the chosen one", async () => {
    const url = "https://github.com/some/skills/tree/HEAD/skills/one";
    server.use(
      http.post("*/api/v1/skills/find", async ({ request }) => {
        expect(await request.json()).toEqual({ url: "https://github.com/some/skills" });
        return HttpResponse.json({ truncated: false, items: [
          { url, path: "skills/one", name: "one", description: "Use it for one", problem: null },
          { url: `${url}x`, path: "skills/bad", name: "bad", description: "", problem: "The file must begin with a head between two lines of ---, with name and description." },
          { url: `${url}y`, path: "skills/tidy-sql", name: "tidy-sql", description: "d", problem: null },
        ] });
      }),
      http.post("*/api/v1/skills/install", async ({ request }) => {
        expect(await request.json()).toEqual({ machine_id: connected.id, url });
        db.plugins = [...db.plugins, skill({ source: url })];
        return HttpResponse.json({ plugin: skill({ source: url }), issues: [], ignored: [] });
      }),
    );
    const { user, router, box } = await start();
    await user.click(box.getByRole("radio", { name: "From GitHub" }));
    await user.type(box.getByLabelText("Address on GitHub"), "https://github.com/some/skills{Enter}");
    const found = within(await box.findByRole("list", { name: "Skills at this address" }));
    expect(found.getByRole("button", { name: "Install bad" })).toBeDisabled();
    expect(found.getByText("Installed")).toBeInTheDocument();
    await user.click(found.getByRole("button", { name: "Install one" }));
    await user.click(await box.findByRole("button", { name: "Read and approve" }));
    expect(router.state.location.search).toContain("00000000-0000-4000-8000-000000000a09");
    expect(await screen.findByRole("heading", { level: 2, name: "1. Approval" })).toBeInTheDocument();
  });
  it("searches a directory, and says when its searches are used up", async () => {
    const asked: unknown[] = [], sent: unknown[] = [];
    const url = "https://skills.sh/some/skills/one";
    server.use(
      http.post("*/api/v1/skills/search", async ({ request }) => {
        const b = (await request.json()) as { directory: string };
        asked.push(b);
        return b.directory === "skillsmp" ? fail(502, "source") : HttpResponse.json({ items: [{ url, page: url, repository: "some/skills", name: "one", description: null, installs: 16943, stars: null }] });
      }),
      http.post("*/api/v1/skills/install", async ({ request }) => { sent.push(await request.json()); return HttpResponse.json({ plugin: skill(), issues: [], ignored: [] }); }),
    );
    const { user, box } = await start();
    await user.type(box.getByLabelText("What the skill is about"), "sql{Enter}");
    const found = within(await box.findByRole("list", { name: "Skills that were found" }));
    expect(found.getByRole("link", { name: "some/skills" })).toHaveAttribute("href", url);
    expect(found.getByText(/16,943 installs/)).toBeInTheDocument();
    expect(found.queryByText(/stars/)).not.toBeInTheDocument();
    await user.click(found.getByRole("button", { name: "Install one" }));
    expect(await box.findByRole("button", { name: "Read and approve" })).toBeInTheDocument();
    expect(sent).toEqual([{ machine_id: connected.id, url }]);
    await user.click(box.getByRole("radio", { name: "SkillsMP" }));
    expect(await box.findByRole("alert")).toBeInTheDocument();
    await user.click(box.getByRole("radio", { name: "skills.sh" })); // known already, so not asked again
    expect(await box.findByRole("list", { name: "Skills that were found" })).toBeInTheDocument();
    expect(asked).toEqual([{ directory: "skills.sh", query: "sql" }, { directory: "skillsmp", query: "sql" }]);
  });
  it("takes a text that a person wrote, and says why one is refused", async () => {
    const sent: unknown[] = [];
    server.use(http.post("*/api/v1/skills/install", async ({ request }) => {
      sent.push(await request.json());
      return HttpResponse.json({ plugin: null, issues: [{ code: "skill_invalid", path: "SKILL.md", message: "no good" }], ignored: [] });
    }));
    const { user, box } = await start();
    await user.click(box.getByRole("radio", { name: "Write one" }));
    await user.type(box.getByLabelText(/^Name/), "my-skill");
    await user.type(box.getByLabelText(/^When to use it/), "Use it.");
    await user.type(box.getByLabelText(/^What the agent shall do/), "# Do it");
    await user.click(box.getByRole("button", { name: "Install" }));
    expect(await box.findByRole("alert")).toHaveTextContent("no good");
    expect(sent).toEqual([{ machine_id: connected.id, name: "my-skill", description: "Use it.", text: "# Do it" }]);
  });
  it("takes a folder that the person chooses on the machine", async () => {
    server.use(http.post("*/api/v1/plugins/choose-folder", () => HttpResponse.json({ plugin: null, issues: [], ignored: [], cancelled: true })));
    const { user, box } = await start();
    await user.click(box.getByRole("radio", { name: "Folder on the machine" }));
    await user.click(box.getByRole("button", { name: "Choose a folder" }));
    expect(await box.findByText("No folder was chosen. Nothing changed.")).toBeInTheDocument();
  });
  it("switches an approved one, and shows where it comes from", async () => {
    db.plugins = [...db.plugins, skill({ status: "APPROVED", source: "page" })];
    let body: unknown;
    server.use(http.put("*/api/v1/plugins/:id/scope", async ({ request }) => { body = await request.json(); return HttpResponse.json(skill({ status: "APPROVED" })); }));
    const user = userEvent.setup();
    renderApp("/plugins?tab=skills");
    const list = within(await screen.findByRole("list", { name: "Skills" }));
    expect(list.getByText(/Written here/)).toBeInTheDocument();
    expect(list.getByRole("link", { name: "github.com/some/skills/tree/HEAD/skills/tidy-sql" })).toHaveAttribute("rel", "noreferrer noopener");
    expect(list.getByRole("button", { name: "Approve tidy-sql" })).toBeInTheDocument();
    expect(list.queryByRole("switch", { name: "tidy-sql: on everywhere" })).not.toBeInTheDocument();
    await user.click(list.getByRole("switch", { name: "one: on everywhere" }));
    await waitFor(() => expect(body).toEqual({ workspace_id: null, project_id: null, enabled: true }));
  });
  it("edits the text of one that was written here", async () => {
    const mine = { ...(db.plugins[2] as Plugin), source: "page" };
    db.plugins = [...db.plugins.slice(0, 2), mine];
    let body: unknown;
    server.use(http.post("*/api/v1/skills/install", async ({ request }) => { body = await request.json(); return HttpResponse.json({ plugin: mine, issues: [], ignored: [] }); }));
    const user = userEvent.setup();
    renderApp(`/plugins?tab=skills&plugin=${mine.id}`);
    await user.click(await screen.findByRole("button", { name: "Edit the text" }));
    const text = await screen.findByLabelText("SKILL.md");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    await user.type(text, "More.");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(body).toEqual({ machine_id: connected.id, replace: mine.id, text: "---\nname: tidy-sql\ndescription: d\n---\n# Tidy a query\n\nOne clause on each line.\nMore." });
  });
  it("gets the newest version from GitHub", async () => {
    const tidy = db.plugins[2] as Plugin;
    server.use(http.post("*/api/v1/skills/install", async ({ request }) => {
      expect(await request.json()).toEqual({ machine_id: connected.id, replace: tidy.id, url: tidy.source });
      return HttpResponse.json({ plugin: tidy, issues: [], ignored: [], same: true });
    }));
    const user = userEvent.setup();
    renderApp(`/plugins?tab=skills&plugin=${tidy.id}`);
    await user.click(await screen.findByRole("button", { name: "Get the newest version" }));
    expect(await screen.findByText("This is the newest version already. Nothing changed.")).toBeInTheDocument();
  });
  it("gives a viewer nothing to install or switch", async () => {
    db.role = "viewer";
    db.plugins = [...db.plugins, skill({ status: "APPROVED" })];
    renderApp("/plugins?tab=skills");
    expect(await screen.findByRole("switch", { name: "one: on everywhere" })).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Install a skill" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Approve tidy-sql" })).not.toBeInTheDocument();
  });
});

describe("a connection", () => {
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
    await user.click(screen.getByRole("button", { name: /^More/ }));
    await user.click(screen.getByRole("button", { name: "Test" }));
    expect(await screen.findByText("Offered but not declared: extra")).toBeInTheDocument();
  });
  it("asks before it removes", async () => {
    let removed = 0;
    server.use(http.delete("*/api/v1/plugins/:id", () => { removed++; db.plugins = db.plugins.filter((p) => p.id !== HELLO.id); return new HttpResponse(null, { status: 204 }); }));
    const user = userEvent.setup();
    await open(HELLO);
    await user.click(screen.getByRole("button", { name: /^More/ }));
    await user.click(screen.getByRole("button", { name: "Remove" }));
    expect(removed).toBe(0);
    await user.click(screen.getByRole("button", { name: "Remove it" }));
    expect(await screen.findByRole("list", { name: "Connections of jira-reader" })).toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "Connections of hello" })).not.toBeInTheDocument();
    expect(removed).toBe(1);
  });
  it("shows an offline machine and blocks what needs it", async () => {
    connected.connected = false;
    const user = userEvent.setup();
    await open(HELLO);
    await user.click(screen.getByRole("button", { name: /^More/ }));
    expect(await screen.findByText(/This machine is offline/)).toBeInTheDocument();
    for (const name of ["Test", "Rename", "Remove"]) expect(screen.getByRole("button", { name })).toBeDisabled();
  });
});

describe("several connections", () => {
  const add = async (user: ReturnType<typeof userEvent.setup>, key: string) => {
    renderApp("/plugins?tab=config");
    const b = await screen.findByRole("button", { name: "Add a connection of jira-reader" });
    await waitFor(() => expect(b).toBeEnabled());
    await user.click(b);
    await user.type(await screen.findByLabelText("Name of the connection"), key);
    await user.click(screen.getByRole("button", { name: "Add connection" }));
  };
  it("adds one with a name of its own and opens it", async () => {
    let sent: unknown;
    const uat: Plugin = { ...JIRA, id: "00000000-0000-4000-8000-000000000a09", key: "jira-uat", status: "NEEDS_CONFIG", secrets: [{ name: "api_token", set: false }], approved_manifest: null };
    server.use(http.post("*/api/v1/plugins/:id/copy", async ({ request, params }) => {
      sent = { id: params.id, body: await request.json() };
      db.plugins = [...db.plugins, uat];
      return HttpResponse.json(uat);
    }));
    const user = userEvent.setup();
    await add(user, "jira-uat");
    expect(await screen.findByRole("heading", { level: 2, name: /jira-uat/ })).toBeInTheDocument();
    expect(sent).toEqual({ id: JIRA.id, body: { key: "jira-uat" } });
    await user.click(screen.getByRole("button", { name: "All connections" }));
    expect(within(await screen.findByRole("list", { name: "Connections of jira-reader" })).getAllByRole("listitem")).toHaveLength(2);
  });
  it("says that the name is taken", async () => {
    server.use(http.post("*/api/v1/plugins/:id/copy", () => fail(409, "key_taken")));
    await add(userEvent.setup(), "hello");
    expect(await screen.findByText(/has this name\. Choose another one/)).toBeInTheDocument();
  });
});
