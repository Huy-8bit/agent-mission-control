import { Command } from "cmdk";
import { Dialog as D } from "radix-ui";
import { FolderKanban, Keyboard, Layers, MessageCircle, Moon, PanelLeft, Plus, Power, Rows2, Rows3, Search, Sun } from "lucide-react";
import { useState, type ReactNode } from "react";
import { useNavigate } from "react-router";
import { useIsAdmin, useProjects, useSessions, useTasks, useWorkspaces } from "@/api/queries";
import { Status } from "@/components/status";
import { shortId } from "@/lib/format";
import { useDebounced } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { NAV_ITEMS, PLACES, useTo, type NavItem } from "@/lib/nav";
import { useDensity, useTheme, useUi } from "@/stores/ui";
import { usePlaces, workspaceName } from "./place";
import { useSwitchWorkspace } from "./tenant";

export function Palette() {
  const { paletteOpen, setPaletteOpen } = useUi();
  return (
    <D.Root open={paletteOpen} onOpenChange={setPaletteOpen}>
      <D.Portal>
        <D.Overlay className="fixed inset-0 z-40 animate-fade bg-black/45" />
        <D.Content aria-describedby={undefined} className="fixed top-[12vh] left-1/2 z-50 w-[min(94vw,640px)] -translate-x-1/2 animate-fade overflow-hidden rounded-lg bg-raised shadow-pop outline-none">
          <D.Title className="sr-only">{tx("Command palette")}</D.Title>
          <Body close={() => setPaletteOpen(false)} />
        </D.Content>
      </D.Portal>
    </D.Root>
  );
}

