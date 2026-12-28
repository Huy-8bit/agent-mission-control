import { NoSpace } from "@/api/knowledge";
import { errorText } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { formatBytes } from "@/lib/format";
import { tx } from "@/lib/i18n";
import { Alert } from "./parts";
import { filesText } from "./words";

/** Work that goes on: how far it is, if that is known, and a way to stop it. */
export function Working({ label, detail, done, total, onCancel }: { label: string; detail?: string; done?: number; total?: number | null; onCancel: () => void }) {
  return (
    <div className="space-y-2 rounded-md border px-3 py-2">
      <p role="status" className="text-sm font-medium">{label}</p>
      <progress className="h-2 w-full accent-accent" aria-label={label} max={total || undefined} value={total ? Math.min(done ?? 0, total) : undefined} />
      <div className="flex flex-wrap items-center gap-2">
        {detail && <p className="tnum min-w-0 text-sm text-ink-3">{detail}</p>}
        <Button size="sm" className="ml-auto" onClick={onCancel}>{tx("Cancel")}</Button>
      </div>
    </div>
  );
}

export const doneText = (x: { done_files: number; done_bytes: number; total_bytes: number | null }) =>
  `${filesText(x.done_files)} · ${x.total_bytes === null ? formatBytes(x.done_bytes) : tx("{0} of {1}", formatBytes(x.done_bytes), formatBytes(x.total_bytes))}`;

export function Failure({ error }: { error: unknown }) {
  const sizes = error instanceof NoSpace && error.needed !== undefined && error.free !== undefined;
  return <Alert>{errorText(error)}{sizes && <> {tx("{0} is needed and {1} is free.", formatBytes(error.needed as number), formatBytes(error.free as number))}</>}</Alert>;
}
