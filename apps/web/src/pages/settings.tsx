import { Check, Copy, KeyRound, Pencil, Plus, RefreshCw, RotateCw, ServerCog, TriangleAlert } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { Link, Navigate, useParams } from "react-router";
import { toast } from "sonner";
import type { Machine, Settings, Token } from "@/api/types";
import { errorText, useAudit, useCreateToken, useDeadLetters, useIsAdmin, useMachines, useRenameMachine, useRetryDeadLetter, useRevokeToken, useSaveSettings, useSettings, useSystem, useTokens, useWorkspaces } from "@/api/queries";
import { ChooseFolder } from "@/features/tasks/exec-fields";
import { Body, CARD, CopyText, Disclosure, Json, KV, PageHeader, Section, useCopy } from "@/components/layout";
import { Empty, ErrorState, Gate, RowSkeleton } from "@/components/states";
import { StatusIcon, Unknown, Val } from "@/components/status";
import { RelTime } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Segmented, Select, SwitchRow } from "@/components/ui/controls";
import { Field, Input } from "@/components/ui/input";
import { ConfirmButton, Dialog } from "@/components/ui/overlay";
import { workspaceName } from "@/features/shell/place";
import { DENSITIES, THEMES } from "@/features/shell/topbar";
import { AppUpdate } from "@/features/app/update";
import { PowerControls } from "@/features/power/controls";
import { SettingsFrame } from "@/features/settings/frame";
import { SettingsForm } from "@/features/workspaces/settings-form";
import { cn } from "@/lib/cn";
import { formatBytes, formatDuration, formatInt, plural } from "@/lib/format";
import { useNames, useTo } from "@/lib/nav";
import { lang, setLang, tx, type Lang } from "@/lib/i18n";
import { useDensity, useTheme, type Density, type ThemeChoice } from "@/stores/ui";

const SECTIONS: { id: string; label: string; help: string; body: () => ReactNode }[] = [
  { id: "appearance", label: tx("Appearance"), help: tx("How Mission Control looks in this browser"), body: Appearance },
  { id: "machines", label: tx("Machines"), help: tx("The computers that run agents, whether they are connected, and putting them to sleep or switching them off"), body: Machines },
  { id: "execution", label: tx("Execution"), help: tx("How many tasks may run at once, and how long one waits for your answer"), body: ExecutionSettings },
  { id: "retention", label: tx("Retention"), help: tx("How long history and files are kept before they are removed"), body: Retention },
  { id: "notifications", label: tx("Notifications"), help: tx("Choose what you want to be told about"), body: NotificationSettings },
  { id: "tokens", label: tx("Tokens"), help: tx("Secret keys that let a machine, a chat client or a person connect"), body: Tokens },
  { id: "audit", label: tx("Audit log"), help: tx("A record of every change: who did what, and when"), body: Audit },
  { id: "dead-letters", label: tx("Dead letters"), help: tx("Reports from agents that could not be saved. Normally this is empty"), body: DeadLetters },
  { id: "system", label: tx("System health"), help: tx("Whether the parts of Mission Control work, and its updates"), body: SystemHealth },
];

export default function SettingsPage() {
  const { section = "appearance" } = useParams();
  const to = useTo();
  const s = SECTIONS.find((x) => x.id === section);
  if (!s) return <Navigate to={to("/settings/appearance")} replace />;
  return (
    <SettingsFrame>
      <PageHeader title={s.label} intro={s.help} docTitle={tx("{0} settings", s.label)} />
      <Body><s.body key={s.id} /></Body>
    </SettingsFrame>
  );
}

// ---- appearance

const Choice = ({ label, help, children }: { label: string; help: string; children: ReactNode }) => (
  <div className={cn(CARD, "flex flex-col items-start justify-between gap-3 p-4")}><div className="min-w-0"><p className="font-medium">{label}</p><p className="text-sm text-ink-3">{help}</p></div>{children}</div>
);
function Appearance() {
  const theme = useTheme();
  const { density, setDensity } = useDensity();
  return (
    <div className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,360px),1fr))] gap-4">
        <Choice label={tx("Theme")} help={tx("Follow the system, or always dark or light.")}><Segmented<ThemeChoice> label={tx("Theme")} value={theme.choice} onChange={theme.setChoice} options={THEMES.map((t) => ({ value: t.id, label: <><t.icon />{t.label}</> }))} /></Choice>
        <Choice label={tx("Density")} help={tx("Compact shows more rows at the same time.")}><Segmented<Density> label={tx("Density")} value={density} onChange={setDensity} options={DENSITIES.map((d) => ({ value: d.id, label: <><d.icon />{d.label}</> }))} /></Choice>
        <Choice label={tx("Language")} help={tx("Changing it loads the page again.")}><Segmented<Lang> label={tx("Language of the interface")} value={lang} onChange={setLang} options={[{ value: "vi", label: "Tiếng Việt" }, { value: "en", label: "English" }]} /></Choice>
    </div>
  );
}

