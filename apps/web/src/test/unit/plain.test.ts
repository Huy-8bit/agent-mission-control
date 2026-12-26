import { describe, expect, it } from "vitest";
import type { InboxItem } from "@/api/types";
import { lastPart } from "@/components/path";
import { shownStatus } from "@/features/inbox/needs";
import { taskLine } from "@/features/tasks/words";
import { inUse } from "@/pages/repositories";
import { hasRaw, plainError, plainStep } from "@/lib/plain";
import { columnOf, statusMeta, TASK_STATUSES } from "@/lib/status";
import { makeDb, makeTask, uid } from "../fixtures";

describe("one word for a state", () => {
  it("uses four main words, and puts nothing that is unknown among them", () => {
    const words = Object.fromEntries(TASK_STATUSES.map((s) => [s, statusMeta(s).label]));
    expect(words).toMatchObject({ WAITING_FOR_USER: "Needs you", WAITING_FOR_APPROVAL: "Needs you", RUNNING: "Running", QUEUED: "Running", RETRYING: "Running", FAILED: "Error", INTERRUPTED: "Error", COMPLETED: "Done", UNKNOWN: "Unclear", DRAFT: "Not started", CANCELLED: "Cancelled" });
    expect(columnOf("SOMETHING_NEW").id).toBe("unknown");
  });
  it("lets the inbox decide whether a task needs the person", () => {
    const t = makeTask({ id: uid(5, 1), title: "T", status: "INTERRUPTED" });
    const item = { key: "k", kind: "interrupted", work_id: t.id, task_id: t.id } as InboxItem;
    expect(statusMeta(shownStatus(t, new Map())).label).toBe("Error");
    expect(["Needs you", "Error"]).toContain(statusMeta(shownStatus(t, new Map([[t.id, item]]))).label);
  });
});

describe("plain words", () => {
  it("translates raw errors and keeps a readable sentence", () => {
    expect(plainError("error_max_turns")).toMatch(/limit of steps/);
    expect(plainError("The collector was shut down during the run")).toMatch(/turned off/);
    expect(plainError("exit code 1: /tmp/x.go:3 undefined: foo")).toMatch(/Open it/);
    expect(plainError("The helper is missing.")).toBe("The helper is missing");
    expect(plainError(null)).toMatch(/nobody said why/);
    expect(hasRaw("The helper is missing.")).toBe(false);
    expect(hasRaw("error_max_turns")).toBe(true);
  });
  it("names a step without its command or path", () => {
    expect(plainStep("Bash cd /tmp && make")).toBe("Is running a command");
    expect(plainStep("Read /a/b.ts")).toBe("Is reading the code");
    expect(plainStep("Read the plan again")).toBe("Read the plan again");
  });
  it("has one sentence for every state of a task", () => {
    for (const status of TASK_STATUSES) expect(taskLine(makeTask({ id: uid(5, 1), title: "T", status })), status).not.toBe("");
  });
  it("shortens a path only", () => {
    expect(lastPart("/work/shop/a.ts")).toBe("a.ts");
    expect(lastPart("npm run build")).toBe("npm run build");
  });
});

it("lists at first the folders that are in use and not temporary", () => {
  const r = makeDb().repositories[0];
  if (!r) throw new Error("fixture");
  const at = (root: string) => ({ ...r, locations: r.locations.map((l) => ({ ...l, root })) });
  expect(inUse(at("/work/shop"))).toBe(true);
  expect(inUse(at("/private/tmp/x"))).toBe(false);
  expect(inUse(at("/private/var/folders/gj/x"))).toBe(false);
  expect(inUse(at("/work/tmp/x"))).toBe(true);
  expect(inUse({ ...at("/work/shop"), sessions_total: 0, project_id: null })).toBe(false);
});
