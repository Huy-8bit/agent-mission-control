import type { TaskViewId } from "@/api/types";
import { tx } from "@/lib/i18n";

export type Show = TaskViewId | "all";
/** The four questions people ask. The others are for a closer look, or keep apart what was only observed. */
export const MAIN: Show[] = ["attention", "running", "recent", "tracked"];
export const OTHER: Show[] = ["focus", "discovered", "inferred", "history", "unknown", "archived", "all"];

export const GROUPS: Record<Show, { label: string; help: string; empty: string }> = {
  focus: { label: tx("In focus"), help: tx("What runs, what needs you, what is ready to start and what was finished lately."), empty: tx("Nothing is open. Create a task, or start an agent in your usual tool.") },
  running: { label: tx("Running"), help: tx("An agent works on these, or they wait in the queue."), empty: tx("No agent is working at the moment.") },
  attention: { label: tx("Needs you"), help: tx("These go on only after you have answered, checked or decided something."), empty: tx("Nothing needs you right now.") },
  recent: { label: tx("Just done"), help: tx("Ended in the last 7 days, well or not."), empty: tx("Nothing was completed in the last 7 days.") },
  tracked: { label: tx("All"), help: tx("Tasks that somebody created or confirmed, and everything that runs or needs you now."), empty: tx("There are no tasks yet.") },
  discovered: { label: tx("Found by itself"), help: tx("Steps from an agent's own to-do list. Confirm one to follow it like your own tasks."), empty: tx("No agent has written a to-do list yet.") },
  inferred: { label: tx("Guessed from sessions"), help: tx("Mission Control saw a session and made a task for it. Nobody wrote it. Confirm the real ones and archive the rest."), empty: tx("There are no guesses left to sort.") },
  history: { label: tx("History"), help: tx("Everything that has ended, well or not."), empty: tx("Nothing has ended yet.") },
  unknown: { label: tx("Unclear"), help: tx("The session went quiet, so nobody can tell whether the work is finished."), empty: tx("The state of every task is known.") },
  archived: { label: tx("Archived"), help: tx("Taken out of all other lists. Nothing is deleted, and you can bring everything back."), empty: tx("Nothing is archived.") },
  all: { label: tx("Everything, with guesses"), help: tx("Every task that is not archived, whoever made it."), empty: tx("There are no tasks yet.") },
};

/** Guesses and tasks of unknown state fill a board without helping anybody. They are shown where the person asked for them. */
export const isGuess = (t: { origin: string; confirmed: boolean; status: string }) => t.status === "UNKNOWN" || (t.origin === "inferred" && !t.confirmed);
