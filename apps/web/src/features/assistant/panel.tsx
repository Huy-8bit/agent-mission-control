import { Bot, Check, History, LoaderCircle, Maximize2, MessageSquarePlus, Minimize2, PanelRight, PictureInPicture2, Pin, PinOff, SquareArrowOutUpRight, X, type LucideIcon } from "lucide-react";
import { useCallback, useEffect, useRef, useState, type CSSProperties, type KeyboardEvent, type PointerEvent } from "react";
import { useLocation, useNavigate } from "react-router";
import { ApiError } from "@/api/client";
import { useApprovals, useConversations, useTask } from "@/api/queries";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Menu, MenuCheck, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Tip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";
import { useUi } from "@/stores/ui";
import { AssistantChat, Face } from "./chat";
import { focusOf } from "./scope";
import { DOCK, DOCK_FROM, shownMode, useAssistant, useWindowWidth, type Mode } from "./store";

const MODES: Record<Mode, { label: string; icon: LucideIcon }> = {
  floating: { label: tx("Floating window"), icon: PictureInPicture2 }, docked: { label: tx("Beside the page"), icon: PanelRight }, page: { label: tx("Full page"), icon: SquareArrowOutUpRight },
};
const onPage = (pathname: string) => /^\/assistant(\/|$)/.test(pathname);

/** Moves the same conversation between window, side panel and page. */
export function useMode() {
  const { mode: chosen, setMode, from, setFrom, focus, setFocus } = useAssistant();
  const window = useWindowWidth();
  const mode = shownMode(chosen, window);
  const setUi = useUi((s) => s.setAssistant);
  const id = useUi((s) => s.assistant.id);
  const navigate = useNavigate();
  const { pathname, search } = useLocation();
  const change = useCallback((next: Mode, conversation = id) => {
    setMode(next);
    if (next === "page") {
      if (!onPage(pathname)) {
        setFrom(pathname + search);
        // The page is left, but what it showed is still what the person talks about.
        const here = focusOf(pathname, search);
        if (focus === undefined && here) setFocus(here);
      }
      setUi({ open: false });
      void navigate(conversation ? `/assistant/${conversation}` : "/assistant");
      return;
    }
    setUi({ open: true, id: conversation });
    if (onPage(pathname)) { setFocus(undefined); void navigate(from ?? "/overview"); }
  }, [focus, from, id, navigate, pathname, search, setFocus, setFrom, setMode, setUi]);
  return { mode, change, canDock: window >= DOCK_FROM };
}

export function ModeMenu({ conversation }: { conversation?: string }) {
  const { mode, change, canDock } = useMode();
  const at = onPage(useLocation().pathname) ? "page" : mode;
  const Icon = MODES[at].icon;
  const name = tx("Where the chat is shown");
  return (
    <Menu>
      <Tip side="bottom" content={name}><MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={name}><Icon /></Button></MenuTrigger></Tip>
      <MenuContent align="end">
        {(Object.keys(MODES) as Mode[]).map((m) => { const I = MODES[m].icon; return <MenuItem key={m} aria-current={m === at || undefined} disabled={m === "docked" && !canDock} onSelect={() => m !== at && change(m, conversation)}><I /><span className="flex-1">{MODES[m].label}{m === "docked" && !canDock && <span className="block text-xs text-ink-3">{tx("Needs a wider window")}</span>}</span>{m === at && <Check />}</MenuItem>; })}
      </MenuContent>
    </Menu>
  );
}

/** The chat that the button in the top bar opens. */
export function Assistant() {
  const open = useUi((s) => s.assistant.open);
  const { mode, change } = useMode();
  const page = onPage(useLocation().pathname);
  // Opened by a key or from the search while the person prefers the page.
  const leave = open && !page && mode === "page";
  useEffect(() => { if (leave) change("page"); }, [leave, change]);
  if (page || leave) return null;
  return !open ? null : mode === "docked" ? <Docked /> : <Floating />;
}

