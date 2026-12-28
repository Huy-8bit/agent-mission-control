import { expect, it } from "vitest";
import { vi as dict } from "@/lib/vi";

// What the real providers say about themselves reaches the interface as it is, so each text needs a translation.
const sources = import.meta.glob(["../../../../../providers/claudecode/adapter.go", "../../../../../providers/codex/descriptor.go"], { query: "?raw", import: "default", eager: true }) as Record<string, string>;

it("translates the capability notes and modes of the providers", () => {
  const texts = Object.values(sources).flatMap((go) => [...go.matchAll(/(?:\bc\(contracts\.\w+, |\bDescription: |\{ID: mode\w*, Name: |\{ID: "\w+", Name: (?=[^}]*Description))("(?:[^"\\]|\\.)+")/g)].map((m) => JSON.parse(m[1] as string) as string));
  expect(Object.keys(sources)).toHaveLength(2);
  expect(texts.length).toBeGreaterThan(50);
  expect(texts.filter((t) => !Object.hasOwn(dict, t))).toEqual([]);
});
