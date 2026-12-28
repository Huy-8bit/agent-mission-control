import { Suspense, useEffect, useRef } from "react";
import { Outlet, useLocation, useNavigate } from "react-router";
import { useIsAdmin } from "@/api/queries";
import { RowSkeleton } from "@/components/states";
import { Dialog } from "@/components/ui/overlay";
import { isTyping, overlayOpen } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { NAV_ITEMS, PLACES, useTo } from "@/lib/nav";
import { useUi } from "@/stores/ui";
import { Assistant } from "../assistant/panel";
import { NeedsProvider } from "../inbox/needs";
import { PowerBanner } from "../power/banner";
import { TaskCreateDialog } from "../tasks/create-dialog";
import { AreaNav } from "./area-nav";
import { Palette } from "./palette";
import { BottomBar, Sidebar, usePhone } from "./sidebar";
import { useStream } from "./stream-provider";
import { InWorkspace } from "./tenant";
import { StaleBanner, TopBar } from "./topbar";

export function Shell() {
  useStream();
  useShortcuts();
  const createOpen = useUi((s) => s.createTask.open);
  const phone = usePhone();
  return (
    <NeedsProvider><div className="flex h-full">
      <a href="#main" className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-60 focus:rounded-md focus:bg-raised focus:px-3 focus:py-1.5">{tx("Skip to content")}</a>
      {!phone && <Sidebar />}
      <div className="flex min-w-0 flex-1 flex-col">
        <TopBar />
        <StaleBanner />
        <PowerBanner />
        <main id="main" tabIndex={-1} className="min-h-0 flex-1 outline-none">
          <InWorkspace><div className="flex h-full flex-col"><AreaNav /><div className="min-h-0 flex-1"><Suspense fallback={<RowSkeleton rows={14} />}><Outlet /></Suspense></div></div></InWorkspace>
        </main>
        {phone && <BottomBar />}
      </div>
      <Assistant />
      <Palette />
      <Help />
      {createOpen && <TaskCreateDialog />}
    </div></NeedsProvider>
  );
}

function useShortcuts() {
  const navigate = useNavigate();
  const location = useLocation();
  const to = useTo();
  const admin = useIsAdmin();
  const ref = useRef({ navigate, to, admin });
  ref.current = { navigate, to, admin };
  const goAt = useRef(0);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const ui = useUi.getState();
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        ui.setPaletteOpen(!ui.paletteOpen);
        return;
      }
      if (e.metaKey || e.ctrlKey || e.altKey || isTyping(e.target) || overlayOpen()) return;
      if (Date.now() - goAt.current < 1200) {
        goAt.current = 0;
        const item = NAV_ITEMS.find((i) => i.key === e.key);
        if (item) {
          e.preventDefault();
          e.stopImmediatePropagation();
          void ref.current.navigate(ref.current.to(item.path));
        }
        return;
      }
      if (e.key === "g") goAt.current = Date.now();
      else if (e.key === "?") ui.setHelpOpen(true);
      else if (e.key === "i") { e.preventDefault(); ui.setAssistant({ open: !ui.assistant.open }); }
      else if (e.key === "n" && ref.current.admin) { e.preventDefault(); ui.openCreateTask(); }
      // A page with a search box of its own takes the key; it runs after this one.
      else if (e.key === "/") setTimeout(() => { if (!e.defaultPrevented) ui.setPaletteOpen(true); });
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);
  useEffect(() => { goAt.current = 0; }, [location.pathname]);
}

const K = ({ children }: { children: string }) => <kbd className="inline-flex h-5 min-w-5 items-center justify-center rounded-sm border border-line-strong bg-bg px-1 font-mono text-xs">{children}</kbd>;
function Keys({ title, rows }: { title: string; rows: [string[], string][] }) {
  return (
    <div>
      <h3 className="mb-2 text-sm font-semibold text-ink-3">{title}</h3>
      <ul className="space-y-1.5">{rows.map(([keys, text]) => <li key={text} className="flex items-center justify-between gap-3">{text}<span className="flex shrink-0 gap-1">{keys.map((k) => <K key={k}>{k}</K>)}</span></li>)}</ul>
    </div>
  );
}
function Help() {
  const { helpOpen, setHelpOpen } = useUi();
  const go = (items: typeof NAV_ITEMS): [string[], string][] => items.map((i) => [["g", i.key], i.label]);
  return (
    <Dialog open={helpOpen} onOpenChange={setHelpOpen} title={tx("Keyboard shortcuts")} className="w-[min(94vw,820px)]">
      <div className="grid gap-x-8 gap-y-5 sm:grid-cols-3">
        <div className="space-y-5">
          <Keys title={tx("General")} rows={[
            [["⌘K"], tx("Command palette")], [["/"], tx("Search")], [["n"], tx("New task")], [["i"], tx("Assistant")], [["j", "k"], tx("Move in a list")], [["Enter"], tx("Open the selected row")], [["Esc"], tx("Close a drawer or dialog")], [["?"], tx("This help")],
          ]} />
          <Keys title={tx("Inbox")} rows={[[["e"], tx("Put aside, or bring back")]]} />
        </div>
        <Keys title={tx("Go to")} rows={go(PLACES)} />
        <Keys title={tx("Detailed views")} rows={go(NAV_ITEMS.slice(PLACES.length))} />
      </div>
    </Dialog>
  );
}
