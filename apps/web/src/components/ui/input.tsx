import { Search, X } from "lucide-react";
import { useEffect, useId, useRef, type ComponentProps, type ReactNode } from "react";
import { cn } from "@/lib/cn";
import { isTyping, overlayOpen } from "@/lib/hooks";
import { tx } from "@/lib/i18n";

const field =
  "w-full rounded-md border border-line-strong bg-surface px-2.5 text-base text-ink outline-none transition-colors focus-visible:border-accent focus-visible:outline-2 focus-visible:outline-offset-0 disabled:opacity-50 aria-invalid:border-err";

export function Input({ className, ...p }: ComponentProps<"input">) {
  return <input className={cn(field, "h-8", className)} {...p} />;
}
export function Textarea({ className, ...p }: ComponentProps<"textarea">) {
  return <textarea className={cn(field, "min-h-18 resize-y py-1.5", className)} {...p} />;
}

/** Label, control, help and error, wired together for assistive technology. */
export function Field({
  label, help, error, required, children, className,
}: {
  label: string;
  help?: ReactNode;
  error?: string;
  required?: boolean;
  className?: string;
  children: (p: { id: string; "aria-describedby"?: string; "aria-invalid"?: true }) => ReactNode;
}) {
  const id = useId();
  const describedBy = error || help ? `${id}-d` : undefined;
  return (
    <div className={cn("flex min-w-0 flex-col gap-1", className)}>
      <label htmlFor={id} className="text-sm font-medium text-ink-2">
        {label}
        {required && <span className="text-err" aria-hidden> *</span>}
      </label>
      {children({ id, "aria-describedby": describedBy, "aria-invalid": error ? true : undefined })}
      {error ? (
        <p id={describedBy} role="alert" className="text-xs text-err">{error}</p>
      ) : (
        help && <p id={describedBy} className="text-xs text-ink-3">{help}</p>
      )}
    </div>
  );
}

/** `/` focuses the search box marked as the page's main one. */
export function SearchInput({
  value, onChange, placeholder = tx("Search"), className, main,
}: { value: string; onChange: (v: string) => void; placeholder?: string; className?: string; main?: boolean }) {
  const ref = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (!main) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "/" || e.metaKey || e.ctrlKey || isTyping(e.target) || overlayOpen()) return;
      e.preventDefault();
      ref.current?.select();
      ref.current?.focus();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [main]);
  return (
    <div className={cn("relative w-56", className)}>
      <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-ink-3" aria-hidden />
      <input
        ref={ref}
        type="text"
        role="searchbox"
        aria-label={placeholder}
        placeholder={placeholder}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key !== "Escape") return;
          if (value) onChange("");
          else ref.current?.blur();
          e.stopPropagation();
        }}
        className={cn(field, "h-8 pr-7 pl-8 text-sm")}
      />
      {value ? (
        <button type="button" aria-label={tx("Clear search")} onClick={() => onChange("")} className="absolute top-1/2 right-1.5 -translate-y-1/2 rounded p-0.5 text-ink-3 hover:text-ink">
          <X className="size-3" />
        </button>
      ) : (
        main && <kbd className="pointer-events-none absolute top-1/2 right-2 -translate-y-1/2 font-mono text-2xs text-ink-3">/</kbd>
      )}
    </div>
  );
}
