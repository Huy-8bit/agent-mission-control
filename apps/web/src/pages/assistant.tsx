import { MessageSquarePlus, PanelLeft } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { useConversations, useTask } from "@/api/queries";
import { ErrorState, RowSkeleton } from "@/components/states";
import { StatusIcon } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { SearchInput } from "@/components/ui/input";
import { AssistantChat, Face } from "@/features/assistant/chat";
import { ModeMenu } from "@/features/assistant/panel";
import { cn } from "@/lib/cn";
import { useDocumentTitle, useStored } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";
import { useUi } from "@/stores/ui";

/** The assistant with all of its conversations. */
export default function AssistantPage() {
  const { id } = useParams();
  const navigate = useNavigate();
  const to = useTo();
  const setAssistant = useUi((s) => s.setAssistant);
  const title = useTask(id).data?.title;
  const [list, setList] = useStored("amc.assistant.list", innerWidth >= 1024);
  useDocumentTitle(title ?? tx("Assistant"));
  // The window goes on with the conversation that was open here.
  useEffect(() => { setAssistant({ id, open: false, asked: false }); }, [id, setAssistant]);
  return (
    <div className="relative flex h-full min-h-0">
      {list && <Conversations current={id} />}
      <section aria-label={tx("Conversation with the assistant")} className="flex min-w-0 flex-1 flex-col">
        <header className="flex min-h-12 shrink-0 items-center gap-1.5 border-b bg-surface px-3 py-1">
          <Button variant="ghost" size="icon" aria-label={list ? tx("Hide the conversations") : tx("Show the conversations")} aria-expanded={list} onClick={() => setList(!list)}><PanelLeft /></Button>
          <Face />
          <h1 className="min-w-0 flex-1 font-semibold [overflow-wrap:anywhere]">{title ?? tx("Assistant")}</h1>
          <Button variant="ghost" disabled={!id} onClick={() => void navigate(to("/assistant"))}><MessageSquarePlus /><span className="max-sm:sr-only">{tx("New conversation")}</span></Button>
          <ModeMenu conversation={id} />
        </header>
        <AssistantChat id={id} onStarted={(n) => void navigate(to(`/assistant/${n}`))} onGone={() => void navigate(to("/assistant"), { replace: true })} autoFocus />
      </section>
    </div>
  );
}

function Conversations({ current }: { current: string | undefined }) {
  const q = useConversations();
  const to = useTo();
  const [text, setText] = useState("");
  const rows = useMemo(() => (q.data ?? []).filter((c) => c.title.toLowerCase().includes(text.trim().toLowerCase())), [q.data, text]);
  return (
    <nav aria-label={tx("Earlier conversations")} className="flex w-64 shrink-0 flex-col border-r bg-surface 2xl:w-80 max-md:absolute max-md:inset-y-0 max-md:left-0 max-md:z-20 max-md:shadow-pop">
      <div className="shrink-0 border-b p-2"><SearchInput value={text} onChange={setText} placeholder={tx("Find a conversation")} className="w-full" /></div>
      {!q.data ? (q.error ? <ErrorState error={q.error} retry={() => void q.refetch()} /> : <RowSkeleton rows={6} />) : (
        <ul className="min-h-0 flex-1 space-y-0.5 overflow-y-auto p-1.5">
          {rows.map((c) => (
            <li key={c.id}><Link to={to(`/assistant/${c.id}`)} aria-current={c.id === current ? "page" : undefined} title={c.title} className={cn("flex items-center gap-2 rounded-md px-2 py-1.5 hover:bg-hover", c.id === current && "bg-selected font-medium")}>
              {c.active_execution_id && <StatusIcon status="RUNNING" />}<span className="line-clamp-2 min-w-0 flex-1 [overflow-wrap:anywhere]">{c.title}</span><RelTime at={c.last_activity_at} className="tnum shrink-0 text-xs font-normal text-ink-3" /></Link></li>
          ))}
          {!rows.length && <li className="px-2 py-6 text-center text-sm text-ink-3">{text ? tx("Nothing found") : tx("Your conversations appear here.")}</li>}
        </ul>
      )}
    </nav>
  );
}
