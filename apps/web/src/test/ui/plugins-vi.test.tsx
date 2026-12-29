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

it("lists plugins, connections and skills in Vietnamese", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/plugins");
  expect(await screen.findByText(/Copy thư mục của plugin hoặc skill vào đây/)).toBeInTheDocument();
  expect(await screen.findByText(/Chưa nhận “broken”/)).toBeInTheDocument();
  expect(screen.getByText(/Plugin thiếu \.mcp\.json/)).toBeInTheDocument();
  await user.click(screen.getByRole("tab", { name: /Skill/ }));
  expect(await screen.findByText(/Skill là tài liệu dạy agent/)).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Cài skill" }));
  expect(await screen.findByLabelText("Bạn cần skill về việc gì")).toBeInTheDocument();
  await user.keyboard("{Escape}");
  expect(screen.getByRole("link", { name: "Plugin & Skill" })).toBeInTheDocument();
  await user.click(screen.getByRole("link", { name: "Config" }));
  expect(router.state.location.pathname).toBe("/config");
  expect(await screen.findByText("Bật ở mọi nơi")).toBeInTheDocument();
  expect(screen.getByText("Chờ duyệt")).toBeInTheDocument();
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
  renderApp(`/plugins?plugin=${jira.id}`);
  expect(await screen.findByText(/Các cấu hình sau chưa có giá trị: api_token/)).toBeInTheDocument();
  expect(screen.getAllByText("Mặc định: Không").length).toBeGreaterThan(0);
  expect(document.body).not.toHaveTextContent("Mặc định: false");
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
