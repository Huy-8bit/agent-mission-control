import { useEffect, useState } from "react";
import { previewProfile, type PreviewRequest, type ProfilePreview } from "@/api/transfer";

type Answer = { request: PreviewRequest; run: number; data?: ProfilePreview; error?: unknown };
const WAIT = 300;

/**
 * Asks what the import would do, again after every change. A request that was overtaken is dropped, so an answer
 * out of order never wins. The last good answer stays on screen while the next one is on its way.
 */
export function usePreview(request: PreviewRequest | null, hold = false) {
  const [answer, setAnswer] = useState<Answer>();
  const [last, setLast] = useState<{ file: unknown; data: ProfilePreview }>();
  const [run, setRun] = useState(0);
  useEffect(() => {
    if (!request || hold) return;
    const ctrl = new AbortController();
    const first = !request.paths.length && !Object.keys(request.choices).length;
    const timer = setTimeout(() => {
      previewProfile(request, ctrl.signal).then(
        (data) => { if (ctrl.signal.aborted) return; setAnswer({ request, run, data }); setLast({ file: request.file, data }); },
        (error: unknown) => { if (!ctrl.signal.aborted) setAnswer({ request, run, error }); },
      );
    }, first ? 0 : WAIT);
    return () => { clearTimeout(timer); ctrl.abort(); };
  }, [request, run, hold]);
  const current = !!request && !hold && answer?.request === request && answer.run === run;
  return {
    /** Of this file; it may be of an earlier choice. */
    data: request && last?.file === request.file ? last.data : undefined,
    /** Only when it answers exactly what is chosen now. Nothing else may be imported. */
    fresh: current ? answer.data : undefined,
    error: current ? answer.error : undefined,
    refresh: () => setRun((n) => n + 1),
  };
}
