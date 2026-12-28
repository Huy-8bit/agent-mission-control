import type { Change, Check, Issue, Tidy } from "@/api/knowledge";
import { tr, tx } from "@/lib/i18n";

export const documentsText = (n: number) => (n === 1 ? tx("1 document") : tx("{0} documents", n));
export const filesText = (n: number) => (n === 1 ? tx("1 file") : tx("{0} files", n));

export const STATE: Record<Check["status"], string> = {
  ok: tx("OK"), missing: tx("Missing"), outside: tx("Outside the allowed folders"), empty: tx("Empty"), secret: tx("Hidden as a secret"), unreadable: tx("Cannot be read"),
};

const REASON: Record<string, string> = {
  secret_name: tx("Its name says that it holds a secret"), secret_content: tx("It seems to hold a password, key or token"), type: tx("This kind of file is not taken"),
  too_large: tx("Too large"), link: tx("A link to another place"), hidden: tx("A hidden file or folder"), agent_instructions: tx("Instructions that agents follow by themselves"),
  outside: tx("Outside the allowed folders"), unreadable: tx("Cannot be read"), unsearchable: tx("It could not be searched for secrets to its end"), too_deep: tx("Too many folders in folders"), unsafe_path: tx("The path is not safe"), other_machine: tx("It lies on another machine"),
};
/** A reason this version does not know is shown as it came. */
export const reasonText = (reason: string) => REASON[reason] ?? tr(reason);

/** The notes of a check are one text, put together with semicolons. */
export const notesText = (text: string) => {
  const parts = text.split("; ");
  const each = parts.map((x) => tr(x));
  // One message may itself have a semicolon, so the parts are used only if all of them are known.
  return each.every((x, i) => x !== parts[i]) ? each.join("; ") : tr(text);
};

/** What a person should know about a look, also about a good one: what was left out and what nobody searched. */
export function checkNotes(c: Check): string[] {
  // The count below says this too, and has the files that cannot be searched at all.
  const reason = c.reason?.split("; ").filter((x) => !c.unsearched || !x.endsWith("not searched for secrets completely")).join("; ");
  return [
    reason && notesText(reason),
    c.unsearched > 0 && tx("Not searched for secrets, or not to the end, as with a PDF: {0}", documentsText(c.unsearched)),
    c.searching && tx("The machine is still searching. The source is looked at again in some minutes."),
  ].filter((x): x is string => !!x);
}

export const ISSUE: Record<Issue["kind"], string> = {
  missing: tx("The path does not exist"), outside: tx("The path is outside the allowed folders"), empty: tx("No document is there"), unreadable: tx("It cannot be read"),
  secret: tx("It is hidden because it may hold a secret"), duplicate_path: tx("The same path is listed twice"), duplicate_content: tx("Another source holds the same content"),
  nested: tx("It lies inside another source"), no_about: tx("No note says what it holds"), no_index: tx("No table of contents"), unchecked: tx("Not checked yet"),
};

/** The machine is still asked about the files of this change. */
export const underWay = (c: Pick<Change, "status" | "undoing">) => c.status === "APPLYING" || c.undoing;
export const lookedText = (c: Pick<Change, "files" | "done_files">) => (c.files ? tx("The machine looked at {0} of {1} files.", c.done_files, c.files) : undefined);
export const CHANGE_STATUS: Record<Change["status"], string> = { APPLYING: tx("Being written"), APPLIED: tx("Applied"), UNDONE: tx("Undone"), FAILED: tx("Failed") };
export const TIDY_STATUS: Record<Tidy["status"], string> = {
  PREPARED: tx("Not sent yet"), RUNNING: tx("The AI is working"), READY: tx("Waits for your decision"), FAILED: tx("Failed"), APPLIED: tx("Applied"), UNDONE: tx("Undone"), DISCARDED: tx("Discarded"),
};
