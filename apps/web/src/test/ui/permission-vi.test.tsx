import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, beforeAll, expect, it, vi } from "vitest";
import { statusMeta } from "@/lib/status";
import { mockServer, renderApp } from "../render";
import { uid } from "../fixtures";

// The language is read once, when the modules load, so it is chosen before the imports.
vi.hoisted(() => localStorage.setItem("amc.lang", "vi"));

const { db, server } = mockServer();
// The newest of all, so that it is among the latest five steps.
Object.assign(db.permissionChanges[0] ?? {}, { requested_at: new Date(Date.now() + 60_000).toISOString() });
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterAll(() => server.close());

it("speaks Vietnamese from the button to the history", async () => {
  renderApp(`/tasks/${uid(5, 1)}?tab=overview`);
  await userEvent.click(await screen.findByRole("button", { name: "Đổi quyền" }));
  const dialog = screen.getByRole("dialog", { name: "Đổi quyền của agent" });
  expect(dialog).toHaveAccessibleDescription(/Áp dụng ngay cho agent đang chạy/);
  await userEvent.click(within(dialog).getAllByRole("radio")[1] as HTMLElement);
  expect(within(dialog).getByRole("note")).toHaveTextContent("không phải mức thận trọng nhất");
  await userEvent.keyboard("{Escape}");
  expect(await screen.findByText("Đã áp dụng")).toBeInTheDocument();
  expect(statusMeta("WITHDRAWN").label).toBe("Đã rút lại");
});
