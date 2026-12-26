import { useEffect, useState } from "react";
import type { Workspace, WorkspaceSettings } from "@/api/types";
import { useExecutionTargets, useIsAdmin, useSaveWorkspace } from "@/api/queries";
import { Section } from "@/components/layout";
import { Button } from "@/components/ui/button";
import { Select, SwitchRow } from "@/components/ui/controls";
import { Field, Input } from "@/components/ui/input";
import { tr, tx } from "@/lib/i18n";

export function SettingsForm({ w }: { w: Workspace }) {
  const admin = useIsAdmin();
  const save = useSaveWorkspace();
  const targets = useExecutionTargets().data ?? [];
  const [s, setS] = useState<WorkspaceSettings>(w.settings);
  useEffect(() => setS(w.settings), [w.settings]);
  const modes = new Map(targets.flatMap((t) => t.execution_modes.map((m) => [m.id, tr(m.name)] as const)));
  if (s.default_permission_mode && !modes.has(s.default_permission_mode)) modes.set(s.default_permission_mode, s.default_permission_mode);
  const max = s.max_concurrent_executions;
  const bad = max !== null && max !== undefined && !(Number.isInteger(max) && max >= 1);
  const dirty = JSON.stringify(s) !== JSON.stringify(w.settings);
  return (
    <Section title={tx("Execution settings")} actions={admin && dirty && <><Button size="sm" variant="ghost" onClick={() => setS(w.settings)}>{tx("Reset")}</Button><Button size="sm" variant="primary" disabled={bad || save.isPending} onClick={() => save.mutate({ id: w.id, body: { settings: s } })}>{tx("Save")}</Button></>}>
      <fieldset disabled={!admin} className="space-y-3">
        <SwitchRow label={tx("Allow running tasks")} help={tx("Applies to this workspace. Each machine must also allow execution in its own collector config.")} checked={s.execution_enabled ?? true} disabled={!admin} onCheckedChange={(execution_enabled) => setS({ ...s, execution_enabled })} />
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tx("Executions at the same time")} help={tx("Empty: the global limit applies")} error={bad ? tx("Enter 1 or more.") : undefined}>{(p) => <Input {...p} inputMode="numeric" value={max ?? ""} onChange={(e) => setS({ ...s, max_concurrent_executions: e.target.value.trim() ? Number(e.target.value) : null })} />}</Field>
          <Field label={tx("Default permission mode")} help={tx("Preselected for new tasks")}>{(p) => <Select {...p} disabled={!admin} clearable placeholder={tx("Ask each time")} value={s.default_permission_mode ?? undefined} onChange={(v) => setS({ ...s, default_permission_mode: v ?? null })} options={[...modes].map(([value, label]) => ({ value, label }))} />}</Field>
        </div>
      </fieldset>
    </Section>
  );
}
