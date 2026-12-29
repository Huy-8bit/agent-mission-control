import { QueryClientProvider } from "@tanstack/react-query";
import { lazy, useEffect, useLayoutEffect, useMemo, useRef, useState, type ComponentType } from "react";
import { createBrowserRouter, isRouteErrorResponse, Link, Navigate, Outlet, RouterProvider, useLocation, useNavigate, useNavigationType, useParams, useRouteError, type RouteObject } from "react-router";
import { Toaster } from "sonner";
import { ApiError, setUnauthorizedHandler } from "./api/client";
import { makeQueryClient, useMe } from "./api/queries";
import { Empty, ErrorState, RowSkeleton } from "./components/states";
import { Button } from "./components/ui/button";
import { TooltipProvider } from "./components/ui/overlay";
import { Shell } from "./features/shell/shell";
import { LoginPage } from "./pages/login";
import { CHOSEN } from "./lib/hooks";
import { useLastWorkspace } from "./lib/nav";
import { restored } from "./lib/view-state";
import { useTheme } from "./stores/ui";
import { tx } from "@/lib/i18n";

const page = (load: () => Promise<{ default: ComponentType }>) => {
  const C = lazy(load);
  return <C />;
};

export const routes: RouteObject[] = [
  { path: "/login", element: <LoginPage /> },
  {
    element: <Authenticated />,
    errorElement: <RouteError />,
    children: [
      {
        element: <Remembered />,
        errorElement: <RouteError />,
        children: [
          { index: true, element: <Navigate to="/overview" replace /> },
          { path: "overview", element: page(() => import("./pages/overview")) },
          { path: "live", element: page(() => import("./pages/live")) },
          { path: "sessions", element: page(() => import("./pages/sessions")) },
          { path: "sessions/:id", element: page(() => import("./pages/session")) },
          { path: "agents", element: page(() => import("./pages/agents")) },
          { path: "timeline", element: page(() => import("./pages/timeline")) },
          { path: "tasks", element: page(() => import("./pages/tasks")) },
          { path: "tasks/:id", element: page(() => import("./pages/task")) },
          { path: "approvals", element: page(() => import("./pages/approvals")) },
          { path: "changes", element: page(() => import("./pages/changes")) },
          { path: "inbox", element: page(() => import("./pages/inbox")) },
          { path: "activity", element: page(() => import("./pages/activity")) },
          { path: "files", element: page(() => import("./pages/files")) },
          { path: "repositories", element: page(() => import("./pages/repositories")) },
          { path: "assistant", element: page(() => import("./pages/assistant")) },
          { path: "assistant/:id", element: page(() => import("./pages/assistant")) },
          { path: "knowledge", element: page(() => import("./pages/knowledge")) },
          { path: "integrations", element: page(() => import("./pages/integrations")) },
          { path: "projects", element: page(() => import("./pages/projects")) },
          { path: "plugins", element: page(() => import("./pages/plugins")) },
          { path: "config", element: page(() => import("./pages/config")) },
          { path: "library", element: page(() => import("./pages/roles")) },
          { path: "workflows", element: page(() => import("./pages/workflows")) },
          { path: "factory/roles", element: <Moved to="/library" /> },
          { path: "factory/workflows", element: <Moved to="/workflows" /> },
          { path: "settings/integrations", element: <Moved to="/integrations" /> },
          { path: "workspaces", element: page(() => import("./pages/workspaces")) },
          { path: "workspaces/:id", element: <WorkspaceById /> },
          { path: "workspace", element: page(() => import("./pages/workspace")) },
          { path: "transfer", element: page(() => import("./pages/transfer")) },
          { path: "analytics", element: page(() => import("./pages/analytics")) },
          { path: "settings", element: page(() => import("./pages/settings")) },
          { path: "settings/:section", element: page(() => import("./pages/settings")) },
          { path: "*", element: <NotFound /> },
        ],
      },
    ],
  },
];

function Authenticated() {
  const me = useMe();
  const location = useLocation();
  const navigate = useNavigate();
  const here = location.pathname + location.search;
  useEffect(() => {
    setUnauthorizedHandler(() => void navigate(`/login?next=${encodeURIComponent(here)}`, { replace: true }));
    return () => setUnauthorizedHandler(() => undefined);
  }, [navigate, here]);
  if (me.data) return <Shell />;
  if (me.error instanceof ApiError && me.error.status === 401) return <Navigate to={`/login?next=${encodeURIComponent(here)}`} replace />;
  if (me.error) return <div className="flex h-full items-center justify-center"><ErrorState error={me.error} retry={() => void me.refetch()} /></div>;
  return <div className="p-4"><RowSkeleton rows={6} /></div>;
}

/**
 * Fills the address of a page with what was chosen there before. The page is only drawn once the
 * address is complete, so nothing flickers and nothing is asked twice.
 */
function Remembered() {
  const location = useLocation();
  const type = useNavigationType();
  const navigate = useNavigate();
  const workspace = useLastWorkspace((s) => s.id);
  const first = useRef(location.key);
  const moved = useRef(false);
  moved.current ||= location.key !== first.current;
  // Back and forward show the history as it was. The first address of a visit is not history yet.
  const asItIs = (location.state as { amc?: string } | null)?.amc === CHOSEN.amc || (type === "POP" && moved.current);
  // Decided once for every address.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const search = useMemo(() => (asItIs ? null : restored(location.pathname, location.search, workspace)), [location.key]);
  useLayoutEffect(() => {
    if (search !== null) void navigate({ search, hash: location.hash }, { replace: true, state: location.state });
  }, [search, navigate, location.hash, location.state]);
  return search === null ? <Outlet /> : null;
}

/** Old addresses, for example in bookmarks and notifications, keep working with everything after the "?". */
function Moved({ to }: { to: string }) {
  const { search } = useLocation();
  return <Navigate to={to + search} replace />;
}

function WorkspaceById() {
  return <Navigate to={`/overview?workspace=${useParams().id ?? ""}`} replace />;
}

function NotFound() {
  return <Empty title={tx("There is no page here")} className="h-full" action={<Button asChild><Link to="/overview">{tx("Go to Today")}</Link></Button>}>{tx("The address may be from an older version.")}</Empty>;
}

function RouteError() {
  const e = useRouteError();
  const text = isRouteErrorResponse(e) ? e.statusText : e instanceof Error ? e.message : tx("Unexpected error.");
  // A failed chunk usually means that the server was updated while this tab was open.
  return (
    <Empty title={tx("This page stopped working")} className="h-full" action={<Button onClick={() => window.location.reload()}>{tx("Reload")}</Button>}>
      <span className="mono [overflow-wrap:anywhere]">{text}</span>
    </Empty>
  );
}

export function App() {
  const [client] = useState(makeQueryClient);
  const [router] = useState(() => createBrowserRouter(routes));
  const theme = useTheme((s) => s.resolved);
  return (
    <QueryClientProvider client={client}>
      <TooltipProvider delayDuration={350} skipDelayDuration={200}>
        <RouterProvider router={router} />
        <Toaster theme={theme} position="top-right" offset={{ top: 60 }} toastOptions={{ classNames: { toast: "bg-raised! text-ink! border-line-strong! rounded-lg! text-base! font-sans!", description: "text-ink-2!" } }} />
      </TooltipProvider>
    </QueryClientProvider>
  );
}
