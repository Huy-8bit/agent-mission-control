import { X } from "lucide-react";
import { AlertDialog as A, Dialog as D, Popover as P, Tooltip as T } from "radix-ui";
import { useState, type ComponentProps, type ReactNode } from "react";
import { cn } from "@/lib/cn";
import { Button } from "./button";
import { tx } from "@/lib/i18n";

export const TooltipProvider = T.Provider;
export function Tip({ content, children, side = "top", asChild = true }: { content: ReactNode; children: ReactNode; side?: "top" | "right" | "bottom" | "left"; asChild?: boolean }) {
  if (!content) return <>{children}</>;
  return (
    <T.Root>
      <T.Trigger asChild={asChild}>{children}</T.Trigger>
      <T.Portal>
        <T.Content side={side} sideOffset={5} collisionPadding={8} className="z-60 max-w-80 animate-fade rounded-md bg-raised px-2 py-1.5 text-sm break-words whitespace-pre-line text-ink shadow-pop">
          {content}
        </T.Content>
      </T.Portal>
    </T.Root>
  );
}

export const Popover = P.Root;
export const PopoverTrigger = P.Trigger;
export const PopoverClose = P.Close;
export function PopoverContent({ className, ...p }: ComponentProps<typeof P.Content>) {
  return (
    <P.Portal>
      <P.Content sideOffset={5} align="start" collisionPadding={8} className={cn("z-50 animate-fade rounded-lg bg-raised shadow-pop outline-none", className)} {...p} />
    </P.Portal>
  );
}

const Overlay = () => <D.Overlay className="fixed inset-0 z-40 animate-fade bg-black/50" />;

export function Dialog({
  open, onOpenChange, title, description, children, footer, className,
}: { open: boolean; onOpenChange: (v: boolean) => void; title: ReactNode; description?: ReactNode; children: ReactNode; footer?: ReactNode; className?: string }) {
  return (
    <D.Root open={open} onOpenChange={onOpenChange}>
      <D.Portal>
        <Overlay />
        <D.Content
          {...(description ? {} : { "aria-describedby": undefined })}
          className={cn("fixed top-1/2 left-1/2 z-50 flex max-h-[min(88vh,860px)] w-[min(94vw,520px)] -translate-x-1/2 -translate-y-1/2 animate-fade flex-col rounded-xl bg-surface shadow-pop outline-none", className)}
        >
          <header className="flex items-start gap-3 border-b px-5 py-3.5">
            <div className="min-w-0 flex-1">
              <D.Title className="text-lg font-semibold">{title}</D.Title>
              {description && <D.Description className="mt-0.5 text-sm text-ink-2">{description}</D.Description>}
            </div>
            <D.Close asChild><Button variant="ghost" size="iconSm" aria-label={tx("Close")}><X /></Button></D.Close>
          </header>
          <div className="min-h-0 flex-1 overflow-y-auto px-5 py-4">{children}</div>
          {footer && <footer className="flex flex-wrap items-center justify-end gap-2 border-t px-5 py-3">{footer}</footer>}
        </D.Content>
      </D.Portal>
    </D.Root>
  );
}

/** Detail drawer. Not modal: the page behind stays usable. */
export function Drawer({
  open, onClose, title, actions, children, width = 460,
}: { open: boolean; onClose: () => void; title: ReactNode; actions?: ReactNode; children: ReactNode; width?: number }) {
  return (
    <D.Root open={open} onOpenChange={(v) => !v && onClose()} modal={false}>
      <D.Portal>
        <D.Content
          aria-describedby={undefined}
          data-drawer
          onInteractOutside={(e) => e.preventDefault()}
          style={{ width: `min(${width}px, 100vw)` }}
          className="fixed top-14 right-0 bottom-0 z-30 flex animate-sheet flex-col border-l border-line-strong bg-surface shadow-pop outline-none"
        >
          <header className="flex h-12 shrink-0 items-center gap-2 border-b px-4">
            <D.Title className="flex min-w-0 flex-1 items-center gap-2 font-semibold">{title}</D.Title>
            {actions}
            <D.Close asChild><Button variant="ghost" size="iconSm" aria-label={tx("Close")}><X /></Button></D.Close>
          </header>
          <div className="min-h-0 flex-1 overflow-y-auto">{children}</div>
        </D.Content>
      </D.Portal>
    </D.Root>
  );
}

export function ConfirmDialog({
  open, onOpenChange, title, children, confirmLabel, danger, onConfirm, busy,
}: { open: boolean; onOpenChange: (v: boolean) => void; title: string; children: ReactNode; confirmLabel: string; danger?: boolean; onConfirm: () => void; busy?: boolean }) {
  return (
    <A.Root open={open} onOpenChange={onOpenChange}>
      <A.Portal>
        <A.Overlay className="fixed inset-0 z-50 animate-fade bg-black/45" />
        <A.Content className="fixed top-1/2 left-1/2 z-50 w-[min(92vw,420px)] -translate-x-1/2 -translate-y-1/2 animate-fade rounded-xl bg-surface p-5 shadow-pop outline-none">
          <A.Title className="text-lg font-semibold">{title}</A.Title>
          <A.Description asChild><div className="mt-1.5 text-base text-ink-2">{children}</div></A.Description>
          <div className="mt-4 flex justify-end gap-2">
            <A.Cancel asChild><Button>{tx("Cancel")}</Button></A.Cancel>
            <Button variant={danger ? "dangerSolid" : "primary"} disabled={busy} onClick={onConfirm}>{confirmLabel}</Button>
          </div>
        </A.Content>
      </A.Portal>
    </A.Root>
  );
}

/** A button that asks first. */
export function ConfirmButton({
  title, body, confirmLabel, onConfirm, danger, children, ...button
}: { title: string; body: ReactNode; confirmLabel: string; onConfirm: () => void; danger?: boolean } & Omit<ComponentProps<typeof Button>, "title">) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button {...button} onClick={() => setOpen(true)}>{children}</Button>
      <ConfirmDialog open={open} onOpenChange={setOpen} title={title} confirmLabel={confirmLabel} danger={danger} onConfirm={() => { setOpen(false); onConfirm(); }}>
        {body}
      </ConfirmDialog>
    </>
  );
}
