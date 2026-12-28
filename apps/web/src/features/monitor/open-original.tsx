import { SquareTerminal } from "lucide-react";
import type { Session } from "@/api/types";
import { CopyText } from "@/components/layout";
import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/overlay";
import { useMachineWords } from "@/features/shell/machines";
import { clientCommand } from "@/features/tasks/place";
import { tx } from "@/lib/i18n";

const quote = (s: string) => (/^[\w./~-]+$/.test(s) ? s : `'${s.replaceAll("'", "'\\''")}'`);

/** The command that opens this conversation in the provider's own client. Null: there is none that is known to work. */
export function resumeCommand(s: Pick<Session, "provider" | "simulated" | "managed" | "external_id" | "cwd">): string | null {
  const command = clientCommand(s);
  return command && `${s.cwd ? `cd ${quote(s.cwd)} && ` : ""}${command}`;
}

export function OpenOriginal({ s }: { s: Session }) {
  const { place } = useMachineWords();
  const command = resumeCommand(s);
  if (!command) return null;
  const open = s.status === "ACTIVE" || s.status === "WAITING_FOR_APPROVAL";
  return (
    <Popover>
      <PopoverTrigger asChild><Button><SquareTerminal />{tx("Open the original")}</Button></PopoverTrigger>
      <PopoverContent className="w-[min(92vw,440px)] space-y-2 p-3">
        <p className="text-sm text-ink-2">{tx("Run this in a terminal on {0}. It opens the same conversation in the agent's own client.", place(s.machine.name))}</p>
        <div className="flex rounded-md border bg-bg px-2.5 py-2"><CopyText text={command} label={tx("Copy the command")} className="w-full [&>span]:text-left [&>span]:whitespace-normal [&>span]:[overflow-wrap:anywhere]" /></div>
        {!s.cwd && <p className="text-sm text-ink-3">{tx("The folder of this session is not known. Run the command in the folder where it was started.")}</p>}
        {open && <p className="text-sm text-warn">{tx("This session is working now. Open it a second time only when it has stopped.")}</p>}
      </PopoverContent>
    </Popover>
  );
}
