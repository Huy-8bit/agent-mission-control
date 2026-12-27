import { Check } from "lucide-react";
import { DropdownMenu as M } from "radix-ui";
import type { ComponentProps } from "react";
import { cn } from "@/lib/cn";

export const Menu = M.Root;
export const MenuTrigger = M.Trigger;
export function MenuContent({ className, ...p }: ComponentProps<typeof M.Content>) {
  return (
    <M.Portal>
      <M.Content sideOffset={4} align="start" collisionPadding={8} className={cn("z-50 max-h-[min(420px,var(--radix-dropdown-menu-content-available-height))] min-w-44 animate-fade overflow-y-auto rounded-lg bg-raised p-1.5 shadow-pop", className)} {...p} />
    </M.Portal>
  );
}
const item = "relative flex min-h-8 select-none items-center gap-2 rounded-md px-2 py-1 text-base outline-none data-[disabled]:pointer-events-none data-[disabled]:opacity-45 data-[highlighted]:bg-hover [&_svg]:size-4 [&_svg]:shrink-0";
export function MenuItem({ className, danger, ...p }: ComponentProps<typeof M.Item> & { danger?: boolean }) {
  return <M.Item className={cn(item, danger && "text-err", className)} {...p} />;
}
export function MenuCheck({ children, className, ...p }: ComponentProps<typeof M.CheckboxItem>) {
  return (
    <M.CheckboxItem className={cn(item, "pr-7", className)} {...p}>
      {children}
      <M.ItemIndicator className="absolute right-2"><Check /></M.ItemIndicator>
    </M.CheckboxItem>
  );
}
export const MenuLabel = ({ className, ...p }: ComponentProps<typeof M.Label>) => <M.Label className={cn("px-2 py-1 text-xs font-medium text-ink-3", className)} {...p} />;
export const MenuSeparator = () => <M.Separator className="my-1 h-px bg-line" />;
