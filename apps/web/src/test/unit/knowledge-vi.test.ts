import { expect, it } from "vitest";
import { translate } from "@/lib/i18n";
import { vi as dict } from "@/lib/vi";

// What the server and the collector write about knowledge needs a translation.
const sources = import.meta.glob("../../../../../internal/{server,collector}/knowledge*.go", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
const patterns = Object.keys(dict).filter((k) => k.startsWith("~")).map((k) => new RegExp(`^${k.slice(1).replace(/[.*+?^$()|[\]\\]/g, "\\$&").replace(/\{\d\}/g, "[\\s\\S]*?")}$`));
const known = (t: string) => Object.hasOwn(dict, t) || Object.hasOwn(dict, t.endsWith(".") ? t.slice(0, -1) : `${t}.`) || patterns.some((p) => p.test(t));

it("translates the fixed messages of the server about knowledge", () => {
  const texts = Object.entries(sources).filter(([path]) => !/_test\.go$|_assistant\.go$/.test(path))
    .flatMap(([, go]) => [...go.matchAll(/(?:\b(?:conflict|changedSince|badRequest)\(|\bMessage: |\binvalidField\("\w+", |\baskFailed\(\w+, |\brefError\(err, "\w+", |\brefuse\()("(?:[^"\\%]|\\.)+")\)?(?!\s*\+)/g)].map((m) => JSON.parse(m[1] as string) as string));
  expect(texts.length).toBeGreaterThan(40);
  expect(texts.filter((t) => t !== "later" && !known(t))).toEqual([]); // "later" is only a mark in the server
});
it("says the sizes and counts in Vietnamese", () => {
  expect(translate(dict, "{0} is needed and {1} is free.", "3 GB", "1 MB")).toBe("Cần 3 GB, chỉ còn trống 1 MB.");
  expect(translate(dict, "Showing {0} of {1}", 200, 30000)).toBe("Đang hiện 200 trên 30000");
});