// ---- machines

function Machines() {
  const q = useMachines();
  return <Gate q={q}>{(rows) => rows.length ? <div className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,720px),1fr))] items-start gap-4">{rows.map((m) => <MachineCard key={m.id} m={m} />)}</div> : <Empty icon={ServerCog} title={tx("No machines")}>{tx("A machine appears when its collector connects. The steps are under Integrations.")}</Empty>}</Gate>;
}
function MachineCard({ m }: { m: Machine }) {
  const [edit, setEdit] = useState(false);
  const [name, setName] = useState(m.display_name);
  const rename = useRenameMachine();
  const admin = useIsAdmin();
  const h = m.health;
  const n = (v: number | undefined, f: (x: number) => string = formatInt) => (v === undefined ? <Unknown why={tx("The collector does not report this.")} /> : <span className="tnum">{f(v)}</span>);
  return (
    <Section title={<span className="flex items-center gap-2"><StatusIcon status={m.connected ? "COMPLETED" : "STALE"} />{m.display_name || m.hostname}<span className="font-normal text-ink-3">{m.connected ? tx("Connected") : <>{tx("Offline, last seen")} <RelTime at={m.last_seen_at} className="tnum" /></>}</span></span>} actions={admin && <Button size="sm" variant="ghost" onClick={() => { setName(m.display_name); setEdit(true); }}><Pencil />{tx("Rename")}</Button>}>
      {h.last_error && <p className="mb-3 flex items-start gap-2 text-err"><TriangleAlert className="mt-0.5 size-3.5 shrink-0" /><span className="mono [overflow-wrap:anywhere]">{h.last_error}</span></p>}
      <PowerControls m={m} />
      <div className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,320px),1fr))] items-start gap-x-8 gap-y-3">
        <KV items={[
          [tx("Host"), <span key="h" className="mono">{m.hostname}</span>], [tx("Operating system"), `${m.os} ${m.arch}`], [tx("Collector"), <span key="v" className="mono">{m.collector_version}</span>],
          [tx("Uptime"), n(h.uptime_sec, (x) => formatDuration(x * 1000) ?? "")], [tx("Memory"), n(h.rss_bytes, formatBytes)], [tx("Capture level"), <Val key="c">{h.capture === "metadata" ? tx("Metadata only, no content") : h.capture === "standard" ? tx("Standard, redacted and shortened") : null}</Val>],
        ]} />
        <KV items={[
          [tx("Events sent"), n(h.sent_events)], [tx("Waiting to send"), <span key="q">{n(h.queued_events)}{h.queued_bytes !== undefined && <span className="text-ink-3"> ({formatBytes(h.queued_bytes)})</span>}</span>],
          [tx("Dropped"), h.dropped_events ? <span key="d" className="tnum text-err">{formatInt(h.dropped_events)}</span> : n(h.dropped_events)],
          [tx("Execution"), <Val key="e">{h.execution_enabled === undefined ? null : h.execution_enabled ? tx("On, {0} of {1} running", h.running_executions ?? "?", h.max_executions ?? "?") : tx("Off in the collector's config")}</Val>],
          [tx("Allowed directories"), h.allowed_roots?.length ? <span key="r" className="mono flex flex-col">{h.allowed_roots.map((r) => <span key={r}>{r}</span>)}</span> : <span key="r" className="text-ink-3">{tx("None")}</span>],
          ...(admin && m.connected ? [["", <ChooseFolder key="f" machineId={m.id} label={tx("Allow a folder…")} />] as [string, ReactNode]] : []),
          ["ID", <CopyText key="i" text={m.id} short />],
        ]} />
      </div>
      <Dialog open={edit} onOpenChange={setEdit} title={tx("Rename machine")} footer={<><Button onClick={() => setEdit(false)}>{tx("Cancel")}</Button><Button variant="primary" disabled={!name.trim() || rename.isPending} onClick={() => rename.mutate({ id: m.id, display_name: name.trim() }, { onSuccess: () => setEdit(false) })}>{tx("Rename")}</Button></>}>
        <Field label={tx("Name")} help={tx("The host name stays {0}.", m.hostname)}>{(p) => <Input {...p} autoFocus value={name} onChange={(e) => setName(e.target.value)} />}</Field>
      </Dialog>
    </Section>
  );
}

