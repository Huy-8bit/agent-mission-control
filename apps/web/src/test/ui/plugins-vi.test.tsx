import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterAll, afterEach, beforeAll, expect, it, vi } from "vitest";
import { Ask } from "@/features/assistant/answers";
import type { Plugin } from "@/api/plugins";
import { makeApproval, uid } from "../fixtures";
import { mockServer, renderApp, renderUi } from "../render";

// The language is read once, when the modules load, so it is chosen before the imports.
vi.hoisted(() => localStorage.setItem("amc.lang", "vi"));

const { db, server } = mockServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => server.resetHandlers());
afterAll(() => server.close());

it("lists plugins in Vietnamese", async () => {
  renderApp("/plugins");
  expect(await screen.findByText("Chờ duyệt")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Thêm plugin" })).toBeInTheDocument();
  expect(screen.getByText("Bật ở mọi nơi")).toBeInTheDocument();
});

it("shows which plugin the assistant wants to switch, and where", async () => {
  const hello = db.plugins.find((p) => p.key === "hello");
  renderUi(<Ask a={makeApproval({ id: uid(10, 97), tool_name: "mcp__mission-control__set_plugin", input: { plugin_id: hello?.id, enabled: false } })} />);
  const card = within(screen.getByRole("article", { name: "Bật hoặc tắt một plugin" }));
  expect(await card.findByText("hello")).toBeInTheDocument();
  expect(card.getByText("Mọi nơi")).toBeInTheDocument();
  expect(card.getByText("Tắt")).toBeInTheDocument();
  expect(card.getByText("Đã duyệt")).toBeInTheDocument();
});

it("leaves nothing of a plugin in English", async () => {
  const jira = db.plugins.find((p) => p.key === "jira-reader") as Plugin;
  jira.status = "NEEDS_CONFIG";
  jira.reason = "These settings have no value: api_token";
  jira.manifest = { ...jira.manifest, user_config: [...jira.manifest.user_config, { name: "gateway", type: "boolean", title: "Gateway", description: "", required: false, sensitive: false, default: false }] };
  server.use(http.post("*/api/v1/plugins/imports", () => HttpResponse.json({ plugin: null, ignored: [], issues: [
    { code: "manifest_missing", path: ".claude-plugin/plugin.json", message: "The plugin has no .claude-plugin/plugin.json. Add it, or choose the folder that holds it." }] })));
  const user = userEvent.setup();
  renderApp(`/plugins?plugin=${jira.id}`);
  expect(await screen.findByText(/Các cấu hình sau chưa có giá trị: api_token/)).toBeInTheDocument();
  expect(screen.getAllByText("Mặc định: Không").length).toBeGreaterThan(0);
  expect(document.body).not.toHaveTextContent("Mặc định: false");
  const update = screen.getByRole("button", { name: "Cập nhật" });
  await waitFor(() => expect(update).toBeEnabled());
  await user.click(update);
  const send = screen.getByRole("button", { name: "Tải file zip lên" });
  await waitFor(() => expect(send).toBeEnabled());
  await user.upload(screen.getByLabelText("File zip của plugin"), new File(["PK"], "p.zip", { type: "application/zip" }));
  expect(await screen.findByText("Plugin thiếu .claude-plugin/plugin.json. Hãy thêm file này, hoặc chọn đúng thư mục chứa nó.")).toBeInTheDocument();
});

it("names the button of the window as the window does", async () => {
  const jira = db.plugins.find((p) => p.key === "jira-reader") as Plugin;
  jira.status = "PENDING";
  server.use(http.post("*/api/v1/plugins/:id/approve", () => HttpResponse.json({ error: { code: "declined", message: "no" } }, { status: 409 })));
  const user = userEvent.setup();
  renderApp(`/plugins?plugin=${jira.id}`);
  const b = await screen.findByRole("button", { name: "Duyệt" });
  await waitFor(() => expect(b).toBeEnabled());
  await user.click(b);
  expect(await screen.findByRole("alert")).toHaveTextContent("bấm “Cho phép plugin”");
});
