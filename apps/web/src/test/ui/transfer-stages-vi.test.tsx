import { expect, it, vi } from "vitest";
import { valueText } from "@/features/transfer/words";
import { tr } from "@/lib/i18n";

// The language is read once, when the modules load, so it is chosen before the imports.
vi.hoisted(() => localStorage.setItem("amc.lang", "vi"));

it("translates the labels of the steps, not the names that come from the file", () => {
  const value = "1. Model (build)\n   Role: nothing\n   Waits for: nothing\n   Model: that of the role\n   Effort: high\n   A person approves the result: Yes\n   Its agent must say that it passes: No";
  expect(valueText({ item: "workflow:w", what: "stages", detail: null, value })).toBe("1. Model (build)\n   Vai trò: nothing\n   Chờ bước nào: không bước nào\n   Model: theo vai trò\n   Mức suy nghĩ: high\n   Người duyệt kết quả: Có\n   Agent của bước phải xác nhận đạt: Không");
});

it("translates what the server says about knowledge, the narrow sentence first", () => {
  expect(tr("The machine refused: notes.md was changed after this; nothing was undone")).toBe("Máy từ chối: notes.md đã được sửa sau đó; chưa hoàn tác gì");
  expect(tr("This upload is refused: the zip was refused: \"a\" is a link or another special file")).toBe("Không nhận tệp tải lên: \"a\" là liên kết hoặc tệp đặc biệt");
  expect(tr("This source cannot be tidied: there is no document to tidy.")).toBe("Không sắp xếp được nguồn này: không có tài liệu nào để sắp xếp.");
});
