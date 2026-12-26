import { describe, expect, it } from "vitest";
import { singular, translate, translateServer } from "@/lib/i18n";
import { vi as dict } from "@/lib/vi";

const files = import.meta.glob("/src/**/*.{ts,tsx}", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
const placeholders = (s: string) => (s.match(/\{\d\}/g) ?? []).sort().join();

describe("Vietnamese", () => {
  it("covers every text of the interface", () => {
    const used = new Set<string>();
    for (const [name, text] of Object.entries(files)) {
      if (name.includes("/test/")) continue;
      for (const m of text.matchAll(/\btx\(\s*("(?:[^"\\]|\\.)*")/g)) used.add(JSON.parse(m[1] as string) as string);
      for (const m of text.matchAll(/\bplural\(.*?, ("[a-z ]+")/g)) used.add(JSON.parse(m[1] as string) as string);
    }
    expect(used.size).toBeGreaterThan(800);
    expect([...used].filter((k) => !Object.hasOwn(dict, k))).toEqual([]);
  });
  it("keeps the placeholders", () => {
    expect(Object.entries(dict).filter(([k, v]) => placeholders(k) !== placeholders(v)).map(([k]) => k)).toEqual([]);
  });
  it("fills in values and falls back to English", () => {
    expect(translate(dict, "Attempt {0} queued", 3)).toBe("Lượt chạy 3 đã vào hàng đợi");
    expect(translate({}, "Attempt {0} queued", 3)).toBe("Attempt 3 queued");
  });
  it("translates what the server says, with or without a final dot, and leaves the rest", () => {
    expect(translateServer("The machine is offline.")).toBe("Máy đang mất kết nối");
    expect(translateServer("Task failed: fix $& {1}")).toBe("Task thất bại: fix $& {1}");
    expect(translateServer("npm test")).toBe("npm test");
  });
});

it("writes one thing in the singular", () => {
  expect(singular("{0} tasks running", ["1"])).toBe("{0} task running");
  expect(singular("{0} active sessions", [1])).toBe("{0} active session");
  expect(singular("{0} things need you", ["1"])).toBe("{0} thing needs you");
  expect(singular("{0} tasks running", ["11"])).toBe("{0} tasks running");
  expect(singular("{0} of {1} steps done", [1, 4])).toBe("{0} of {1} steps done");
});
