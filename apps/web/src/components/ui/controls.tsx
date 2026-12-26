import { Check, ChevronDown } from "lucide-react";
import { Checkbox as C, Select as S, Switch as W, Tabs as T, ToggleGroup as G } from "radix-ui";
import type { ComponentProps, ReactNode } from "react";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";

export type Option = { value: string; label: ReactNode; text?: string; hint?: ReactNode; disabled?: boolean };
const NONE = "__none";

/** Single choice. `placeholder` doubles as the "no value" entry when `clearable`. */
export function Select({
  value, onChange, options, placeholder = tx("Select"), clearable, className, size = "md", label, ...aria
}: {
  value: string | undefined;
  onChange: (v: string | undefined) => void;
  options: Option[];
  placeholder?: string;
  clearable?: boolean;
  className?: string;
  size?: "sm" | "md";
  label?: string;
  id?: string;
  "aria-describedby"?: string;
  "aria-invalid"?: true;
  disabled?: boolean;
}) {
  const known = options.some((o) => o.value === value);
  return (
    <S.Root value={value && known ? value : clearable ? NONE : ""} onValueChange={(v) => onChange(v === NONE ? undefined : v)} disabled={aria.disabled}>
      <S.Trigger
        id={aria.id}
        aria-label={label}
        aria-describedby={aria["aria-describedby"]}
        aria-invalid={aria["aria-invalid"]}
        className={cn(
          "inline-flex min-w-0 items-center justify-between gap-1.5 rounded-md border border-line-strong bg-surface px-2.5 text-left text-ink hover:bg-hover disabled:opacity-50 aria-invalid:border-err data-[placeholder]:text-ink-3",
          size === "sm" ? "h-8 text-sm" : "h-8 w-full text-base",
          className,
        )}
      >
        <span className="min-w-0 truncate"><S.Value placeholder={placeholder} /></span>
        <ChevronDown className="size-3 shrink-0 text-ink-3" aria-hidden />
      </S.Trigger>
      <S.Portal>
        <S.Content position="popper" sideOffset={4} collisionPadding={8} className="z-60 max-h-[min(360px,var(--radix-select-content-available-height))] max-w-[min(90vw,480px)] min-w-(--radix-select-trigger-width) animate-fade overflow-hidden rounded-lg bg-raised shadow-pop">
          <S.Viewport className="p-1">
            {clearable && <SelectRow value={NONE} label={placeholder} muted />}
            {options.map((o) => <SelectRow key={o.value} {...o} />)}
            {!options.length && !clearable && <p className="px-2 py-1.5 text-sm text-ink-3">{tx("Nothing to choose")}</p>}
          </S.Viewport>
        </S.Content>
      </S.Portal>
    </S.Root>
  );
}
function SelectRow({ value, label, text, hint, disabled, muted }: Option & { muted?: boolean }) {
  return (
    <S.Item value={value} textValue={text ?? (typeof label === "string" ? label : undefined)} disabled={disabled} className="relative flex min-h-7 select-none flex-col justify-center rounded-md py-1 pr-7 pl-2 text-base outline-none data-[disabled]:opacity-50 data-[highlighted]:bg-hover">
      <S.ItemText><span className={cn(muted && "text-ink-3")}>{label}</span></S.ItemText>
      {hint && <span className="text-xs text-ink-3">{hint}</span>}
      <S.ItemIndicator className="absolute top-1.5 right-2"><Check className="size-3.5" /></S.ItemIndicator>
    </S.Item>
  );
}

export function Checkbox({ className, ...p }: ComponentProps<typeof C.Root>) {
  return (
    <C.Root className={cn("flex size-4 shrink-0 items-center justify-center rounded-sm border border-line-strong bg-surface data-[state=checked]:border-ink data-[state=checked]:bg-ink data-[state=checked]:text-bg disabled:opacity-50", className)} {...p}>
      <C.Indicator><Check className="size-3" strokeWidth={3} /></C.Indicator>
    </C.Root>
  );
}

export function Switch({ className, ...p }: ComponentProps<typeof W.Root>) {
  return (
    <W.Root className={cn("relative h-5 w-9 shrink-0 rounded-full border border-line-strong bg-hover transition-colors data-[state=checked]:border-ink data-[state=checked]:bg-ink disabled:opacity-50", className)} {...p}>
      <W.Thumb className="block size-3.5 translate-x-0.5 rounded-full bg-ink-2 transition-transform data-[state=checked]:translate-x-4.5 data-[state=checked]:bg-bg" />
    </W.Root>
  );
}

export function SwitchRow({ label, help, ...p }: { label: string; help?: ReactNode } & ComponentProps<typeof Switch>) {
  return (
    <label className="flex cursor-pointer items-start justify-between gap-4 py-1.5">
      <span className="min-w-0">
        <span className="block font-medium">{label}</span>
        {help && <span className="block text-sm text-ink-3">{help}</span>}
      </span>
      <Switch aria-label={label} className="mt-0.5" {...p} />
    </label>
  );
}

export const Tabs = T.Root;
export const TabsContent = ({ className, ...p }: ComponentProps<typeof T.Content>) => <T.Content className={cn("outline-none", className)} {...p} />;
export function TabsList({ className, ...p }: ComponentProps<typeof T.List>) {
  return <T.List className={cn("flex shrink-0 gap-4 overflow-x-auto border-b px-5 [scrollbar-width:none]", className)} {...p} />;
}
export function Tab({ children, count, className, ...p }: ComponentProps<typeof T.Trigger> & { count?: number | null }) {
  return (
    <T.Trigger className={cn("-mb-px flex h-10 shrink-0 items-center gap-1.5 border-b-2 border-transparent text-ink-2 hover:text-ink data-[state=active]:border-ink data-[state=active]:font-semibold data-[state=active]:text-ink [&_svg]:size-4 [&_svg]:shrink-0", className)} {...p}>
      {children}
      {!!count && <span className="tnum rounded-full bg-hover px-1.5 text-2xs font-medium text-ink-2">{count}</span>}
    </T.Trigger>
  );
}

/** Segmented control for views and modes. */
export function Segmented<V extends string>({
  value, onChange, options, label,
}: { value: V; onChange: (v: V) => void; options: { value: V; label: ReactNode; title?: string }[]; label: string }) {
  return (
    <G.Root type="single" aria-label={label} value={value} onValueChange={(v) => v && onChange(v as V)} className="inline-flex h-8 shrink-0 items-stretch gap-0.5 rounded-md border bg-hover p-0.5">
      {options.map((o) => (
        <G.Item key={o.value} value={o.value} title={o.title} aria-label={o.title} className="flex items-center gap-1.5 rounded-sm px-2.5 text-sm text-ink-2 hover:text-ink data-[state=on]:bg-raised data-[state=on]:font-medium data-[state=on]:text-ink data-[state=on]:shadow-card [&_svg]:size-3.5">
          {o.label}
        </G.Item>
      ))}
    </G.Root>
  );
}
