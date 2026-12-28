import { Check, ChevronRight, Copy } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { cn } from "@/lib/cn";
import { shortId } from "@/lib/format";
import { useDocumentTitle, useStored } from "@/lib/hooks";
import { Button } from "./ui/button";
import { Tip } from "./ui/overlay";
import { tx } from "@/lib/i18n";

export function PageHeader({ title, intro, docTitle, meta, actions, children }: { title: ReactNode; intro?: string; docTitle?: string; meta?: ReactNode; actions?: ReactNode; children?: ReactNode }) {
  useDocumentTitle(docTitle ?? (typeof title === "string" ? title : undefined));
  return (
    <header className="flex shrink-0 flex-col gap-2.5 px-5 pt-5 pb-2.5">
      <div className="flex min-h-8 flex-wrap items-center gap-x-3 gap-y-1.5">
        <h1 className="flex min-w-0 items-center gap-2 text-xl font-bold tracking-[-0.015em]">{title}</h1>
        {meta && <div className="flex min-w-0 flex-wrap items-center gap-2 text-sm text-ink-3">{meta}</div>}
        {actions && <div className="ml-auto flex flex-wrap items-center gap-2">{actions}</div>}
      </div>
      {intro && <p className="-mt-1.5 max-w-[110ch] text-base text-ink-2">{intro}</p>}
      {children && <div className="flex flex-wrap items-center gap-2">{children}</div>}
    </header>
  );
}

export function Page({ children }: { children: ReactNode }) {
  return <div className="flex h-full min-h-0 flex-col">{children}</div>;
}

/**
 * Where a page scrolls. It starts at the same left edge as the title and takes the whole width.
 * It is a size container: a page puts its parts in columns with `@min-[…]:` or an auto-fill grid,
 * so that prose and forms keep a readable line without leaving the rest of the screen empty.
 */
export function Body({ className, children }: { width?: "read" | "table"; className?: string; children: ReactNode }) {
  return <div className="min-h-0 flex-1 overflow-y-auto px-5 pt-3 pb-10"><div className="@container"><div className={className}>{children}</div></div></div>;
}

/** The one look of a card. */
export const CARD = "rounded-xl border bg-surface shadow-card";

const CLAMP = { 1: "line-clamp-1", 2: "line-clamp-2", 3: "line-clamp-3", 6: "line-clamp-6" } as const;
/** A short preview that can be read in full without a pointer: the button is there only while something is cut. */
export function Clamp({ lines = 2, className, children }: { lines?: keyof typeof CLAMP; className?: string; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const [cut, setCut] = useState(false);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || open) return;
    const look = () => setCut(el.scrollHeight > el.clientHeight + 1);
    look();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(look);
    ro.observe(el);
    return () => ro.disconnect();
  }, [open, children]);
  return (
    <div className={cn("min-w-0", className)}>
      <div ref={ref} className={cn("[overflow-wrap:anywhere]", !open && CLAMP[lines])}>{children}</div>
      {(cut || open) && <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="relative z-1 rounded-sm text-xs font-medium text-accent hover:underline">{open ? tx("Show less") : tx("Show more")}</button>}
    </div>
  );
}

/** A titled card. */
export function Section({ title, count, actions, children, className, flush }: { title: ReactNode; count?: number; actions?: ReactNode; children: ReactNode; className?: string; flush?: boolean }) {
  return (
    <section className={cn("min-w-0 rounded-xl border bg-surface shadow-card", className)}>
      <div className="flex min-h-11 flex-wrap items-center gap-2 border-b px-4 py-1">
        <h2 className="min-w-0 text-base font-semibold [overflow-wrap:anywhere]">{title}</h2>
        {count !== undefined && <span className="tnum rounded-full bg-hover px-2 text-2xs font-medium text-ink-2">{count}</span>}
        {actions && <div className="ml-auto flex items-center gap-1.5">{actions}</div>}
      </div>
      <div className={flush ? undefined : "p-4"}>{children}</div>
    </section>
  );
}

export function KV({ items, className }: { items: [ReactNode, ReactNode][]; className?: string }) {
  return (
    <dl className={cn("grid grid-cols-[minmax(92px,auto)_minmax(0,1fr)] gap-x-4 gap-y-1.5", className)}>
      {items.map(([k, v], i) => (
        <div key={i} className="contents">
          <dt className="text-ink-3">{k}</dt>
          <dd className="flex min-w-0 flex-wrap items-center gap-1.5 [overflow-wrap:anywhere]">{v}</dd>
        </div>
      ))}
    </dl>
  );
}

