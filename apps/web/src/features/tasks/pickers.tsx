import { Command } from "cmdk";
import { ChevronDown, X } from "lucide-react";
import { useState, type ReactNode } from "react";
import { useSessions, useTask, useTasks } from "@/api/queries";
import { Status } from "@/components/status";
import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/overlay";
import { shortId } from "@/lib/format";
import { useDebounced } from "@/lib/hooks";
import { tx } from "@/lib/i18n";

type Base = { exclude?: string[]; workspace?: string; trigger: ReactNode; onPick: (id: string, title: string) => void };

function Picker({ trigger, placeholder, text, setText, busy, children }: { trigger: ReactNode; placeholder: string; text: string; setText: (s: string) => void; busy: boolean; children: (close: () => void) => ReactNode }) {
  const [open, setOpen] = useState(false);
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>{trigger}</PopoverTrigger>
      <PopoverContent className="z-60 w-90">
        <Command shouldFilter={false} label={placeholder}>
          <Command.Input autoFocus value={text} onValueChange={setText} placeholder={placeholder} className="h-9 w-full border-b bg-transparent px-3 outline-none" />
          <Command.List className="max-h-70 overflow-y-auto p-1">
            <Command.Empty className="py-6 text-center text-sm text-ink-3">{busy ? tx("Searching") : tx("Nothing found")}</Command.Empty>
            {children(() => setOpen(false))}
          </Command.List>
        </Command>
      </PopoverContent>
    </Popover>
  );
}
const row = "flex h-7.5 cursor-pointer items-center gap-2 rounded-md px-2 data-[selected=true]:bg-hover";

export function TaskPicker({ exclude = [], workspace, trigger, onPick }: Base) {
  const [text, setText] = useState("");
  const q = useTasks({ q: useDebounced(text.trim(), 180), workspace_id: workspace }, 20);
  return (
    <Picker trigger={trigger} placeholder={tx("Find a task")} text={text} setText={setText} busy={q.isFetching}>
      {(close) => q.rows.filter((t) => !exclude.includes(t.id)).slice(0, 40).map((t) => (
        <Command.Item key={t.id} value={t.id} className={row} onSelect={() => { onPick(t.id, t.title); close(); }}><Status status={t.status} compact /><span className="min-w-0 py-0.5 [overflow-wrap:anywhere]">{t.title}</span></Command.Item>
      ))}
    </Picker>
  );
}

export function SessionPicker({ exclude = [], workspace, trigger, onPick }: Base) {
  const [text, setText] = useState("");
  const q = useSessions({ q: useDebounced(text.trim(), 180), workspace_id: workspace }, 20);
  return (
    <Picker trigger={trigger} placeholder={tx("Find a session")} text={text} setText={setText} busy={q.isFetching}>
      {(close) => q.rows.filter((s) => !exclude.includes(s.id)).slice(0, 40).map((s) => (
        <Command.Item key={s.id} value={s.id} className={row} onSelect={() => { onPick(s.id, s.title ?? shortId(s.external_id)); close(); }}>
          <Status status={s.status} compact /><span className="min-w-0 py-0.5 [overflow-wrap:anywhere]">{s.title ?? tx("Session {0}", shortId(s.external_id))}</span><span className="ml-auto shrink-0 text-xs text-ink-3">{s.repository?.name}</span>
        </Command.Item>
      ))}
    </Picker>
  );
}

export function TaskName({ id }: { id: string }) {
  const q = useTask(id);
  return <span className="min-w-0 [overflow-wrap:anywhere]">{q.data?.title ?? shortId(id)}</span>;
}

/** One optional task, as a form control. */
export function TaskField({ value, onChange, workspace, exclude, placeholder, ...aria }: { value: string; onChange: (id: string) => void; workspace?: string; exclude?: string[]; placeholder: string; id?: string }) {
  return (
    <div className="flex gap-1">
      <TaskPicker workspace={workspace} exclude={exclude} onPick={onChange} trigger={<Button id={aria.id} className="min-w-0 flex-1 justify-between bg-surface text-base font-normal">{value ? <TaskName id={value} /> : <span className="text-ink-3">{placeholder}</span>}<ChevronDown className="text-ink-3" /></Button>} />
      {value && <Button variant="ghost" size="icon" aria-label={tx("Clear")} onClick={() => onChange("")}><X /></Button>}
    </div>
  );
}