/** In the top bar, so that it never covers the page. */
export function AssistantButton() {
  const { assistant: { id, asked, open }, setAssistant } = useUi();
  const page = onPage(useLocation().pathname);
  const task = useTask(id);
  const asks = useApprovals({ task_id: id, status: "PENDING" }, 100, !!id).rows;
  const waits = id ? asks.length : 0; // without a conversation the list is that of all agents
  const busy = task.data?.executions.some((x) => ["QUEUED", "DISPATCHED", "RUNNING"].includes(x.status));
  // Esc in the window brings the keyboard back to where it was opened.
  const button = useRef<HTMLButtonElement>(null);
  useEffect(() => { if (asked && !open) button.current?.focus(); }, [asked, open]);
  if (page) return null;
  return (
    <Tip side="bottom" content={waits ? tx("The assistant waits for your answer") : <span>{tx("Ask or instruct the assistant")} <kbd className="ml-1 font-mono text-2xs text-ink-3">i</kbd></span>}>
      <Button ref={button} variant="ghost" size="lg" aria-expanded={open} aria-label={waits ? tx("Assistant, {0} waiting for you", waits) : tx("Assistant")} onClick={() => setAssistant({ open: !open })}>
        {busy && !waits ? <LoaderCircle className="animate-spin text-run" aria-hidden /> : <Bot aria-hidden />}<span className="max-md:hidden">{tx("Assistant")}</span>
        {waits > 0 && <span aria-hidden className="tnum flex h-4.5 min-w-4.5 items-center justify-center rounded-full bg-warn px-1 text-2xs font-semibold text-bg">{waits}</span>}
      </Button>
    </Tip>
  );
}

/** Closes with Esc, but not for a menu of the chat (it lives elsewhere in the page), nor for an input method. */
const useEscape = () => {
  const setAssistant = useUi((s) => s.setAssistant);
  return (e: KeyboardEvent) => {
    if (e.key !== "Escape" || e.defaultPrevented || e.nativeEvent.isComposing || !e.currentTarget.contains(e.target as Node)) return;
    e.stopPropagation();
    setAssistant({ open: false });
  };
};

/** Head and conversation, the same in the window and in the side panel. */
function Inside({ floating }: { floating?: boolean }) {
  const { assistant: { id, big, asked }, setAssistant } = useUi();
  const list = useConversations();
  const task = useTask(id);
  const { change, canDock } = useMode();
  const title = task.data?.title;
  // The conversation that was open the last time may be gone. The window then simply begins a new one.
  const gone = task.error instanceof ApiError && task.error.status === 404;
  useEffect(() => { if (gone) setAssistant({ id: undefined }); }, [gone, setAssistant]);
  return (
    <>
      <header className="flex min-h-12 shrink-0 items-center gap-0.5 border-b py-1 pr-2 pl-3">
        <Face />
        <h2 className="ml-1.5 min-w-0 flex-1"><span className="block truncate font-semibold">{tx("Assistant")}</span>{title && <span className="line-clamp-2 text-xs leading-tight [overflow-wrap:anywhere] text-ink-3" title={title}>{title}</span>}</h2>
        <Menu>
          <Tip side="bottom" content={tx("Earlier conversations")}><MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={tx("Earlier conversations")} disabled={!list.data?.length}><History /></Button></MenuTrigger></Tip>
          <MenuContent align="end" className="max-h-100 w-80 overflow-y-auto">
            {list.data?.map((c) => <MenuCheck key={c.id} checked={c.id === id} onSelect={() => setAssistant({ id: c.id })}><span className="min-w-0 flex-1 py-0.5 [overflow-wrap:anywhere]">{c.title}</span><RelTime at={c.last_activity_at} className="tnum shrink-0 text-xs text-ink-3" /></MenuCheck>)}
          </MenuContent>
        </Menu>
        <Tip side="bottom" content={tx("New conversation")}><Button variant="ghost" size="icon" aria-label={tx("New conversation")} disabled={!id} onClick={() => setAssistant({ id: undefined })}><MessageSquarePlus /></Button></Tip>
        {canDock && <Tip side="bottom" content={floating ? tx("Pin beside the page, so that it covers nothing") : tx("Unpin: show as a floating window")}><Button variant="ghost" size="icon" aria-label={tx("Pin beside the page")} aria-pressed={!floating} onClick={() => change(floating ? "docked" : "floating", id)}>{floating ? <Pin /> : <PinOff />}</Button></Tip>}
        <ModeMenu conversation={id} />
        {floating && <Tip side="bottom" content={big ? tx("Make the chat smaller") : tx("Make the chat bigger")}><Button variant="ghost" size="icon" className="max-sm:hidden" aria-label={big ? tx("Make the chat smaller") : tx("Make the chat bigger")} onClick={() => setAssistant({ big: !big })}>{big ? <Minimize2 /> : <Maximize2 />}</Button></Tip>}
        <Button variant="ghost" size="icon" aria-label={tx("Close the assistant")} onClick={() => setAssistant({ open: false })}><X /></Button>
      </header>
      <AssistantChat id={id} onStarted={(n) => setAssistant({ id: n })} onGone={() => setAssistant({ id: undefined })} autoFocus={asked} />
    </>
  );
}

