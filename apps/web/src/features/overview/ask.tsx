import { ArrowRight, Network } from "lucide-react";
import { useId, useState, type FormEvent } from "react";
import { RoleAvatar } from "@/components/role";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/input";
import { tx } from "@/lib/i18n";
import { useWhere } from "@/lib/nav";
import { openTaskDraft, titleOf } from "../tasks/draft";

/** The way in for a new request: the person's own words, then the usual dialog with every choice visible. */
export function AskBox() {
  const id = useId();
  const [text, setText] = useState("");
  const where = useWhere();
  const words = text.trim();
  const hand = (e?: FormEvent) => {
    e?.preventDefault();
    if (words) openTaskDraft({ title: titleOf(words), description: words, workspace_id: where.workspace_id, project_id: where.project_id });
  };
  return (
    <form onSubmit={hand} className="rounded-xl border border-line-strong bg-surface p-4 shadow-card sm:p-5">
      <div className="mb-2.5 flex items-center gap-3">
        <label htmlFor={id} className="min-w-0 flex-1 text-lg font-semibold tracking-[-0.01em]">{tx("What should be done?")}</label>
        <span aria-hidden className="flex shrink-0 -space-x-1.5 max-sm:hidden"><RoleAvatar main size="sm" /><RoleAvatar role="implementer" size="sm" /><RoleAvatar role="tester" size="sm" /></span>
      </div>
      <Textarea id={id} value={text} rows={3} className="w-full text-base" placeholder={tx("For example: add a CSV export to the order list, with tests")}
        onChange={(e) => setText(e.target.value)} onKeyDown={(e) => { if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) hand(e); }} />
      <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-2.5">
        <p className="flex min-w-0 flex-1 basis-64 items-start gap-2 text-sm text-ink-2"><Network className="mt-0.5 size-4 shrink-0 text-ink-3" aria-hidden />{tx("A supervisor splits the task among workers. Only one short question goes to a single agent. You see every choice before it starts.")}</p>
        <Button type="submit" variant="primary" size="lg" disabled={!words} className="ml-auto max-sm:w-full">{tx("Hand over")}<ArrowRight /></Button>
      </div>
    </form>
  );
}