// ---- global settings

function SettingsEditor({ title, check, children }: { title: string; check?: (s: Settings) => boolean; children: (s: Settings, set: (p: Partial<Settings>) => void, disabled: boolean) => ReactNode }) {
  const q = useSettings();
  const save = useSaveSettings();
  const admin = useIsAdmin();
  const [s, setS] = useState<Settings>();
  useEffect(() => { if (q.data) setS(q.data); }, [q.data]);
  return (
    <Gate q={q}>
      {(saved) => {
        const cur = s ?? saved;
        const dirty = JSON.stringify(cur) !== JSON.stringify(saved);
        return (
          <Section title={title} actions={admin && dirty && <><Button size="sm" variant="ghost" onClick={() => setS(saved)}>{tx("Reset")}</Button><Button size="sm" variant="primary" disabled={save.isPending || check?.(cur) === false} onClick={() => save.mutate(cur)}>{tx("Save")}</Button></>}>
            <div className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,300px),1fr))] items-start gap-x-6 gap-y-3">{children(cur, (p) => setS({ ...cur, ...p }), !admin)}</div>
          </Section>
        );
      }}
    </Gate>
  );
}
function NumberField({ label, help, value, onChange, min, max, disabled }: { label: string; help: string; value: number; onChange: (n: number) => void; min: number; max?: number; disabled: boolean }) {
  const bad = !Number.isInteger(value) || value < min || (max !== undefined && value > max);
  return <Field label={label} help={help} error={bad ? tx("Enter a whole number, {0}.", max === undefined ? tx("{0} or more", min) : tx("{0} to {1}", min, max)) : undefined}>{(p) => <Input {...p} type="number" className="w-32" min={min} max={max} disabled={disabled} value={Number.isNaN(value) ? "" : value} onChange={(e) => onChange(e.target.value === "" ? NaN : Number(e.target.value))} />}</Field>;
}
const whole = (n: number, min: number, max = Infinity) => Number.isInteger(n) && n >= min && n <= max;

function ExecutionSettings() {
  const ws = useWorkspaces();
  const [id, setId] = useState<string>();
  const w = ws.data?.find((x) => x.id === id) ?? ws.data?.[0];
  return (
    <div className="grid items-start gap-4 @min-[1100px]:grid-cols-2">
      <SettingsEditor title={tx("All workspaces")} check={(s) => whole(s.max_concurrent_executions, 1, 32) && whole(s.approval_timeout_sec, 30, 3600) && whole(s.stale_after_min, 5)}>
        {(s, set, disabled) => <>
          <NumberField label={tx("Executions at the same time")} help={tx("Over all machines. Each collector has its own limit as well.")} min={1} max={32} disabled={disabled} value={s.max_concurrent_executions} onChange={(v) => set({ max_concurrent_executions: v })} />
          <NumberField label={tx("Approval timeout, seconds")} help={tx("How long a managed run waits for an answer here before the provider decides.")} min={30} max={3600} disabled={disabled} value={s.approval_timeout_sec} onChange={(v) => set({ approval_timeout_sec: v })} />
          <NumberField label={tx("Mark sessions as stale after, minutes")} help={tx("Without activity for this long, a session is shown as stale. This is an inferred status.")} min={5} disabled={disabled} value={s.stale_after_min} onChange={(v) => set({ stale_after_min: v })} />
          <div className="col-span-full"><SwitchRow label={tx("Databases only through plugins")} help={tx("Agents reach databases, message brokers and other systems only with the tools of a plugin. With Claude Code on macOS and Linux the system also blocks direct connections of their commands. With other tools it is an instruction. docs/security.md says what is not covered.")} disabled={disabled} checked={s.data_through_plugins} onCheckedChange={(v) => set({ data_through_plugins: v })} /></div>
        </>}
      </SettingsEditor>
      {w && <div className="min-w-0 space-y-2"><Select size="sm" label={tx("Workspace")} className="w-72 max-w-full" value={w.id} onChange={setId} options={(ws.data ?? []).map((x) => ({ value: x.id, label: workspaceName(x) }))} /><SettingsForm key={w.id} w={w} /></div>}
    </div>
  );
}
function Retention() {
  return (
    <SettingsEditor title={tx("Events and files")} check={(s) => whole(s.retention_days, 0) && whole(s.raw_retention_days, 0) && whole(s.attachment_days, 0)}>
      {(s, set, disabled) => <>
        <NumberField label={tx("Keep events, days")} help={tx("0 keeps them forever. Sessions, tasks and their results stay when events are removed, but playback and rebuilding from events are no longer complete.")} min={0} disabled={disabled} value={s.retention_days} onChange={(v) => set({ retention_days: v })} />
        <NumberField label={tx("Keep raw provider data, days")} help={tx("The provider's original record next to each event, used for debugging.")} min={0} disabled={disabled} value={s.raw_retention_days} onChange={(v) => set({ raw_retention_days: v })} />
        <NumberField label={tx("Keep files, days")} help={tx("Pictures and files that you gave to agents. 0 keeps them forever. The messages stay when their files are removed.")} min={0} disabled={disabled} value={s.attachment_days} onChange={(v) => set({ attachment_days: v })} />
      </>}
    </SettingsEditor>
  );
}
function NotificationSettings() {
  const rows = [["approval", tx("Approval requested"), tx("An agent asks for permission.")], ["task_failed", tx("Task failed"), tx("A run ended with an error.")], ["task_waiting", tx("Task waits for you"), tx("A run finished and needs a review, or the agent asked something.")], ["machine_offline", tx("Machine offline"), tx("A collector stopped sending its heartbeat.")]] as const;
  return <SettingsEditor title={tx("Raise a notification for")}>{(s, set, disabled) => <div className="col-span-full grid grid-cols-[repeat(auto-fill,minmax(min(100%,360px),1fr))] gap-x-6">{rows.map(([k, label, help]) => <SwitchRow key={k} label={label} help={help} disabled={disabled} checked={s.notify[k]} onCheckedChange={(v) => set({ notify: { ...s.notify, [k]: v } })} />)}</div>}</SettingsEditor>;
}

