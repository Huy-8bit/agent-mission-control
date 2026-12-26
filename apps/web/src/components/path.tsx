import { useState } from "react";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";
import { CopyButton } from "./layout";

const parts = (path: string) => path.split(/[\\/]/).filter(Boolean);
/** The name of a file or folder. A text without a path stays as it is. */
export const lastPart = (path: string) => (/^[~.]?[\\/]|^[A-Za-z]:\\|^[\w.-]+(\/[\w.-]+)+$/.test(path) ? (parts(path).at(-1) ?? path) : path);

/** A folder by its last two names. A click shows the whole path, with a button to copy it. */
export function PathText({ path, className }: { path: string; className?: string }) {
  const [open, setOpen] = useState(false);
  const short = parts(path).slice(-2).join("/");
  return (
    <span className={cn("inline-flex max-w-full min-w-0 items-center gap-1", className)}>
      <button type="button" aria-expanded={open} aria-label={open ? undefined : tx("Show the whole path of {0}", short)} onClick={() => setOpen(!open)} className={cn("mono min-w-0 rounded-sm text-left text-ink-2 hover:text-ink hover:underline", open ? "[overflow-wrap:anywhere]" : "truncate")}>{open ? path : short}</button>
      {open && <CopyButton text={path} />}
    </span>
  );
}
