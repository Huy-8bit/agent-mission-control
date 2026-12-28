import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, beforeAll, expect, it, vi } from "vitest";
import { tr } from "@/lib/i18n";
import { mockServer, renderApp } from "../render";

// The language is read once, when the modules load, so it is chosen before the imports.
vi.hoisted(() => localStorage.setItem("amc.lang", "vi"));

const { server } = mockServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterAll(() => server.close());

it("speaks Vietnamese from the button to the history", async () => {
  const user = userEvent.setup();
  renderApp("/settings/machines");
  const here = within(await screen.findByRole("group", { name: "Nguồn điện của workstation" }));
  await user.click(await here.findByRole("button", { name: "Tắt máy: workstation" }));
  const dialog = within(screen.getByRole("alertdialog", { name: "Tắt máy workstation?" }));
  expect(await dialog.findByText("Các task này sẽ bị ngắt:")).toBeInTheDocument();
  expect(dialog.getByText(/không bật lại được máy/)).toBeInTheDocument();
  await user.click(dialog.getByRole("button", { name: "Tắt máy workstation" }));
  const banner = within(await screen.findByRole("region", { name: "Lệnh nguồn điện" }));
  expect(banner.getByText(/workstation sẽ tắt sau \d+ giây/)).toBeInTheDocument();
  await user.click(banner.getByRole("button", { name: "Huỷ lệnh Tắt máy của workstation" }));
  expect(await banner.findByText("workstation: Tắt máy. Đã huỷ, không có gì được thực hiện")).toBeInTheDocument();
  expect(tr("Other tasks run on this machine now. Look again and confirm once more.")).toMatch(/xác nhận lần nữa/);
  expect(tr("The system refused the command: exit 1")).toBe("Hệ điều hành từ chối lệnh: exit 1");
});
