import { ArrowRight, CircleCheckBig } from "lucide-react";
import { Fragment, type ReactNode } from "react";
import { RoleAvatar } from "@/components/role";
import { tx } from "@/lib/i18n";

/** How a task is done, as a picture: the same four steps wherever it has to be explained. */
export function HowItWorks({ className }: { className?: string }) {
  const steps: { title: string; text: string; art: ReactNode }[] = [
    { title: tx("The supervisor splits the task"), text: tx("It decides the parts and who does each one."), art: <RoleAvatar main /> },
    { title: tx("Workers work at the same time"), text: tx("Each has a role and the model that fits it."), art: <span className="flex gap-1"><RoleAvatar role="explorer" /><RoleAvatar role="implementer" /><RoleAvatar role="designer" /></span> },
    { title: tx("An independent check"), text: tx("Another agent reviews or tests the work."), art: <span className="flex gap-1"><RoleAvatar role="reviewer" /><RoleAvatar role="tester" /></span> },
    { title: tx("The result comes to you"), text: tx("You look at it and decide."), art: <span className="flex size-8 items-center justify-center rounded-lg bg-ok-soft text-ok"><CircleCheckBig className="size-4" strokeWidth={1.75} aria-hidden /></span> },
  ];
  return (
    <ol aria-label={tx("How a task is done")} className={`flex flex-col gap-1.5 md:flex-row md:items-stretch ${className ?? ""}`}>
      {steps.map((s, i) => (
        <Fragment key={s.title}>
          {i > 0 && <li aria-hidden className="flex items-center justify-center text-ink-3"><ArrowRight className="size-4 max-md:rotate-90" /></li>}
          <li className="flex min-w-0 flex-1 flex-col items-center gap-1.5 rounded-lg border bg-surface px-3 py-3 text-center max-md:flex-row max-md:gap-3 max-md:py-2 max-md:text-left">
            <span className="flex shrink-0 justify-center max-md:w-26">{s.art}</span>
            <span className="min-w-0">
              <span className="block text-sm font-semibold">{s.title}</span>
              <span className="mt-1 block text-xs text-ink-3">{s.text}</span>
            </span>
          </li>
        </Fragment>
      ))}
    </ol>
  );
}