// ---- tokens

const ROLES = [
  { value: "collector", label: tx("Collector"), hint: tx("Sends events from one machine") }, { value: "mcp", label: "MCP", hint: tx("Reports tasks in one workspace") },
  { value: "viewer", label: tx("Viewer"), hint: tx("Signs in, reads everything, changes nothing") }, { value: "admin", label: tx("Admin"), hint: tx("Signs in, can change everything and run tasks") },
] as const;
const TH = ({ children }: { children: ReactNode }) => <thead><tr className="h-7 border-b text-left text-xs text-ink-3 [&_th]:px-3 [&_th]:font-normal">{children}</tr></thead>;

function Tokens() {
  const q = useTokens();
  const admin = useIsAdmin();
  const names = useNames();
  const revoke = useRevokeToken();
  const [create, setCreate] = useState(false);
  const scope = (t: Token) => (t.machine_id ? names.machine(t.machine_id) : t.workspace_id ? names.workspace(t.workspace_id) : t.role === "collector" ? tx("No machine yet") : tx("Everything"));
  return (
    <>
      <Section title={tx("Tokens")} flush actions={admin && <Button size="sm" onClick={() => setCreate(true)}><Plus />{tx("New token")}</Button>}>
        <Gate q={q}>
          {(rows) => rows.length ? (
            <div className="overflow-x-auto"><table className="w-full min-w-160"><TH><th>{tx("Name")}</th><th>{tx("Role")}</th><th>{tx("Scope")}</th><th>{tx("Created")}</th><th>{tx("Last used")}</th><th /></TH>
              <tbody>{[...rows].sort((a, b) => Number(!!a.revoked_at) - Number(!!b.revoked_at)).map((t) => (
                <tr key={t.id} className={cn("h-9 border-b last:border-0", t.revoked_at && "text-ink-3")}>
                  <td className="px-3 font-medium">{t.name}</td><td className="px-3">{ROLES.find((r) => r.value === t.role)?.label ?? t.role}</td><td className="px-3">{scope(t)}</td><td className="px-3"><RelTime at={t.created_at} /></td><td className="px-3"><RelTime at={t.last_used_at} why={tx("Never used.")} /></td>
                  <td className="px-3 text-right">{t.revoked_at ? <>{tx("Revoked")} <RelTime at={t.revoked_at} className="tnum" /></> : admin && <ConfirmButton size="sm" variant="danger" danger title={tx("Revoke {0}?", t.name)} confirmLabel={tx("Revoke")} body={tx("Whatever uses this token loses access at once. A collector keeps its events on disk until it gets a new token.")} disabled={revoke.isPending} onConfirm={() => revoke.mutate(t.id)}>{tx("Revoke")}</ConfirmButton>}</td>
                </tr>
              ))}</tbody></table></div>
          ) : <Empty icon={KeyRound} title={tx("No tokens")}>{tx("Create one to connect a collector.")}</Empty>}
        </Gate>
      </Section>
      {create && <TokenDialog onClose={() => setCreate(false)} />}
    </>
  );
}

