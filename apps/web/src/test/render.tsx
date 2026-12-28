import { QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import { setupServer } from "msw/node";
import type { ReactElement } from "react";
import { createMemoryRouter, MemoryRouter, RouterProvider } from "react-router";
import { makeQueryClient } from "@/api/queries";
import { routes } from "@/app";
import { TooltipProvider } from "@/components/ui/overlay";
import { makeDb } from "./fixtures";
import { makeHandlers } from "./handlers";

export function mockServer() {
  const db = makeDb();
  return { db, server: setupServer(...makeHandlers(db)) };
}
function client() {
  const c = makeQueryClient();
  c.setDefaultOptions({ queries: { ...c.getDefaultOptions().queries, retry: false } });
  return c;
}
export function renderUi(ui: ReactElement) {
  return render(<QueryClientProvider client={client()}><TooltipProvider><MemoryRouter>{ui}</MemoryRouter></TooltipProvider></QueryClientProvider>);
}
/** Opens a page. An address without a workspace shows all of them, as after "All workspaces". */
export function renderApp(path: string) {
  const router = createMemoryRouter(routes, { initialEntries: [/[?&]workspace=|^\/login/.test(path) ? path : `${path}${path.includes("?") ? "&" : "?"}workspace=all`] });
  const queries = client();
  return { router, client: queries, ...render(<QueryClientProvider client={queries}><TooltipProvider><RouterProvider router={router} /></TooltipProvider></QueryClientProvider>) };
}