function Floating() {
  const { assistant: { big, size }, setAssistant } = useUi();
  const box = useRef<HTMLElement>(null);
  const [drag, setDrag] = useState<Size | null>(null);
  const { w, h } = drag ?? size ?? DEFAULT;
  return (
    <aside ref={box} aria-label={tx("Assistant")} onKeyDown={useEscape()} style={{ "--w": `${w}px`, "--h": `${h}px` } as CSSProperties}
      className={cn("fixed right-4 bottom-4 z-35 flex origin-bottom-right animate-pop flex-col overflow-hidden rounded-2xl bg-surface shadow-pop max-sm:inset-0 max-sm:h-full max-sm:w-full max-sm:rounded-none",
        !drag && "transition-[width,height] duration-200 ease-out",
        big && !drag ? "h-[calc(100dvh-2rem)] w-[min(960px,calc(100vw-2rem))]" : "h-[min(var(--h),calc(100dvh-2rem))] w-[min(var(--w),calc(100vw-2rem))]")}>
      <Edges box={box} onDrag={setDrag} onDone={(s) => { setDrag(null); setAssistant({ size: s, big: false }); }} />
      <Inside floating />
    </aside>
  );
}

const WIDTH = { min: 320, max: 900 };
const PAGE_KEEPS = 640; // px of the window that the chat never takes
/** Stands next to the page and takes its room from it, so it covers nothing. Narrow windows get the floating one. */
function Docked() {
  const { width, setWidth } = useAssistant();
  const [drag, setDrag] = useState<number | null>(null);
  const from = useRef<{ x: number; w: number } | null>(null);
  const window = useWindowWidth();
  const max = Math.max(WIDTH.min, Math.min(WIDTH.max, window - PAGE_KEEPS));
  const fitted = (x: number) => Math.round(Math.max(WIDTH.min, Math.min(x, max)));
  // A width chosen in a larger window is kept, and shown as far as this one allows.
  const w = drag ?? Math.min(width, max);
  return (
    <aside aria-label={tx("Assistant")} onKeyDown={useEscape()} style={{ "--w": `${w}px` } as CSSProperties}
      className="relative flex h-full w-(--w) shrink-0 flex-col border-l bg-surface">
      <div role="separator" tabIndex={0} aria-orientation="vertical" aria-label={tx("Change the width of the chat")} aria-valuenow={w} aria-valuemin={WIDTH.min} aria-valuemax={max}
        className="absolute inset-y-0 -left-1 z-10 w-2 cursor-ew-resize touch-none hover:bg-accent/50 focus-visible:bg-accent/50 active:bg-accent/50"
        onPointerDown={(e) => { if (e.button !== 0) return; e.preventDefault(); e.currentTarget.setPointerCapture?.(e.pointerId); from.current = { x: e.clientX, w }; }}
        onPointerMove={(e) => { if (from.current) setDrag(fitted(from.current.w + from.current.x - e.clientX)); }}
        onPointerUp={() => { from.current = null; if (drag !== null) setWidth(drag); setDrag(null); }}
        onPointerCancel={() => { from.current = null; setDrag(null); }}
        onDoubleClick={() => setWidth(DOCK)}
        onKeyDown={(e) => { const d = e.key === "ArrowLeft" ? 24 : e.key === "ArrowRight" ? -24 : 0; if (d) { e.preventDefault(); setWidth(fitted(w + d)); } }} />
      <Inside />
    </aside>
  );
}

