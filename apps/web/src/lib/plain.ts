import { tr, tx } from "./i18n";

/** Raw error texts that agents and tools really send, and what they mean to a person. */
const KNOWN: [RegExp, string][] = [
  [/collector (was|is) (shut down|stopped|not connected)|lease expired|machine (was )?(restarted|offline)/i, tx("Stopped halfway, because the machine or Mission Control was turned off")],
  [/error_max_turns|max(imum)?[ _]turns/i, tx("Stopped, because the agent reached its limit of steps")],
  [/budget/i, tx("Stopped, because the cost limit was reached")],
  [/time[d ]?[- ]?out|max(imum)? duration/i, tx("Stopped, because it took too long")],
  [/not (signed|logged) in|unauthori[sz]ed|authentication|\b401\b/i, tx("The AI tool is not signed in on the machine")],
  [/rate.?limit|usage limit|overloaded|\b(429|529)\b/i, tx("The AI service refused more work for now, because a limit was reached")],
  [/session ended during a turn/i, tx("The session was closed while the agent worked")],
];
/** snake_case, brackets, paths, codes: written for a program. */
const RAW = /\w_\w|[[\]{}<>=\\]|(^|\s)[~.]?\/\w|\b(exit(ed)?|code|errno|exception|traceback|stderr|undefined|null)\b/i;

/** An error in plain words. The text itself is one click away, wherever this is shown. */
export function plainError(text: string | null | undefined): string {
  if (!text) return tx("Stopped with an error, and nobody said why");
  for (const [re, words] of KNOWN) if (re.test(text)) return words;
  const first = (text.split("\n")[0] ?? "").trim();
  return RAW.test(first) || first.length > 140 ? tx("Stopped with an error. Open it to see the details") : tr(first).replace(/\.$/, "");
}
/** Whether the raw text says more than the plain words. */
export const hasRaw = (text: string | null | undefined) => !!text && plainError(text) !== tr(text).replace(/\.$/, "");

/** What a step is, in words, from the text a provider reports about it ("Bash cd /tmp && …"). A sentence stays as it is. */
export function plainStep(text: string): string {
  const [name = "", rest = ""] = text.trim().split(/\s+(.*)/s);
  if (/^(Edit|Write|MultiEdit|NotebookEdit)$/.test(name)) return tx("Is changing files");
  if (/^(Grep|Glob|LS)$/.test(name) || (name === "Read" && (!rest || /[\\/.*]/.test(rest)))) return tx("Is reading the code");
  if (/^(Bash|Shell|PowerShell|exec)$/i.test(name)) return tx("Is running a command");
  if (/^(Task|Agent)$/.test(name)) return tx("Has given work to a sub-agent");
  if (/^Web(Search|Fetch)$/.test(name)) return tx("Is looking something up on the web");
  return tr(text);
}
