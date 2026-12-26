import type { InboxItem } from "@/api/types";
import { RelTime } from "@/components/time";
import { cn } from "@/lib/cn";
import { useWorkspaceFilter } from "@/lib/nav";
import { statusMeta, TONE_TEXT } from "@/lib/status";
import { usePlaces } from "../shell/place";
import { gist, headline, isMachineProblem, KINDS, statusOf } from "./kinds";

/** The content of one line of the inbox: what it is, about which task, and one line of detail. */
export function InboxLine({ i, compact }: { i: InboxItem; compact?: boolean }) {
  const k = KINDS[i.kind];
  const places = usePlaces(), here = useWorkspaceFilter();
  const m = isMachineProblem(i) ? { label: "", tone: k.tone } : statusMeta(statusOf(i));
  const where = [!here && places.workspace(i.workspace_id), i.agent_name].filter(Boolean).join(" · ");
  return (
    <>
      <k.icon className={cn("mt-0.5 size-4 shrink-0", TONE_TEXT[m.tone])} strokeWidth={1.75} aria-hidden />
      <span className="min-w-0 flex-1">
        <span className="flex items-baseline gap-2">
          <span className="min-w-0 flex-1 truncate font-medium text-ink" title={headline(i)}>{headline(i)}</span>
          <RelTime at={i.at} className="tnum shrink-0 text-xs font-normal text-ink-3" />
        </span>
        <span className="flex min-w-0 gap-1.5 text-sm text-ink-2">{m.label && (compact || m.label !== statusMeta("NEEDS_ANSWER").label) && <span className={cn("shrink-0", TONE_TEXT[m.tone])}>{m.label}</span>}<span className="truncate" title={gist(i)}>{gist(i)}</span></span>
        {!compact && where && <span className="block truncate text-xs text-ink-3">{where}</span>}
      </span>
    </>
  );
}
