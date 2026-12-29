import { expect, it } from "vitest";
import { problemText } from "@/features/plugins/words";
import { ApiError } from "@/api/client";
import { translate } from "@/lib/i18n";
import { vi as dict } from "@/lib/vi";

const check = import.meta.glob("../../../../../internal/plugin/{manifest,server,folder,zip,bundle,resolve,skill}.go", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
const machine = import.meta.glob("../../../../../internal/collector/plugin_window.go", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
const patterns = Object.keys(dict).filter((k) => k.startsWith("~")).map((k) => new RegExp(`^${k.slice(1).replace(/[.*+?^$()|[\]\\]/g, "\\$&").replace(/\{\d\}/g, "[\\s\\S]*?")}$`));
const known = (t: string) => Object.hasOwn(dict, t) || patterns.some((p) => p.test(t));

it("translates every reason why a plugin is refused", () => {
  const texts = Object.values(check).join("\n").split("\n").filter((l) => /\bissue\(|\bIssue\{|return nil, (?:"it must|fmt\.Sprintf|"This is)/.test(l))
    .flatMap((l) => l.match(/"(?:[^"\\]|\\.)*"|`[^`]*`/g) ?? [])
    .map((t) => (t.startsWith("`") ? t.slice(1, -1) : JSON.parse(t) as string))
    .filter((t) => t.includes(" ") && !/^, $|: (?:%s)?$|(?:least|most) $/.test(t)) // without the parts of a longer text
    .map((t) => t.replace(/%[a-z]/g, "7"));
  expect(texts.length).toBeGreaterThan(70);
  expect(texts.filter((t) => !known(t) && !known(`The value does not fit: ${t}`))).toEqual([]);
});

it("names the button that the window has, in both languages", () => {
  const go = Object.values(machine).join("");
  const en = /yes, no := "([^"]+)"/.exec(go)?.[1] ?? "?";
  const vi = /yes, no = "([^"]+)"/.exec(go)?.[1] ?? "?";
  const text = problemText(new ApiError(409, "declined", "no"));
  const other = Object.entries(dict).filter(([k]) => k.includes(`“${en}”`));
  expect(other.length).toBeGreaterThanOrEqual(2);
  for (const [, v] of other) expect(v).toContain(`“${vi}”`);
  expect([en, vi].some((b) => text.includes(`“${b}”`))).toBe(true);
  expect(translate(dict, "Default: {0}", "x")).toBe("Mặc định: x");
});
