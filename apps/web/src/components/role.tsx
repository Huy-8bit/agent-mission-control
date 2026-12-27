import { Bot, BookText, Compass, DraftingCompass, Hammer, HardHat, Microscope, Network, Palette, ScanEye, TestTube, Zap, type LucideIcon } from "lucide-react";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";
import { statusMeta, TONE_TEXT } from "@/lib/status";

export type RoleLook = { icon: LucideIcon; label: string; /** Background and foreground classes of the role. */ tint: string };
const look = (icon: LucideIcon, label: string, tint: string): RoleLook => ({ icon, label, tint });

// Roles differ by icon and word. Hue is reserved for state, so only the supervisor stands out a little.
const LEAD = "bg-selected text-ink";
const EXPLORER = look(Compass, tx("Explorer"), "bg-hover text-ink-2");
const ARCHITECT = look(DraftingCompass, tx("Architect"), "bg-hover text-ink-2");
const ROLES: Record<string, RoleLook> = {
  main: look(Network, tx("Main agent"), LEAD),
  supervisor: look(Network, tx("Supervisor"), LEAD),
  explorer: EXPLORER,
  explore: EXPLORER,
  analyst: look(Microscope, tx("Analyst"), "bg-hover text-ink-2"),
  architect: ARCHITECT,
  plan: ARCHITECT,
  implementer: look(Hammer, tx("Implementer"), "bg-hover text-ink-2"),
  "senior-implementer": look(HardHat, tx("Senior implementer"), "bg-hover text-ink-2"),
  "quick-editor": look(Zap, tx("Quick editor"), "bg-hover text-ink-2"),
  designer: look(Palette, tx("Designer"), "bg-hover text-ink-2"),
  reviewer: look(ScanEye, tx("Reviewer"), "bg-hover text-ink-2"),
  tester: look(TestTube, tx("Tester"), "bg-hover text-ink-2"),
  documenter: look(BookText, tx("Documenter"), "bg-hover text-ink-2"),
  "general-purpose": look(Bot, tx("General worker"), "bg-hover text-ink-2"),
};
const NEUTRAL = { icon: Bot, tint: "bg-hover text-ink-2" };

/** How a role looks everywhere: its icon, its word and its tint. A role that is not known keeps its own name. */
export function roleLook(role?: string | null, main?: boolean): RoleLook {
  const key = main ? "main" : (role ?? "").trim().toLowerCase().replace(/[\s_]+/g, "-");
  return Object.hasOwn(ROLES, key) ? (ROLES[key] as RoleLook) : { ...NEUTRAL, label: role?.trim() || tx("Agent") };
}

const SIZE = { sm: "size-6 rounded-md [&>svg]:size-3.5", md: "size-8 rounded-lg [&>svg]:size-4", lg: "size-11 rounded-xl [&>svg]:size-5.5" };

/**
 * A tile with the icon of a role. It says nothing to a screen reader, so a name has to stand next to it;
 * where none does, give the wrapping element one (`roleLook(role).label`). The state mark is read out.
 */
export function RoleAvatar({ role, main, status, size = "md", className }: { role?: string | null; main?: boolean; status?: string; size?: "sm" | "md" | "lg"; className?: string }) {
  const r = roleLook(role, main);
  const m = status ? statusMeta(status) : null;
  return (
    <span className={cn("relative inline-flex shrink-0 items-center justify-center", SIZE[size], r.tint, className)} title={r.label}>
      <r.icon aria-hidden strokeWidth={1.75} />
      {m && (
        <span className={cn("absolute -right-1 -bottom-1 flex items-center justify-center rounded-full bg-surface ring-1 ring-surface", size === "lg" ? "size-4.5" : "size-3.5")}>
          <m.icon aria-hidden className={cn(size === "lg" ? "size-3.5" : "size-3", TONE_TEXT[m.tone], m.spin && "animate-spin-slow")} strokeWidth={2.25} />
          <span className="sr-only">{m.label}</span>
        </span>
      )}
    </span>
  );
}
