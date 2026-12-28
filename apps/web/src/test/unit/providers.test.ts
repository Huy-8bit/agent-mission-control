import { describe, expect, it } from "vitest";
import type { ExecutionTarget } from "@/api/types";
import { defaultExec, dropForeignModels, emptyExec, onTarget, validateExec } from "@/features/tasks/form";
import { resumeCommand } from "@/features/tasks/place";

const target = (p: Partial<ExecutionTarget> & { provider: string }): ExecutionTarget => ({
  machine_id: "m1", machine_name: "desk", provider_name: p.provider, simulated: false, available: true, reason: "", allowed_roots: ["/work"],
  execution_modes: [], models: [], efforts: [], approvals: false, assistant: false, worktrees: false, agent_definitions: false, ...p,
});
const mode = (id: string) => ({ id, name: id, description: "" });
const claude = target({ provider: "claude-code", approvals: true, assistant: true, worktrees: true, agent_definitions: true, execution_modes: [mode("manual"), mode("plan")], models: [{ id: "opus", name: "Opus", tier: "strong" }], efforts: ["low", "high"] });
const codex = target({ provider: "codex", execution_modes: [mode("read-only"), mode("workspace-write")], models: [{ id: "gpt-6.3-astra", name: "Astra", tier: "strong" }], efforts: ["low"] });

describe("two providers", () => {
  it("keeps the default of who had one, and takes the only one there is", () => {
    expect(defaultExec([codex, claude], []).target).toBe("m1|claude-code");
    expect(defaultExec([codex], [])).toMatchObject({ target: "m1|codex", permission_mode: "read-only" });
    expect(defaultExec([claude, { ...claude, machine_id: "m2" }, codex], []).target).toBe("");
  });
  it("drops what was chosen for the other provider", () => {
    const x = { ...emptyExec, target: "m1|claude-code", permission_mode: "plan", model: "opus", subagent_model: "@strong", effort: "high", role_models: { architect: "opus", tester: "@fast" } };
    expect(onTarget(x, codex, "manual")).toMatchObject({ target: "m1|codex", permission_mode: "read-only", model: "", subagent_model: "", effort: "", role_models: { tester: "@fast" } });
    expect(onTarget(x, { ...claude, machine_id: "m2" })).toMatchObject({ permission_mode: "plan", model: "opus", effort: "high" });
  });
  it("drops what the target cannot do", () => {
    const x = { ...emptyExec, target: "m1|claude-code", use_worktree: true, subagent_model: "@fast" };
    expect(onTarget(x, codex)).toMatchObject({ use_worktree: false, subagent_model: "" });
    expect(onTarget(x, claude)).toMatchObject({ use_worktree: true, subagent_model: "@fast" });
  });
  it("asks for a mode that the provider offers", () => {
    const x = { ...emptyExec, target: "m1|codex", cwd: "/work", permission_mode: "plan" };
    expect(validateExec(x, [codex], true).permission_mode).toBeDefined();
    expect(validateExec({ ...x, permission_mode: "workspace-write" }, [codex], true)).toEqual({});
  });
  it("refuses a model of the other provider, but not a name that nobody lists", () => {
    const x = { ...emptyExec, target: "m1|codex", cwd: "/work", permission_mode: "read-only" };
    const check = (p: Partial<typeof x>) => validateExec({ ...x, ...p }, [claude, codex], true).model;
    expect(check({ model: " opus " })).toContain("codex has no model opus");
    expect(check({ role_models: { tester: "opus" } })).toBeDefined();
    expect(check({ subagent_model: "opus" })).toBeDefined();
    for (const model of ["", "gpt-6.3-astra", "@fast", "my-own-model"]) expect(check({ model })).toBeUndefined();
    expect(dropForeignModels({ ...x, model: "opus", role_models: { tester: "opus", architect: "@strong" } }, codex, [claude, codex])).toMatchObject({ model: "", role_models: { architect: "@strong" } });
  });
  it("names the command of each client", () => {
    const s = { simulated: false, managed: false, external_id: "0199-a", cwd: "/work" };
    expect(resumeCommand({ ...s, provider: "codex" })).toBe("cd /work && codex resume 0199-a");
    expect(resumeCommand({ ...s, provider: "claude-code", managed: true })).toBe("cd /work && claude --resume 0199-a");
  });
});
