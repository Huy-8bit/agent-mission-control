import { BookOpen } from "lucide-react";
import { Link } from "react-router";
import { tx } from "@/lib/i18n";
import { useTo } from "@/lib/nav";

/** The documents travel in a file of their own. */
export function KnowledgeNote() {
  const to = useTo();
  return (
    <p className="flex items-start gap-2 text-sm text-ink-2">
      <BookOpen className="mt-0.5 size-4 shrink-0 text-ink-3" aria-hidden />
      <span>{tx("The documents themselves are not in this file. They move as a separate zip.")} <Link className="text-accent hover:underline" to={to("/knowledge")}>{tx("Go to Documents")}</Link></span>
    </p>
  );
}