function Body({ close }: { close: () => void }) {
  const [text, setText] = useState("");
  const q = useDebounced(text.trim(), 180);
  const navigate = useNavigate();
  const switchTo = useSwitchWorkspace();
  const to = useTo();
  const admin = useIsAdmin();
  const ui = useUi();
  const theme = useTheme();
  const { density, setDensity } = useDensity();
  const places = usePlaces();
  const workspaces = useWorkspaces().data ?? [];
  const projects = useProjects().data ?? [];
  // Tasks and sessions are searched on the server, across all workspaces.
  const searching = q.length > 1;
  const tasks = useTasks({ q }, 8, searching);
  const sessions = useSessions({ q }, 6, searching);
  const hit = (s: string) => s.toLowerCase().includes(text.trim().toLowerCase());
  const run = (fn: () => void) => () => { close(); fn(); };
  const go = (path: string) => run(() => void navigate(to(path)));
  const dark = theme.resolved === "dark", compact = density === "compact";
  const actions = [
    ...(admin ? [{ label: tx("New task"), icon: Plus, key: "n", fn: () => ui.openCreateTask() }, { label: tx("Sleep, restart or shut down a computer"), icon: Power, fn: () => void navigate(to("/settings/machines")) }] : []),
    { label: tx("Open the assistant"), icon: MessageCircle, key: "i", fn: () => ui.setAssistant({ open: true }) },
    { label: dark ? tx("Use light theme") : tx("Use dark theme"), icon: dark ? Sun : Moon, fn: () => theme.setChoice(dark ? "light" : "dark") },
    { label: compact ? tx("Use comfortable density") : tx("Use compact density"), icon: compact ? Rows2 : Rows3, fn: () => setDensity(compact ? "comfortable" : "compact") },
    { label: tx("Toggle sidebar"), icon: PanelLeft, fn: ui.toggleSidebar },
    { label: tx("Keyboard shortcuts"), icon: Keyboard, key: "?", fn: () => ui.setHelpOpen(true) },
  ].filter((a) => hit(a.label));
  const spaces = text ? workspaces.filter((w) => hit(workspaceName(w))).slice(0, 6) : [];
  const found = text ? projects.filter((p) => hit(p.name)).slice(0, 6) : [];
  const pages = (heading: string, items: NavItem[]) => {
    const rows = items.filter((p) => hit(p.label));
    return rows.length > 0 && <Group heading={heading}>{rows.map((p) => <Item key={p.path} value={p.path} onSelect={go(p.path)} hint={`g ${p.key}`}><p.icon className="text-ink-3" />{p.label}</Item>)}</Group>;
  };
  return (
    <Command shouldFilter={false} loop label={tx("Command palette")}>
      <div className="flex items-center gap-2 border-b px-3.5">
        <Search className="size-4 text-ink-3" aria-hidden />
        <Command.Input autoFocus value={text} onValueChange={setText} placeholder={tx("Find a task, session, project or page")} className="h-12 w-full bg-transparent text-md outline-none" />
      </div>
      <Command.List className="max-h-[56vh] overflow-y-auto p-1.5">
        <Command.Empty className="py-8 text-center text-sm text-ink-3">{tasks.isFetching || sessions.isFetching ? tx("Searching") : tx("Nothing matches “{0}”", text)}</Command.Empty>
        {searching && tasks.rows.length > 0 && (
          <Group heading={tx("Tasks")}>{tasks.rows.map((t) => <Item key={t.id} value={`t-${t.id}`} onSelect={go(`/tasks/${t.id}`)} note={places.repository(t.repository_id) ?? places.workspace(t.workspace_id)}><Status status={t.status} compact /><span className="min-w-0 py-0.5 [overflow-wrap:anywhere]">{t.title}</span></Item>)}</Group>
        )}
        {searching && sessions.rows.length > 0 && (
          <Group heading={tx("Sessions")}>{sessions.rows.map((s) => <Item key={s.id} value={`s-${s.id}`} onSelect={go(`/sessions/${s.id}`)} note={s.repository?.name}><Status status={s.status} compact /><span className="min-w-0 py-0.5 [overflow-wrap:anywhere]">{s.title ?? tx("Session {0}", shortId(s.external_id))}</span></Item>)}</Group>
        )}
        {spaces.length > 0 && <Group heading={tx("Switch workspace")}>{spaces.map((w) => <Item key={w.id} value={`w-${w.id}`} onSelect={run(() => switchTo(w.id))}><Layers className="text-ink-3" /><span className="truncate">{workspaceName(w)}</span></Item>)}</Group>}
        {found.length > 0 && <Group heading={tx("Projects")}>{found.map((p) => <Item key={p.id} value={`p-${p.id}`} onSelect={run(() => void navigate(`/overview?workspace=${p.workspace_id}&project=${p.id}`))} note={places.workspace(p.workspace_id)}><FolderKanban className="text-ink-3" /><span className="min-w-0 py-0.5 [overflow-wrap:anywhere]">{p.name}</span></Item>)}</Group>}
        {actions.length > 0 && <Group heading={tx("Actions")}>{actions.map((a) => <Item key={a.label} value={a.label} onSelect={run(a.fn)} hint={a.key}><a.icon className="text-ink-3" />{a.label}</Item>)}</Group>}
        {pages(tx("Go to"), PLACES)}
        {pages(tx("Detailed views"), NAV_ITEMS.slice(PLACES.length))}
      </Command.List>
    </Command>
  );
}

const Group = ({ heading, children }: { heading: string; children: ReactNode }) => (
  <Command.Group heading={heading} className="[&_[cmdk-group-heading]]:px-2 [&_[cmdk-group-heading]]:pt-2 [&_[cmdk-group-heading]]:pb-1 [&_[cmdk-group-heading]]:text-xs [&_[cmdk-group-heading]]:text-ink-3">{children}</Command.Group>
);
const Item = ({ value, onSelect, note, hint, children }: { value: string; onSelect: () => void; note?: string | null; hint?: string; children: ReactNode }) => (
  <Command.Item value={value} onSelect={onSelect} className="flex h-8 cursor-pointer items-center gap-2 rounded-md px-2 data-[selected=true]:bg-hover [&_svg]:size-3.5 [&_svg]:shrink-0">
    {children}
    {note && <span className="ml-auto max-w-40 shrink-0 truncate text-xs text-ink-3">{note}</span>}
    {hint && <kbd className="ml-auto shrink-0 font-mono text-xs text-ink-3">{hint}</kbd>}
  </Command.Item>
);
