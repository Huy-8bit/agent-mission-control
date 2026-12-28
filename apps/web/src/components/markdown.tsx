import { memo, type ReactNode } from "react";
import Markdown, { type Components } from "react-markdown";
import remarkGfm from "remark-gfm";
import { Link } from "react-router";
import { CopyButton } from "@/components/layout";
import { Segmented } from "@/components/ui/controls";
import { cn } from "@/lib/cn";
import { useStored } from "@/lib/hooks";
import { tx } from "@/lib/i18n";

/** Only http(s) links are opened; anything else is shown as text. */
export const safeHref = (uri: string | null | undefined) => (uri && /^https?:\/\//i.test(uri) ? uri : null);

function External({ href, children }: { href?: string; children?: ReactNode }) {
  const to = safeHref(href);
  return to ? <a href={to} target="_blank" rel="noreferrer noopener">{children}</a> : <span>{children}{href ? ` (${href})` : ""}</span>;
}

// The text comes from an agent. HTML in it stays text, and no picture is loaded, because
// loading one would tell its server that somebody reads this.
const components: Components = {
  a: External,
  img: ({ alt, src }) => <span>[{alt || tx("picture")}{typeof src === "string" ? `: ${src}` : ""}]</span>,
  table: ({ children }) => <div className="md-table"><table>{children}</table></div>,
};
/** Pages of this app that the assistant may name. A link there only opens a page. */
const PAGE = /^\/(?:(?:tasks|sessions)(?:\/[0-9a-f-]{36})?|approvals|inbox|agents|activity|overview|projects|workspaces|repositories|knowledge|library|workflows|integrations|settings|factory\/(?:roles|workflows))$/;
const withPages: Components = {
  ...components,
  a: (p) => (p.href && PAGE.test(p.href) ? <Link to={p.href}>{p.children}</Link> : <External {...p} />),
};
const plugins = [remarkGfm];

export const Md = memo(function Md({ text, className, inner }: { text: string; className?: string; inner?: boolean }) {
  return <div className={cn("md", className)}><Markdown remarkPlugins={plugins} components={inner ? withPages : components}>{text}</Markdown></div>;
});

/** A finished text of an agent: formatted, with the original one click away. */
export function RichText({ text, truncated, className }: { text: string; truncated?: boolean; className?: string }) {
  const [view, setView] = useStored<"read" | "raw">("amc.richtext.view", "read");
  return (
    <div className={cn("rounded-md border bg-surface", className)}>
      <div className="flex items-center gap-2 border-b px-2 py-1">
        <Segmented label={tx("Show as")} value={view === "raw" ? "raw" : "read"} onChange={setView} options={[{ value: "read", label: tx("Formatted") }, { value: "raw", label: tx("Original text") }]} />
        <CopyButton text={text} className="ml-auto" />
      </div>
      {view !== "raw" ? <Md text={text} className="px-4 py-3" /> : <pre className="mono px-4 py-3 whitespace-pre-wrap [overflow-wrap:anywhere]">{text}</pre>}
      {truncated && <p className="border-t px-4 py-1.5 text-xs text-ink-3">{tx("Shortened by the collector. The rest was not stored.")}</p>}
    </div>
  );
}
