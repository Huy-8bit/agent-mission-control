import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { Meter } from "@/components/meter";
import { ModelBadge } from "@/components/model-badge";
import { RoleAvatar, roleLook } from "@/components/role";
import { MetricValue, SimulatedBadge, Status, StatusPill, TaskProgress, Val } from "@/components/status";
import { ApprovalCard } from "@/features/panels/approvals";
import type { Task } from "@/api/types";
import { TaskCard } from "@/pages/tasks";
import { makeApproval, makeTask, uid } from "../fixtures";
import { mockServer, renderUi } from "../render";

const { db, server } = mockServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterAll(() => server.close());

describe("honest values", () => {
  it("shows the label of a status, and says how it is known in a tooltip that the keyboard reaches", async () => {
    renderUi(<><Status status="RUNNING" basis="reported" /><Status status="STALE" basis="inferred" /><Status status="COMPLETED" basis="user" /></>);
    expect(screen.getByText("Running")).toBeInTheDocument();
    expect(screen.queryByText("reported")).not.toBeInTheDocument();
    expect(screen.queryByText(/inferred|set by user/)).not.toBeInTheDocument();
    await userEvent.tab();
    expect((await screen.findByRole("tooltip")).textContent).toMatch(/Running.+/s);
  });
  it("says unknown for null and keeps zero", () => {
    renderUi(<><Val>{null}</Val><Val>{0}</Val></>);
    expect(screen.getAllByText("Unknown")).toHaveLength(1);
    expect(screen.getByText("0")).toBeInTheDocument();
  });
  it("shows a progress bar only with evidence, and no empty track that looks like 0 %", () => {
    renderUi(<><TaskProgress task={{ status: "RUNNING", progress: null }} /><TaskProgress task={{ status: "RUNNING", progress: { value: 0.5, source: "child_tasks", confidence: "medium" } }} /><TaskProgress task={{ status: "COMPLETED", progress: { value: 0, source: "child_tasks", confidence: "medium" } }} /></>);
    expect(screen.getAllByRole("progressbar")).toHaveLength(1);
    expect(screen.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "50");
    expect(screen.getAllByText(/%/)).toHaveLength(1);
  });
  it("names the basis of a metric and does not invent a value", () => {
    renderUi(<><MetricValue kind="usd" metric={{ value: 1.5, basis: "estimated" }} /><MetricValue kind="percent" metric={{ value: null, basis: "unavailable" }} /></>);
    expect(screen.getByText("≈")).toBeInTheDocument();
    expect(screen.queryByText("estimated")).not.toBeInTheDocument();
    expect(screen.getByText("Not available")).toBeInTheDocument();
  });
  it("marks simulated data", () => {
    renderUi(<SimulatedBadge />);
    expect(screen.getByText("Simulated")).toBeInTheDocument();
  });
});

describe("shared parts", () => {
  it("gives every known role a look of its own, and an unknown role keeps its name", () => {
    const keys = ["supervisor", "explorer", "analyst", "architect", "implementer", "senior-implementer", "quick-editor", "designer", "reviewer", "tester", "documenter"];
    expect(new Set(keys.map((k) => roleLook(k).icon)).size).toBe(keys.length); // hue is kept for state
    expect(roleLook("explore")).toBe(roleLook("explorer"));
    expect(roleLook("plan")).toBe(roleLook("architect"));
    expect(roleLook("reviewer", true).label).toBe("Main agent");
    expect(roleLook("code-poet").label).toBe("code-poet");
    expect(roleLook(null).label).toBe("Agent");
    expect(roleLook("constructor").label).toBe("constructor");
  });
  it("reads out the state of an agent's tile, and says nothing else", () => {
    const { container } = renderUi(<RoleAvatar role="tester" status="RUNNING" />);
    expect(container).toHaveTextContent(/^Running$/);
  });
  it("shows the strength of a model only when somebody said it", async () => {
    renderUi(<><ModelBadge model="@strong" /><ModelBadge model="opus" /><ModelBadge model="claude-unlisted-strong" /><ModelBadge model="my-model" tier="fast" /><ModelBadge model={null} /></>);
    expect(screen.getByText("Strongest")).toBeInTheDocument();
    // The name and the tier of "opus" come from the provider.
    expect((await screen.findByText("Opus")).parentElement).toHaveTextContent("Strongest");
    expect(screen.getByText("claude-unlisted-strong").parentElement).toHaveTextContent(/^claude-unlisted-strong$/);
    expect(screen.getByText("my-model").parentElement).toHaveTextContent("Fast");
    expect(screen.getByText("Model unknown")).toBeInTheDocument();
  });
  it("keeps a meter inside its bounds and names it", () => {
    renderUi(<Meter value={7} max={5} label="Steps done" />);
    const bar = screen.getByRole("progressbar", { name: "Steps done" });
    expect(bar).toHaveAttribute("aria-valuenow", "5");
    expect(bar).toHaveAttribute("aria-valuetext", "100%");
  });
  it("says a state in words, or in the words given", () => {
    renderUi(<><StatusPill status="FAILED" /><StatusPill status="RUNNING" label="Working on it" /></>);
    expect(screen.getByText("Error")).toBeInTheDocument();
    expect(screen.getByText("Working on it")).toBeInTheDocument();
  });
});

