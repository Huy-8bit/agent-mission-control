import { CloudOff, FolderKanban, Languages, LogOut, Monitor, Moon, Plus, RefreshCw, Rows2, Rows3, Search, SlidersHorizontal, Sun, TriangleAlert, X } from "lucide-react";
import { useLocation, useNavigate } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { api } from "@/api/client";
import { useIsAdmin, useMe, useProjects } from "@/api/queries";
import { Banner } from "@/components/layout";
import { Button } from "@/components/ui/button";
import { Menu, MenuCheck, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { formatClock } from "@/lib/format";
import { lang, setLang, tx, type Lang } from "@/lib/i18n";
import { showsProject, useProjectFilter, useWorkspaceFilter } from "@/lib/nav";
import { useConnection, useDensity, useTheme, useUi, type Density, type ThemeChoice } from "@/stores/ui";
import { AssistantButton } from "../assistant/panel";
import { WorkspaceSwitcher } from "./switcher";
import { useSwitchWorkspace } from "./tenant";
import { reconnectNow } from "./stream-provider";

export function TopBar() {
  const { setPaletteOpen, openCreateTask } = useUi();
  const admin = useIsAdmin();
  return (
    <div className="flex h-12 shrink-0 items-center gap-2 border-b bg-surface px-3">
      <WorkspaceSwitcher /><ProjectChip />
      <button type="button" onClick={() => setPaletteOpen(true)} className="flex h-8 w-80 min-w-24 shrink items-center gap-2 rounded-md border bg-bg px-2.5 text-sm text-ink-3 hover:border-line-strong hover:text-ink-2">
        <Search className="size-3.5 shrink-0" aria-hidden /><span className="truncate">{tx("Search or run a command")}</span>
        <kbd className="ml-auto shrink-0 rounded-sm border px-1 font-mono text-2xs">⌘K</kbd>
      </button>
      <div className="ml-auto flex shrink-0 items-center gap-1">
        <ConnectionIndicator />
        {admin && <Tip side="bottom" content={<span>{tx("New task")}<kbd className="ml-2 font-mono text-2xs text-ink-3">n</kbd></span>}><Button size="lg" className="mx-1" onClick={() => openCreateTask()}><Plus /><span className="max-md:sr-only">{tx("New task")}</span></Button></Tip>}
        <AssistantButton />
        <UserMenu />
      </div>
    </div>
  );
}

/** The project that the work is narrowed to, with the way back to the whole workspace. */
function ProjectChip() {
  const current = useWorkspaceFilter(), id = useProjectFilter();
  const project = useProjects().data?.find((p) => p.id === id);
  const { pathname } = useLocation();
  const pick = useSwitchWorkspace();
  if (!project || !current || !showsProject(pathname)) return null;
  return (
    <span className="flex h-7 max-w-56 min-w-0 shrink items-center gap-1.5 rounded-md bg-hover pr-1 pl-2 text-sm font-medium">
      <FolderKanban className="size-3.5 shrink-0 text-ink-3" aria-hidden /><span className="truncate" title={project.name}>{project.name}</span>
      <Button variant="ghost" size="iconSm" aria-label={tx("Show the whole workspace")} title={tx("Show the whole workspace")} onClick={() => pick(current, "")}><X /></Button>
    </span>
  );
}

const CONN = {
  live: { label: tx("Live"), cls: "text-ok", help: tx("Connected. This page updates by itself.") },
  connecting: { label: tx("Connecting"), cls: "text-ink-3", help: tx("Opening the event stream.") },
  reconnecting: { label: tx("Reconnecting"), cls: "text-warn", help: tx("The event stream was interrupted.") },
  offline: { label: tx("Offline"), cls: "text-err", help: tx("The event stream is down. Data is checked every 30 seconds.") },
} as const;

/** Nothing to look at while it works. The status stays for screen readers. */
export function ConnectionIndicator() {
  const { state, lastUpdateAt } = useConnection();
  const c = CONN[state];
  if (state === "live") return <span role="status" className="sr-only">{c.label}</span>;
  return (
    <Tip side="bottom" content={lastUpdateAt ? `${c.help}\n${tx("Last update {0}", formatClock(lastUpdateAt))}` : c.help}>
      <span role="status" className="flex items-center gap-1.5 px-1.5 text-sm whitespace-nowrap text-ink-2">
        {state === "offline" ? <CloudOff aria-hidden className={cn("size-3.5", c.cls)} /> : <RefreshCw aria-hidden className={cn("size-3 animate-spin-slow", c.cls)} />}
        <span className="max-md:sr-only">{c.label}</span>
      </span>
    </Tip>
  );
}

export function StaleBanner() {
  const { state, lastUpdateAt } = useConnection();
  if (state === "live" || state === "connecting") return null;
  return (
    <Banner tone="warn" icon={<TriangleAlert className="text-warn" />} action={<Button size="sm" onClick={reconnectNow}><RefreshCw />{tx("Reconnect now")}</Button>}>
      {state === "offline" ? tx("The server cannot be reached. ") : tx("Live updates are interrupted. ")}
      {lastUpdateAt ? <>{tx("What you see may be out of date. Last update at")} <span className="tnum font-medium">{formatClock(lastUpdateAt)}</span>.</> : tx("Nothing has been received yet.")}
    </Banner>
  );
}

export const THEMES: { id: ThemeChoice; label: string; icon: typeof Sun }[] = [
  { id: "system", label: tx("Follow system"), icon: Monitor }, { id: "dark", label: tx("Dark"), icon: Moon }, { id: "light", label: tx("Light"), icon: Sun },
];
export const DENSITIES: { id: Density; label: string; icon: typeof Sun }[] = [
  { id: "comfortable", label: tx("Comfortable"), icon: Rows2 }, { id: "compact", label: tx("Compact"), icon: Rows3 },
];
const LANGUAGES: { id: Lang; label: string }[] = [{ id: "vi", label: "Tiếng Việt" }, { id: "en", label: "English" }];
/** How the app looks, and who is signed in. */
function UserMenu() {
  const theme = useTheme();
  const { density, setDensity } = useDensity();
  const me = useMe().data;
  const qc = useQueryClient();
  const navigate = useNavigate();
  const account = me?.login_required ? me : null; // nobody signed in, so there is nothing to sign out of
  const label = account ? tx("Display and account") : tx("Display");
  return (
    <Menu>
      <Tip side="bottom" content={label}><MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={label}>
        {account ? <span className="flex size-5 items-center justify-center rounded-full border border-line-strong text-2xs font-semibold uppercase">{account.name[0] ?? "?"}</span> : <SlidersHorizontal />}
      </Button></MenuTrigger></Tip>
      <MenuContent align="end" className="w-52">
        {account && <><MenuLabel>{account.name} · {account.role === "admin" ? tx("Admin") : tx("Viewer, read only")}</MenuLabel><MenuSeparator /></>}
        <MenuLabel>{tx("Theme")}</MenuLabel>
        {THEMES.map((t) => <MenuCheck key={t.id} checked={theme.choice === t.id} onSelect={() => theme.setChoice(t.id)}><t.icon />{t.label}</MenuCheck>)}
        <MenuSeparator />
        <MenuLabel>{tx("Density")}</MenuLabel>
        {DENSITIES.map((d) => <MenuCheck key={d.id} checked={density === d.id} onSelect={() => setDensity(d.id)}><d.icon />{d.label}</MenuCheck>)}
        <MenuSeparator />
        <MenuLabel>{tx("Language")}</MenuLabel>
        {LANGUAGES.map((l) => <MenuCheck key={l.id} checked={lang === l.id} onSelect={() => { if (l.id !== lang) setLang(l.id); }}><Languages />{l.label}</MenuCheck>)}
        {account && <><MenuSeparator /><MenuItem onSelect={() => void api.post("/auth/logout").catch(() => undefined).then(() => { qc.clear(); void navigate("/login"); })}><LogOut />{tx("Sign out")}</MenuItem></>}
      </MenuContent>
    </Menu>
  );
}
