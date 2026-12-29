import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import type { Approval, ExecutionTarget } from "@/api/types";
import { Ask } from "@/features/assistant/answers";
import { ExecConfigDialog } from "@/features/tasks/actions";
import { ExecFields } from "@/features/tasks/exec-fields";
import { emptyExec, validateExec, type ExecForm } from "@/features/tasks/form";
import { uid } from "../fixtures";
import { mockServer, renderUi } from "../render";
import { http, HttpResponse } from "msw";

const { db, server } = mockServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => server.resetHandlers());
afterAll(() => server.close());

const claude = db.targets[0] as ExecutionTarget;
const codex = { ...claude, provider: "codex", provider_name: "Codex", approvals: false, assistant: false, agent_definitions: false, worktrees: false, models: [{ id: "gpt-6.3-astra", name: "Astra", tier: "strong" }] };
const targets = [claude, codex];

function Form() {
  const [x, setX] = useState<ExecForm>({ ...emptyExec, target: `${codex.machine_id}|codex`, cwd: "/work", permission_mode: codex.execution_modes[0]?.id ?? "", model: "opus" });
  return <ExecFields value={x} onChange={setX} errors={validateExec(x, targets, true)} targets={targets} repositories={[]} />;
}

describe("the choice of provider", () => {
  it("says that the tool does not ask, and takes a foreign model away", async () => {
    const user = userEvent.setup();
    renderUi(<Form />);
    expect(screen.getByText(/Codex does not ask you during a run/)).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("Codex has no model opus");
    await user.click(screen.getByRole("button", { name: "Use the usual model" }));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
  it("names the provider of a task that waits for approval", async () => {
    renderUi(<Ask a={{ ...(db.approvals[0] as Approval), id: uid(10, 99), tool_name: "mcp__mission-control__create_task", input: { title: "Check", provider: "claude-code" } }} />);
    const card = within(screen.getByRole("article", { name: "Create a task" }));
    expect(await card.findByText("AI tool")).toBeInTheDocument();
    expect(await card.findByText("Claude Code")).toBeInTheDocument();
  });
  it.each([
    ["keeps the limits when the target is cleared", "Do not run, only write it down", { provider: "claude-code", max_turns: 20, allowed_tools: ["Read"] }],
    ["drops the limits of the old provider on a move", /Codex/, { provider: "codex" }],
  ])("%s", async (_, option, saved) => {
    let sent: { exec_config?: Record<string, unknown> } | undefined;
    const task = db.taskDetail(uid(5, 1));
    if (!task) throw new Error("no task");
    server.use(
      http.get("*/execution-targets", () => HttpResponse.json({ items: targets })),
      http.patch("*/tasks/:id", async ({ request }) => { sent = (await request.json()) as typeof sent; return HttpResponse.json(task); }),
    );
    const user = userEvent.setup();
    const exec_config = { machine_id: claude.machine_id, provider: "claude-code", cwd: "/work", permission_mode: "manual", max_turns: 20, allowed_tools: ["Read"] };
    renderUi(<ExecConfigDialog task={{ ...task, exec_config }} onClose={() => {}} />);
    await user.click(await screen.findByRole("combobox", { name: "Runs on" }));
    await user.click(await screen.findByRole("option", { name: option }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toBeDefined());
    expect(sent?.exec_config).toMatchObject(saved);
    if (saved.provider === "codex") for (const k of ["max_turns", "allowed_tools"]) expect(sent?.exec_config).not.toHaveProperty(k);
  });
});
