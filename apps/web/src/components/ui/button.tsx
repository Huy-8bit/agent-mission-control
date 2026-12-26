import { cva, type VariantProps } from "class-variance-authority";
import { Slot } from "radix-ui";
import type { ComponentProps } from "react";
import { cn } from "@/lib/cn";

export const buttonStyles = cva(
  "inline-flex shrink-0 select-none items-center justify-center gap-1.5 whitespace-nowrap rounded-md border font-medium transition-colors disabled:pointer-events-none disabled:opacity-45 aria-disabled:cursor-not-allowed aria-disabled:opacity-45 [&_svg]:size-3.5 [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        default: "border-line-strong bg-raised text-ink hover:bg-hover",
        primary: "border-ink bg-ink text-bg hover:opacity-88",
        ghost: "border-transparent text-ink-2 hover:bg-hover hover:text-ink",
        danger: "border-line-strong bg-raised text-err hover:border-err hover:bg-err/10",
        dangerSolid: "border-err bg-err text-white hover:opacity-90 dark:text-bg",
        link: "h-auto! border-transparent px-0! text-accent hover:underline",
      },
      size: { sm: "h-6 px-2 text-xs", md: "h-7 px-2.5 text-sm", lg: "h-8 px-3 text-base", icon: "size-7", iconSm: "size-6" },
    },
    defaultVariants: { variant: "default", size: "md" },
  },
);

export type ButtonProps = ComponentProps<"button"> & VariantProps<typeof buttonStyles> & { asChild?: boolean };

export function Button({ className, variant, size, asChild, type, ...props }: ButtonProps) {
  const Comp = asChild ? Slot.Root : "button";
  return <Comp type={asChild ? undefined : (type ?? "button")} className={cn(buttonStyles({ variant, size }), className)} {...props} />;
}