function TokenDialog({ onClose }: { onClose: () => void }) {
  const [name, setName] = useState("");
  const [role, setRole] = useState<(typeof ROLES)[number]["value"]>("collector");
  const [ws, setWs] = useState<string>();
  const [tried, setTried] = useState(false);
  const [secret, setSecret] = useState<string>();
  const workspaces = useWorkspaces().data ?? [];
  const create = useCreateToken();
  const { done, copy } = useCopy();
  const submit = () => {
    setTried(true);
    if (!name.trim() || (role === "mcp" && !ws)) return;
    create.mutate({ name: name.trim(), role, workspace_id: role === "mcp" ? ws : undefined }, { onSuccess: (r) => setSecret(r.secret), onError: (e) => toast.error(errorText(e)) });
  };
  if (secret) {
    return (
      <Dialog open onOpenChange={(v) => !v && onClose()} title={tx("Copy the token now")} description={tx("It is shown once. The server stores only a hash of it.")} footer={<Button variant="primary" onClick={onClose}>{tx("Done")}</Button>}>
        <div className="flex gap-1.5"><Input readOnly aria-label={tx("Token")} className="mono" value={secret} onFocus={(e) => e.target.select()} /><Button onClick={() => copy(secret)}>{done ? <Check /> : <Copy />}{done ? tx("Copied") : tx("Copy")}</Button></div>
      </Dialog>
    );
  }
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()} title={tx("New token")} footer={<><Button onClick={onClose}>{tx("Cancel")}</Button><Button variant="primary" disabled={create.isPending} onClick={submit}>{tx("Create token")}</Button></>}>
      <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); submit(); }}>
        <Field label={tx("Name")} required help={tx("For example the machine it is for")} error={tried && !name.trim() ? tx("Give the token a name.") : undefined}>{(p) => <Input {...p} autoFocus value={name} onChange={(e) => setName(e.target.value)} />}</Field>
        <Field label={tx("Role")}>{(p) => <Select {...p} value={role} onChange={(v) => v && setRole(v as typeof role)} options={ROLES.map((r) => ({ ...r }))} />}</Field>
        {role === "mcp" && <Field label={tx("Workspace")} required error={tried && !ws ? tx("An MCP token belongs to one workspace.") : undefined}>{(p) => <Select {...p} value={ws} onChange={setWs} placeholder={tx("Choose a workspace")} options={workspaces.map((w) => ({ value: w.id, label: workspaceName(w) }))} />}</Field>}
      </form>
    </Dialog>
  );
}

// ---- audit, dead letters, system

function Audit() {
  const q = useAudit();
  if (!q.data) return q.error ? <ErrorState error={q.error} retry={() => void q.refetch()} /> : <RowSkeleton rows={10} />;
  return (
    <Section title={tx("Changes")} flush actions={<Button size="sm" variant="ghost" onClick={() => void q.refetch()}><RefreshCw />{tx("Refresh")}</Button>}>
      {q.rows.length ? <ul>{q.rows.map((a) => (
        <li key={a.id} className="flex flex-wrap items-start gap-x-3 border-b px-3 py-1.5 last:border-0">
          <span className="w-18 shrink-0"><RelTime at={a.at} /></span><span className="w-40 shrink-0 [overflow-wrap:anywhere]">{a.actor}</span><span className="mono w-64 max-w-full shrink-0 pt-px [overflow-wrap:anywhere]">{a.action}</span>
          <span className="flex min-w-0 flex-1 items-center gap-2 text-ink-2">{a.target_type}{a.target_id && <CopyText text={a.target_id} short />}</span>
          {a.detail && Object.keys(a.detail).length > 0 && <div className="w-full pl-21"><Disclosure summary={tx("Detail")}><Json value={a.detail} /></Disclosure></div>}
        </li>
      ))}</ul> : <Empty title={tx("No changes yet")}>{tx("Every request that changes something is written here.")}</Empty>}
      {q.hasNextPage && <div className="p-2 text-center"><Button size="sm" disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>{tx("Load more")}</Button></div>}
    </Section>
  );
}