export function useCopy() {
  const [done, setDone] = useState(false);
  const t = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(t.current), []);
  const copy = (text: string) => {
    void navigator.clipboard?.writeText(text).then(() => {
      setDone(true);
      clearTimeout(t.current);
      t.current = setTimeout(() => setDone(false), 1200);
    });
  };
  return { done, copy };
}

export function CopyButton({ text, className }: { text: string; className?: string }) {
  const { done, copy } = useCopy();
  return <button type="button" onClick={() => copy(text)} className={cn("inline-flex items-center gap-1 rounded-sm px-1 text-xs text-ink-3 hover:text-ink [&_svg]:size-3", className)}>{done ? <Check className="text-ok" /> : <Copy />}{done ? tx("Copied") : tx("Copy")}</button>;
}

export function CopyText({ text, label, className, short }: { text: string; label?: string; className?: string; short?: boolean }) {
  const { done, copy } = useCopy();
  return (
    <Tip content={done ? tx("Copied") : `${label ?? tx("Copy")}\n${text}`}>
      <button type="button" onClick={(e) => { e.stopPropagation(); copy(text); }} className={cn("group/c mono inline-flex min-w-0 items-center gap-1 rounded-sm text-left text-ink-2 hover:text-ink", className)}>
        <span className={short ? "truncate" : "min-w-0 [overflow-wrap:anywhere]"}>{short ? shortId(text) : text}</span>
        {done ? <Check className="size-3 shrink-0 text-ok" /> : <Copy className="size-3 shrink-0 opacity-0 group-hover/c:opacity-60 group-focus-visible/c:opacity-60" />}
      </button>
    </Tip>
  );
}

/** Untrusted text: rendered as text, wrapped, folded when long. */
export function TextBlock({ text, mono, max = 1200, className, truncated }: { text: string; mono?: boolean; max?: number; className?: string; truncated?: boolean }) {
  const [all, setAll] = useState(false);
  const long = text.length > max;
  return (
    <div className={className}>
      <pre className={cn(!all && "max-h-120", "overflow-auto rounded-md border bg-bg px-2.5 py-2 whitespace-pre-wrap [overflow-wrap:anywhere]", mono ? "mono" : "font-sans text-base")}>
        {long && !all ? `${text.slice(0, max)}…` : text}
      </pre>
      <div className="flex items-center gap-3">
        {long && <Button variant="link" size="sm" onClick={() => setAll(!all)}>{all ? tx("Show less") : tx("Show all ({0} characters)", text.length.toLocaleString("en-US"))}</Button>}
        {truncated && <span className="py-1 text-xs text-ink-3">{tx("Shortened by the collector. The rest was not stored.")}</span>}
      </div>
    </div>
  );
}

export function Json({ value, className }: { value: unknown; className?: string }) {
  return <TextBlock mono text={JSON.stringify(value, null, 2) ?? "null"} max={4000} className={className} />;
}

/** With `storeKey` (`amc.<place>.<name>`) the choice to have it open is remembered. */
export function Disclosure({ summary, children, defaultOpen, storeKey }: { summary: ReactNode; children: ReactNode; defaultOpen?: boolean; storeKey?: string }) {
  const [here, setHere] = useState(!!defaultOpen);
  const [kept, setKept] = useStored(storeKey ?? "amc.disclosure", !!defaultOpen);
  const open = storeKey ? kept : here;
  const setOpen = storeKey ? setKept : setHere;
  return (
    <div>
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="flex items-center gap-1 text-sm text-ink-2 hover:text-ink">
        <ChevronRight className={cn("size-3.5 transition-transform", open && "rotate-90")} aria-hidden />{summary}
      </button>
      {open && <div className="mt-1.5">{children}</div>}
    </div>
  );
}

export function Banner({ icon, children, action, tone = "neutral" }: { icon?: ReactNode; children: ReactNode; action?: ReactNode; tone?: "neutral" | "warn" }) {
  return (
    <div role="status" className={cn("flex min-h-8 shrink-0 flex-wrap items-center gap-2 border-b px-4 py-1 text-sm [&_svg]:size-3.5", tone === "warn" ? "bg-warn-soft text-ink" : "bg-hover text-ink-2")}>
      {icon}
      <span className="min-w-0">{children}</span>
      {action && <span className="ml-auto">{action}</span>}
    </div>
  );
}
