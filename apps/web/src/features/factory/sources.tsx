import { Plus, X } from "lucide-react";
import { useState } from "react";
import type { Project, ProjectInput } from "@/api/types";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { tx } from "@/lib/i18n";

export type Source = Project["knowledge"][number];

export const isFullPath = (p: string) => /^([a-z]:)?[\\/]/i.test(p);
/** Where a source of a project really is. Undefined: the project has no folder yet. */
export const fullPath = (root: string | null, path: string) => (isFullPath(path) ? path : root ? `${root.replace(/[\\/]$/, "")}/${path}` : undefined);

/** A project as the server takes it back. */
export const inputOf = ({ workspace_id, name, description, machine_id, root, rules, knowledge, role_agents, workflow_id, model, subagent_model }: Project): ProjectInput =>
  ({ workspace_id, name, description, machine_id, root, rules, knowledge, role_agents, workflow_id, model, subagent_model });

/** The list of documents with a note for each, and a field for one more. */
export function SourceEditor({ value, onChange, full, placeholder, disabled }: { value: Source[]; onChange: (v: Source[]) => void; full?: boolean; placeholder: string; disabled?: boolean }) {
  const [path, setPath] = useState("");
  const next = path.trim();
  const wrong = !!full && !!next && !isFullPath(next);
  return (
    <div className="space-y-2">
      {value.length > 0 && (
        <ul className="space-y-1.5">
          {value.map((k) => (
            <li key={k.path} className="flex flex-wrap items-center gap-2">
              <span className="mono min-w-0 basis-full [overflow-wrap:anywhere] sm:basis-2/5">{k.path}</span>
              <Input className="flex-1" disabled={disabled} aria-label={tx("What is in {0}", k.path)} placeholder={tx("What it holds, when to read it")} value={k.about} onChange={(e) => onChange(value.map((y) => (y.path === k.path ? { ...y, about: e.target.value } : y)))} />
              {!disabled && <Button variant="ghost" size="iconSm" aria-label={tx("Remove {0}", k.path)} onClick={() => onChange(value.filter((y) => y.path !== k.path))}><X /></Button>}
            </li>
          ))}
        </ul>
      )}
      {!disabled && (
        <form className="flex gap-2" onSubmit={(e) => { e.preventDefault(); e.stopPropagation(); if (!next || wrong) return; if (!value.some((k) => k.path === next)) onChange([...value, { path: next, about: "" }]); setPath(""); }}>
          <Input aria-label={tx("Add a path")} aria-invalid={wrong || undefined} className="mono" placeholder={placeholder} value={path} onChange={(e) => setPath(e.target.value)} spellCheck={false} /><Button type="submit" disabled={!next || wrong}><Plus />{tx("Add")}</Button>
        </form>
      )}
      {wrong && <p className="text-sm text-err">{tx("Give the full path, for example /Users/me/work/docs.")}</p>}
    </div>
  );
}
