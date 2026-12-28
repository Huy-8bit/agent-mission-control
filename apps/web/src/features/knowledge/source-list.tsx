import type { Entry, Source } from "@/api/knowledge";
import { SourceRow, type RowActions } from "./source-row";

/** Sources of one group stand together, those to read first at the top. */
export function SourceList({ sources, entries, actions, editing, setEditing }: {
  sources: Source[]; entries?: Entry[]; actions: (k: Source, entry: Entry | undefined) => RowActions; editing: string | undefined; setEditing: (path: string | undefined) => void;
}) {
  const found = new Map(entries?.map((e) => [e.path, e]));
  const groups = new Map<string, Source[]>();
  for (const k of [...sources].sort((a, b) => Number(!!b.first) - Number(!!a.first))) groups.set(k.group ?? "", [...(groups.get(k.group ?? "") ?? []), k]);
  return (
    <>
      {[...groups].sort(([a], [b]) => a.localeCompare(b)).map(([group, list]) => (
        <div key={group}>
          {group && <h4 className="border-y bg-bg px-3 py-1 text-xs font-semibold text-ink-2 [overflow-wrap:anywhere]">{group}</h4>}
          <ul className="divide-y">
            {list.map((k) => <SourceRow key={k.path} source={k} entry={found.get(k.path)} actions={actions(k, found.get(k.path))} editing={editing === k.path} setEditing={(on) => setEditing(on ? k.path : undefined)} />)}
          </ul>
        </div>
      ))}
    </>
  );
}
