import { FileUp } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import type { ProfileFile } from "@/api/transfer";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { tx } from "@/lib/i18n";
import { parseProfile, readText } from "./file";

export function FileStep({ onFile, problem }: { onFile: (name: string, file: ProfileFile) => void; problem?: string }) {
  const input = useRef<HTMLInputElement>(null);
  const [error, setError] = useState("");
  const [over, setOver] = useState(false);
  // Only the file chosen last counts, and none once this step is gone.
  const latest = useRef(0);
  useEffect(() => () => { latest.current++; }, []);
  const read = (f: File | undefined) => {
    if (!f) return;
    setError("");
    const n = ++latest.current;
    readText(f)
      .then((text) => { if (n === latest.current) onFile(f.name, parseProfile(text)); })
      .catch((e: unknown) => { if (n === latest.current) setError(e instanceof Error ? e.message : String(e)); });
  };
  return (
    <div className="space-y-3">
      <div onDragOver={(e) => { e.preventDefault(); setOver(true); }} onDragLeave={() => setOver(false)} onDrop={(e) => { e.preventDefault(); setOver(false); read(e.dataTransfer.files[0]); }}
        data-testid="drop-zone" className={cn("flex flex-col items-center gap-2 rounded-xl border border-dashed border-line-strong bg-surface px-4 py-10 text-center", over && "border-accent bg-run-soft")}>
        <FileUp className="size-6 text-ink-3" aria-hidden />
        <p className="text-ink-2">{tx("Drop the setup file here, or")}</p>
        <input ref={input} type="file" accept="application/json,.json" aria-label={tx("Setup file")} className="sr-only" tabIndex={-1} onChange={(e) => { read(e.target.files?.[0]); e.target.value = ""; }} />
        <Button onClick={() => input.current?.click()}>{tx("Choose a file")}</Button>
      </div>
      {(error || problem) && <p role="alert" className="text-sm text-err [overflow-wrap:anywhere]">{error || problem}</p>}
    </div>
  );
}
