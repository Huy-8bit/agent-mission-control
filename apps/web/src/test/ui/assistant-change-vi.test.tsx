import { screen, within } from "@testing-library/react";
import { afterAll, afterEach, beforeAll, expect, it, vi } from "vitest";
import { makeApproval, uid } from "../fixtures";
import { mockServer, renderUi } from "../render";

vi.hoisted(() => localStorage.setItem("amc.lang", "vi"));
const { Ask } = await import("@/features/assistant/answers");

const { db, server } = mockServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => server.resetHandlers());
afterAll(() => server.close());

it("says in Vietnamese what a yes would change", async () => {
  const a = makeApproval({ id: uid(10, 150), tool_name: "mcp__mission-control__delete_workflow", input: {}, risk: null });
  db.previews[a.id] = {
    kind: "delete", target: { type: "workflow", id: null, name: "Release" }, problem: "This workflow is built in, so it stays.", notes: ["The projects that use it lose their default workflow."],
    rows: [{ field: "gate", group: "Review", before: true, after: null }], used_by: [{ type: "project", id: uid(2, 1), name: "Shop" }],
  };
  renderUi(<Ask a={a} />);
  const card = within(screen.getByRole("article", { name: "Xoá quy trình" }));
  expect(await card.findByText("Sẽ xoá")).toBeInTheDocument();
  expect(card.getByRole("heading", { name: "Đang được dùng bởi:" })).toBeInTheDocument();
  expect(card.getByRole("region", { name: "Bước Review" })).toHaveTextContent("Trước");
  expect(card.getByText("Có")).toBeInTheDocument();
  expect(card.getByRole("alert")).toHaveTextContent("Quy trình này có sẵn, nên không xoá được.");
  expect(card.getByText("Các dự án đang dùng nó sẽ mất quy trình mặc định.")).toBeInTheDocument();
});
