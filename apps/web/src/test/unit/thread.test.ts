import { expect, it } from "vitest";
import type { AmcEvent, Execution, TaskMessage } from "@/api/types";
import { plainText } from "@/features/chat/text";
import { buildThread } from "@/features/chat/thread";

it("shows a message once when its run waited for the machine", () => {
  const m = { id: "m", text: "how is it going", status: "DELIVERED", created_at: "2026-01-01T10:00:00Z", delivered_at: "2026-01-01T10:00:00Z", execution_id: "x", attachments: [] } as unknown as TaskMessage;
  const x = { id: "x", attempt: 2, started_at: "2026-01-01T11:00:00Z", ended_at: null } as unknown as Execution;
  const e = { event_id: "e", event_type: "message.user", timestamp: "2026-01-01T11:00:01Z", payload: { text: "how is it going" } } as unknown as AmcEvent;
  const mine = (executions: Execution[]) => buildThread({ events: [e], messages: [m], executions, mains: new Set(), whole: true }).filter((t) => t.kind === "mine");
  expect(mine([x])).toHaveLength(1);
  expect(mine([]), "the same words an hour later, with nothing that links them").toHaveLength(2);
});

it("takes only the marks out of Markdown", () => {
  expect(plainText("## Done\n- **Agent:** ran `tsc`, see [a](b.md)")).toBe("Done\nAgent: ran tsc, see a");
  expect(plainText("a_b * c, 2 ** 3 and snake__case")).toBe("a_b * c, 2 ** 3 and snake__case");
});