function DeadLetters() {
  const q = useDeadLetters();
  const retry = useRetryDeadLetter();
  const admin = useIsAdmin();
  const names = useNames();
  if (!q.data) return q.error ? <ErrorState error={q.error} retry={() => void q.refetch()} /> : <RowSkeleton rows={6} />;
  return (
    <Section title={tx("Rejected events")} flush>
      {q.rows.length ? <ul>{q.rows.map((d) => (
        <li key={d.id} className="space-y-1.5 border-b px-3 py-2 last:border-0">
          <div className="flex items-start gap-3"><TriangleAlert className="mt-0.5 size-3.5 shrink-0 text-warn" aria-hidden /><span className="min-w-0 flex-1 [overflow-wrap:anywhere]">{d.reason}</span><span className="text-sm text-ink-3">{names.machine(d.machine_id)}</span><RelTime at={d.received_at} />{admin && <Button size="sm" disabled={retry.isPending} onClick={() => retry.mutate(d.id)}><RotateCw />{tx("Retry")}</Button>}</div>
          <div className="pl-6.5">{d.retried_at && <p className="text-xs text-ink-3">{tx("Tried again")} <RelTime at={d.retried_at} className="tnum" /></p>}<Disclosure summary={tx("Content")}><Json value={d.body} /></Disclosure></div>
        </li>
      ))}</ul> : <Empty icon={Check} title={tx("No rejected events")}>{tx("An event that is malformed or too large is kept here, so it does not block the others.")}</Empty>}
      {q.hasNextPage && <div className="p-2 text-center"><Button size="sm" disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>{tx("Load more")}</Button></div>}
    </Section>
  );
}

function SystemHealth() {
  const q = useSystem();
  const num = (n: number) => <span className="tnum">{formatInt(n)}</span>;
  return (
    <Gate q={q}>
      {(s) => (
        <div className="space-y-4">
          <AppUpdate />
          <div className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,400px),1fr))] items-start gap-4">
            <Section title={tx("Server")} actions={<Button size="sm" variant="ghost" disabled={q.isFetching} onClick={() => void q.refetch()}><RefreshCw />{tx("Refresh")}</Button>}><KV items={[[tx("Version"), <span key="v" className="mono">{s.version}</span>], [tx("Started"), <RelTime key="s" at={s.started_at} />], [tx("Open streams"), num(s.stream_clients)]]} /></Section>
            <Section title={<span className="flex items-center gap-1.5"><StatusIcon status={s.database.ok ? "COMPLETED" : "FAILED"} />{tx("Database")}</span>}><KV items={[[tx("State"), s.database.ok ? tx("Reachable") : tx("Not reachable")], [tx("Size"), formatBytes(s.database.size_bytes)], [tx("Events"), <span key="e">{num(s.database.events)} <span className="text-ink-3">{tx("estimated")}</span></span>], [tx("Oldest event"), <RelTime key="o" at={s.database.oldest_event_at} why={tx("No events stored.")} />], [tx("Schema"), num(s.database.schema_version)]]} /></Section>
            <Section title={tx("Ingest")}><KV items={[[tx("Queue"), <span key="q" className="tnum">{formatInt(s.ingest.queue_length)} {tx("of")} {formatInt(s.ingest.queue_capacity)}</span>], [tx("Accepted"), num(s.ingest.accepted)], [tx("Duplicates"), num(s.ingest.duplicates)], [tx("Dead letters"), s.ingest.dead_letters ? <Link key="d" to="/settings/dead-letters" className="tnum text-err hover:underline">{plural(s.ingest.dead_letters, "event")}</Link> : num(0)], [tx("Last batch"), tx("{0} ms", s.ingest.last_batch_ms.toFixed(1))], [tx("Last sequence"), num(s.ingest.last_seq)]]} /></Section>
            <Section title={tx("Workers")} flush><ul>{s.workers.map((w) => <li key={w.name} className="flex items-start gap-2 border-b px-3 py-1.5 last:border-0"><StatusIcon className="mt-0.5" status={w.last_error ? "FAILED" : w.last_run_at ? "COMPLETED" : "UNKNOWN"} /><span className="min-w-0 flex-1"><span className="mono">{w.name}</span>{w.last_error && <span className="block text-sm [overflow-wrap:anywhere] text-err">{w.last_error}</span>}</span><RelTime at={w.last_run_at} why={tx("Has not run yet.")} /></li>)}</ul></Section>
          </div>
        </div>
      )}
    </Gate>
  );
}
