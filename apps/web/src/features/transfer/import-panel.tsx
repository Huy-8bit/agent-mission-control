import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Check } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { importProfile, type Choice, type PreviewRequest, type ProfileFile } from "@/api/transfer";
import { ApiError } from "@/api/client";
import { errorText } from "@/api/queries";
import { ErrorState, RowSkeleton } from "@/components/states";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { tr, tx } from "@/lib/i18n";
import { FileStep } from "./file-step";
import { FoldersStep, halfTyped, toPathMaps, type Folder } from "./folders-step";
import { ItemsStep } from "./items-step";
import { KnowledgeNote } from "./knowledge-note";
import { ResultsStep } from "./results-step";
import { RulesStep } from "./rules-step";
import { usePreview } from "./use-preview";

const STEPS = [tx("File"), tx("Folders"), tx("What to bring in"), tx("Rules and permissions"), tx("Result")];

export function ImportPanel() {
  const queries = useQueryClient();
  const [file, setFile] = useState<{ name: string; file: ProfileFile }>();
  const [step, setStep] = useState(0);
  const [folders, setFolders] = useState<Record<string, Folder>>({});
  const [choices, setChoices] = useState<Record<string, Choice>>({});
  // The tick belongs to exactly the texts that were on screen when it was set.
  const [confirmedFor, setConfirmed] = useState("");
  const [changed, setChanged] = useState(false);
  const request = useMemo<PreviewRequest | null>(() => (file ? { file: file.file, paths: toPathMaps(folders), choices } : null), [file, folders, choices]);
  const half = halfTyped(folders);
  const preview = usePreview(request, half);
  const data = preview.data;

  const apply = useMutation({
    mutationFn: (v: PreviewRequest & { digest: string }) => importProfile(v),
    onSuccess: () => {
      for (const root of ["factory", "workspaces", "projects", "settings", "repositories"]) void queries.invalidateQueries({ queryKey: [root] });
      setStep(4);
    },
    onError: (e) => {
      if (!(e instanceof ApiError && e.code === "changed")) return;
      setChanged(true);
      setConfirmed("");
      setStep(2);
      preview.refresh();
    },
  });

  const heading = useRef<HTMLHeadingElement>(null);
  const was = useRef(0);
  useEffect(() => {
    if (was.current !== step) heading.current?.focus();
    was.current = step;
  }, [step]);

  const open = (name: string, f: ProfileFile) => {
    setFile({ name, file: f });
    setFolders({});
    setChoices({});
    setConfirmed("");
    setChanged(false);
    apply.reset();
    setStep(1);
  };
  const again = () => { setFile(undefined); setStep(0); apply.reset(); };
  // The file was refused as a whole: back to the start with the reason.
  const refused = preview.error && !data && preview.error instanceof ApiError && preview.error.status >= 400 && preview.error.status < 500 && preview.error.status !== 403;

  const fresh = preview.fresh;
  const permissions = fresh ? JSON.stringify(fresh.permissions) : "";
  const confirmed = !!fresh && (!fresh.permissions.length || confirmedFor === permissions);
  const chosen = fresh?.items.filter((i) => i.choice !== "skip" && i.state !== "invalid").length ?? 0;
  const results = apply.data?.results;
  const at = refused ? 0 : step;

  return (
    <div className="space-y-4">
      <KnowledgeNote />
      <ol aria-label={tx("Steps of the import")} className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
        {STEPS.map((label, i) => (
          <li key={label} aria-current={i === at ? "step" : undefined} className={cn("flex items-center gap-1.5", i === at ? "font-semibold text-ink" : "text-ink-3")}>
            <span className={cn("tnum flex size-5 items-center justify-center rounded-full border text-2xs", i === at && "border-ink bg-ink text-bg")}>{i < at ? <Check className="size-3" aria-hidden /> : i + 1}</span>{label}
          </li>
        ))}
      </ol>
      <h2 ref={heading} tabIndex={-1} className="text-md font-semibold outline-none">{STEPS[at]}</h2>
      {file && at > 0 && at < 4 && <p className="text-sm text-ink-3 [overflow-wrap:anywhere]">{file.name}{data?.exported_at && ` · ${tx("saved {0}", new Date(data.exported_at).toLocaleString())}`}</p>}
      {changed && at > 0 && at < 4 && <p role="alert" className="rounded-md bg-warn-soft px-3 py-2 text-sm">{tx("Something changed here since the preview. Nothing was imported. This is the new preview; check it and import again.")}</p>}

      {at === 0 && <FileStep onFile={open} problem={refused ? tr(errorText(preview.error)) : undefined} />}
      {at > 0 && at < 4 && (
        <>
          {!!preview.error && <ErrorState error={preview.error} retry={preview.refresh} />}
          {!data && !preview.error && <RowSkeleton rows={5} />}
          {data && at === 1 && <FoldersStep paths={data.paths} folders={folders} onChange={(from, f) => setFolders((old) => ({ ...old, [from]: f }))} />}
          {data && at === 2 && <ItemsStep items={data.items} choices={choices} onChoose={(c) => setChoices((old) => ({ ...old, ...c }))} />}
          {data && at === 3 && <RulesStep preview={data} confirmed={confirmed} onConfirm={(v) => setConfirmed(v ? permissions : "")} />}
          {apply.error && !(apply.error instanceof ApiError && apply.error.code === "changed") && <p role="alert" className="text-sm text-err [overflow-wrap:anywhere]">{tr(errorText(apply.error))}</p>}
          <div className="flex flex-wrap items-center gap-2 border-t pt-3">
            <Button onClick={step === 1 ? again : () => setStep(step - 1)} disabled={apply.isPending}>{step === 1 ? tx("Choose another file") : tx("Back")}</Button>
            <p role="status" className="ml-auto text-sm text-ink-3">{!fresh && !preview.error && !half ? tx("Checking…") : ""}</p>
            {step < 3
              ? <Button variant="primary" disabled={!data || half} onClick={() => setStep(step + 1)}>{tx("Next step")}</Button>
              : <Button variant="primary" disabled={!fresh || !confirmed || !chosen || apply.isPending} onClick={() => fresh && request && apply.mutate({ ...request, digest: fresh.digest })}>{apply.isPending ? tx("Importing…") : tx("Import {0}", chosen)}</Button>}
          </div>
          {step === 3 && fresh && !chosen && <p className="text-sm text-ink-3">{tx("Nothing is chosen to be imported.")}</p>}
        </>
      )}
      {at === 4 && results && (
        <>
          <ResultsStep results={results} />
          <Button onClick={again}>{tx("Import another file")}</Button>
        </>
      )}
    </div>
  );
}