describe("task card", () => {
  const task = (p: Partial<Task>) => makeTask({ id: uid(5, 1), title: "T", status: "RUNNING", status_basis: "reported", ...p });
  it("says one state and one sentence, without tags of where it comes from", () => {
    renderUi(<TaskCard t={task({ origin: "inferred", status_basis: "inferred", progress: { value: 0, source: "reported", confidence: "high" } })} />);
    expect(screen.getByText("Running")).toBeInTheDocument();
    expect(screen.getByText("Is working")).toBeInTheDocument();
    expect(screen.queryByText(/^inferred$/i)).not.toBeInTheDocument();
    expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
  });
});

describe("approvals", () => {
  const buttons = () => screen.queryAllByRole("button", { name: /approve|reject/i });
  it("offers a decision only when it can reach the provider", async () => {
    renderUi(<ApprovalCard a={makeApproval({ id: "a" })} />);
    await waitFor(() => expect(buttons()).toHaveLength(2));
  });
  it.each([
    ["observed only", { decidable: false }, /provider's client/],
    ["too late", { expires_at: new Date(Date.now() - 1000).toISOString() }, /Too late/],
  ])("has no buttons when %s", async (_, p, text) => {
    renderUi(<ApprovalCard a={makeApproval({ id: "a", ...p })} />);
    expect(await screen.findByText(text)).toBeInTheDocument();
    expect(buttons()).toHaveLength(0);
  });
  it("has no buttons once answered, nor for a viewer", async () => {
    renderUi(<ApprovalCard a={makeApproval({ id: "a", status: "APPROVED", resolved_by: "admin" })} />);
    expect(buttons()).toHaveLength(0);
    db.role = "viewer";
    renderUi(<ApprovalCard a={makeApproval({ id: "b" })} />);
    expect(await screen.findByText("Only an admin can answer")).toBeInTheDocument();
    expect(buttons()).toHaveLength(0);
    db.role = "admin";
  });
  it("asks again before a high-risk action and then sends it", async () => {
    const a = db.approvals.find((x) => x.id === uid(10, 1));
    if (!a) throw new Error("fixture");
    renderUi(<ApprovalCard a={a} />);
    await userEvent.click(await screen.findByRole("button", { name: /Approve/ }));
    expect(a.status).toBe("PENDING");
    await userEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Approve and run" }));
    await waitFor(() => expect(db.approvals.find((x) => x.id === a.id)?.status).toBe("APPROVED"));
  });
  it("shows markup in a command as text", () => {
    const { container } = renderUi(<ApprovalCard a={makeApproval({ id: "a", input: { command: "echo '<img src=x onerror=alert(1)>'" } })} />);
    expect(container.querySelector("img")).toBeNull();
    expect(screen.getAllByText(/<img src=x/).length).toBeGreaterThan(0);
  });
});
