import { tx } from "@/lib/i18n";
import { hasRaw, plainError } from "@/lib/plain";
import { Disclosure, TextBlock } from "./layout";

/** What went wrong in plain words. What the program itself wrote is behind a click. */
export function Problem({ text }: { text: string | null | undefined }) {
  return (
    <div className="space-y-1.5">
      <p className="text-err [overflow-wrap:anywhere]">{plainError(text)}.</p>
      {hasRaw(text) && <Disclosure summary={tx("Technical details")}><TextBlock mono text={text ?? ""} /></Disclosure>}
    </div>
  );
}