type Size = { w: number; h: number };
const DEFAULT: Size = { w: 400, h: 640 };
/** Between the smallest useful window and what fits on the screen, with its margins. */
const fit = (w: number, h: number): Size => ({ w: Math.round(Math.max(320, Math.min(w, innerWidth - 32))), h: Math.round(Math.max(360, Math.min(h, innerHeight - 32))) });

/** The window stands in the bottom right corner, so its left and top edges change its size. */
function Edges({ box, onDrag, onDone }: { box: { current: HTMLElement | null }; onDrag: (s: Size | null) => void; onDone: (s: Size | undefined) => void }) {
  const from = useRef<{ x: number; y: number; w: number; h: number } | null>(null);
  const last = useRef<Size | null>(null);
  const edge = (dx: 0 | 1, dy: 0 | 1) => ({
    onPointerDown: (e: PointerEvent<HTMLElement>) => {
      const r = box.current?.getBoundingClientRect();
      if (e.button !== 0 || !r) return;
      e.preventDefault(); // no text selection
      e.currentTarget.setPointerCapture?.(e.pointerId);
      from.current = { x: e.clientX, y: e.clientY, w: r.width, h: r.height };
      last.current = null;
    },
    onPointerMove: (e: PointerEvent) => {
      const f = from.current;
      if (!f) return;
      last.current = fit(f.w + dx * (f.x - e.clientX), f.h + dy * (f.y - e.clientY));
      onDrag(last.current);
    },
    onPointerUp: () => { from.current = null; if (last.current) onDone(last.current); last.current = null; },
    onPointerCancel: () => { from.current = null; last.current = null; onDrag(null); },
    onDoubleClick: () => onDone(undefined),
  });
  const onKey = (e: KeyboardEvent) => {
    const r = box.current?.getBoundingClientRect();
    const [dw, dh] = { ArrowLeft: [24, 0], ArrowRight: [-24, 0], ArrowUp: [0, 24], ArrowDown: [0, -24] }[e.key] ?? [0, 0];
    if (!r || (!dw && !dh)) return;
    e.preventDefault();
    onDone(fit(r.width + (dw ?? 0), r.height + (dh ?? 0)));
  };
  const line = "absolute z-10 touch-none transition-colors hover:bg-accent/50 active:bg-accent/50 max-sm:hidden";
  return (
    <>
      <div aria-hidden {...edge(1, 0)} className={cn(line, "inset-y-4 left-0 w-1.5 cursor-ew-resize")} />
      <div aria-hidden {...edge(0, 1)} className={cn(line, "inset-x-4 top-0 h-1.5 cursor-ns-resize")} />
      <button type="button" aria-label={tx("Change the size of the chat")} title={tx("Drag to change the size. Double-click for the normal size")} {...edge(1, 1)} onKeyDown={onKey}
        className={cn(line, "top-0 left-0 size-4 cursor-nwse-resize! rounded-br-lg!")} />
    </>
  );
}
