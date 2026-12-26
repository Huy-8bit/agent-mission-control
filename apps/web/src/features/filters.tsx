import { ListFilter, X } from "lucide-react";
import { useEffect, useState } from "react";
import { RANGES, useMachines, useProviders, useRepositories } from "@/api/queries";
import { StatusIcon } from "@/components/status";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/controls";
import { SearchInput } from "@/components/ui/input";
import { Menu, MenuCheck, MenuContent, MenuItem, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { useFilters } from "@/lib/hooks";
import { useWorkspaceFilter } from "@/lib/nav";
import { statusMeta } from "@/lib/status";
import { tx } from "@/lib/i18n";

/** Text search bound to `q`, written to the URL after a short pause in typing. */
export function UrlSearch({ placeholder, className }: { placeholder: string; className?: string }) {
  const { get, set } = useFilters();
  const q = get("q") ?? "";
  const [text, setText] = useState(q);
  useEffect(() => setText(q), [q]);
  useEffect(() => {
    if (text === q) return;
    const t = setTimeout(() => set({ q: text }), 250);
    return () => clearTimeout(t);
  }, [text, q, set]);
  return <SearchInput main value={text} onChange={setText} placeholder={placeholder} className={className} />;
}

export function ProviderFilter() {
  const { get, set } = useFilters();
  const { data } = useProviders();
  const seen = new Map(data?.map((p) => [p.descriptor.id, p.descriptor.name]));
  return (
    <Select size="sm" label={tx("Provider")} clearable placeholder={tx("All providers")} className="max-w-40" value={get("provider")} onChange={(v) => set({ provider: v })}
      options={[...seen].map(([value, label]) => ({ value, label }))} />
  );
}
export function MachineFilter() {
  const { get, set } = useFilters();
  const { data } = useMachines();
  if ((data?.length ?? 0) < 2 && !get("machine")) return null; // one machine is no choice
  return (
    <Select size="sm" label={tx("Machine")} clearable placeholder={tx("All machines")} className="max-w-40" value={get("machine")} onChange={(v) => set({ machine: v })}
      options={(data ?? []).map((m) => ({ value: m.id, label: m.display_name || m.hostname }))} />
  );
}
export function RepositoryFilter() {
  const { get, set } = useFilters();
  const { data } = useRepositories(useWorkspaceFilter());
  return (
    <Select size="sm" label={tx("Repository")} clearable placeholder={tx("All repositories")} className="max-w-44" value={get("repository")} onChange={(v) => set({ repository: v })}
      options={(data ?? []).map((r) => ({ value: r.id, label: r.name }))} />
  );
}
export function RangeFilter({ fallback = "all" }: { fallback?: string }) {
  const { get, set } = useFilters();
  return (
    <Select size="sm" label={tx("Time range")} value={get("range") ?? fallback} onChange={(v) => set({ range: v === fallback ? undefined : v })}
      options={RANGES.map((r) => ({ value: r.id, label: r.label }))} />
  );
}

export function MultiFilter({ param, label, options, status }: { param: string; label: string; options: { value: string; label: string }[]; status?: boolean }) {
  const { get, set } = useFilters();
  const chosen = get(param)?.split(",") ?? [];
  const toggle = (v: string) => set({ [param]: (chosen.includes(v) ? chosen.filter((x) => x !== v) : [...chosen, v]).join(",") });
  const text = chosen.length === 1 ? (options.find((o) => o.value === chosen[0])?.label ?? chosen[0]) : chosen.length ? tx("{0} selected", chosen.length) : null;
  return (
    <Menu>
      <MenuTrigger asChild>
        <Button className="bg-surface font-normal"><ListFilter className="text-ink-3" />{label}{text && <span className="font-medium">{text}</span>}</Button>
      </MenuTrigger>
      <MenuContent>
        {options.map((o) => (
          <MenuCheck key={o.value} checked={chosen.includes(o.value)} onCheckedChange={() => toggle(o.value)} onSelect={(e) => e.preventDefault()}>
            {status && <StatusIcon status={o.value} />}{o.label}
          </MenuCheck>
        ))}
        {chosen.length > 0 && <><MenuSeparator /><MenuItem onSelect={() => set({ [param]: undefined })}>{tx("Clear")}</MenuItem></>}
      </MenuContent>
    </Menu>
  );
}
export const statusOptions = (all: readonly string[]) => all.map((value) => ({ value, label: statusMeta(value).exact }));

export function ClearFilters({ params }: { params: string[] }) {
  const { get, set } = useFilters();
  if (!params.some((p) => get(p))) return null;
  return <Button variant="ghost" onClick={() => set(Object.fromEntries(params.map((p) => [p, undefined])))}><X />{tx("Clear")}</Button>;
}
