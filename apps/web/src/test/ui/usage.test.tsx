import { screen } from "@testing-library/react";
import { afterAll, afterEach, beforeAll, expect, it } from "vitest";
import { mockServer, renderApp } from "../render";

const { db, server } = mockServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => server.resetHandlers());
afterAll(() => server.close());

it("shows what is used and left, and marks tokens from the logs as an estimate", async () => {
  renderApp("/analytics");
  expect(await screen.findByText("74% left")).toBeInTheDocument();
  expect(screen.getByText("58% used")).toBeInTheDocument();
  expect(screen.getByText(/≈ Estimate from the logs of this machine: 5 hours: 1,200 in, 3,400 out/)).toBeInTheDocument();
});

it("has a short line on the overview only while the numbers are fresh", async () => {
  const { unmount } = renderApp("/overview");
  expect(await screen.findByText("Claude Code · Session: 74% left · Week: 42% left")).toBeInTheDocument();
  unmount();
  const u = db.accountUsage[0];
  if (u) u.stale = true;
  renderApp("/overview");
  expect(await screen.findByRole("heading", { name: "Needs you" })).toBeInTheDocument();
  expect(screen.queryByText(/Session: /)).not.toBeInTheDocument();
});

it("says why nothing is known instead of a number", async () => {
  const u = db.accountUsage[0];
  if (u) Object.assign(u, { limits: [], local_tokens: [], read_at: null, reason: "no_limits" });
  renderApp("/analytics");
  expect(await screen.findByText(/What is left is not known: the provider answered without limits/)).toBeInTheDocument();
  expect(screen.queryByText(/% left/)).not.toBeInTheDocument();
});
