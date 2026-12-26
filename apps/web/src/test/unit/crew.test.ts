import { describe, expect, it } from "vitest";
import type { Agent, AgentRole, Execution, ExecutionTarget, Project } from "@/api/types";
import { crewOf, isPreset, presetOf, supervises } from "@/features/team/crew";

const role = (key: string, model: string) => ({ key, model, subagent: true }) as AgentRole;
const roles = [role("architect", "@strong"), role("implementer", "@balanced"), role("tester", "")];
const models: ExecutionTarget["models"] = [{ id: "opus", name: "Opus", tier: "strong" }, { id: "sonnet", name: "Sonnet", tier: "balanced" }, { id: "haiku", name: "Haiku", tier: "fast" }];
const project = { subagent_model: "sonnet", model: "", role_agents: {} } as Project;
const none = { model: "", subagent_model: "", role_models: {} };
const of = (x: Partial<typeof none> & { role_models?: Record<string, string> }, p?: Project) => Object.fromEntries(crewOf(roles, { ...none, ...x }, p).members.map((m) => [m.role.key, m.model]));

describe("the model of a worker", () => {
  it("is the task's for all, else the task's for the role, else the project's for all, else the role's", () => {
    expect(of({})).toEqual({ architect: "@strong", implementer: "@balanced", tester: "" });
    expect(of({ role_models: { tester: "opus" } })).toEqual({ architect: "@strong", implementer: "@balanced", tester: "opus" });
    expect(of({}, project)).toEqual({ architect: "sonnet", implementer: "sonnet", tester: "sonnet" });
    expect(of({ role_models: { tester: "opus" } }, project)).toEqual({ architect: "sonnet", implementer: "sonnet", tester: "opus" });
    expect(of({ subagent_model: "haiku", role_models: { tester: "opus" } }, project)).toEqual({ architect: "haiku", implementer: "haiku", tester: "haiku" });
  });
  it("keeps the project's model on all when the only choice is for a role that the project has its own agent for", () => {
    const own = { ...project, role_agents: { tester: "qa" } };
    expect(crewOf(roles, { ...none, role_models: { tester: "opus" } }, own).forced).toEqual({ model: "sonnet", by: "project" });
    const chosen = crewOf(roles, { ...none, role_models: { architect: "opus" } }, own);
    expect(chosen.forced).toBeUndefined();
    expect(chosen.fallback).toBe("sonnet");
    expect(chosen.members.find((m) => m.own)?.model).toBe("");
  });
});

describe("presets", () => {
  it("lower by one tier what would run without a choice", () => {
    expect(presetOf("save", roles, models)).toEqual({ model: "@balanced", role_models: { architect: "@balanced", implementer: "@fast" } });
    const values = presetOf("save", roles, models, project);
    expect(values.role_models).toEqual({ architect: "@fast", implementer: "@fast", tester: "@fast" });
    expect(isPreset(values, { ...none, ...values })).toBe(true);
    expect(isPreset(presetOf("recommended", roles, models, project), none)).toBe(true);
  });
});

describe("who is called the supervisor", () => {
  const run = (team?: "lead" | "solo") => [{ session_id: "s", attempt: 1, config: { team } }] as Execution[];
  const worker = [{ is_main: false, session_id: "s" }] as Agent[];
  it("is the main agent of a run that has or can have workers", () => {
    expect(supervises("s", run("lead"), [])).toBe(true);
    expect(supervises("s", run(), worker)).toBe(true);
    expect(supervises("s", run(), [])).toBe(false);
    expect(supervises("s", run("solo"), worker)).toBe(false);
    expect(supervises("s", [], worker)).toBe(false); // a session that Mission Control did not start
  });
});
