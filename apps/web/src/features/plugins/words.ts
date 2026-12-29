import { ApiError } from "@/api/client";
import type { Issue, Plugin } from "@/api/plugins";
import { errorText } from "@/api/queries";
import { tr, tx } from "@/lib/i18n";

export const STATUS: Record<Plugin["status"], { label: string; help: string; tone: string }> = {
  NEEDS_CONFIG: { label: tx("Needs settings"), help: tx("A required value is missing. Fill it in under Settings."), tone: "bg-warn-soft" },
  PENDING: { label: tx("Waiting for approval"), help: tx("It does not run until you approve it on the machine."), tone: "bg-warn-soft" },
  APPROVED: { label: tx("Approved"), help: tx("It runs where it is switched on."), tone: "bg-ok-soft" },
  CHANGED: { label: tx("Changed on disk"), help: tx("The installed files are not the approved ones, so it does not run. Look at the plugin folder again, or remove this connection."), tone: "bg-err-soft" },
};

/** Only text for agents, and no tool server. */
export const isSkill = (p: Plugin) => !p.manifest.server.command;
export const titleOf = (p: Plugin) => p.manifest.display_name || p.name;

const ISSUES: Record<Issue["code"], string> = {
  not_a_zip: tx("Not a zip file"),
  too_large: tx("Too large"),
  too_many_files: tx("Too many files"),
  zip_bomb: tx("Unpacks to far more than its size"),
  encrypted: tx("Protected by a password"),
  unsafe_path: tx("A path that leads outside the plugin"),
  link: tx("A link to another file"),
  duplicate_name: tx("The same name twice"),
  secret_file: tx("A file that holds secrets"),
  manifest_missing: tx("A required file is missing"),
  manifest_invalid: tx("The manifest is not valid"),
  field_invalid: tx("A setting is not declared correctly"),
  tool_invalid: tx("A tool is not declared correctly"),
  server_invalid: tx("The tool server is not declared correctly"),
  command_not_allowed: tx("This program may not start a tool server"),
  secret_in_args: tx("A secret on the command line"),
  secret_not_sensitive: tx("A secret that is not marked as one"),
  unknown_config_key: tx("A setting that does not exist"),
  unsupported_component: tx("A part that is not supported"),
  skill_invalid: tx("The skill is not valid"),
  in_use: tx("In use"),
  key_taken: tx("The name is taken"),
};
export const issueText = (code: Issue["code"]) => ISSUES[code] ?? code;

/** What went wrong with a call, and what to do about it. */
export function problemText(e: unknown): string {
  if (!(e instanceof ApiError)) return errorText(e);
  switch (e.code) {
    case "offline": return tx("The machine is not connected, so nothing changed. Start the collector there and try again.");
    case "update_collector": return tx("The collector of this machine is too old for plugins. Update it, then try again.");
    case "no_answer": return tx("The machine did not answer in time. The change may still happen. Check again in a moment.");
    case "refused": return tx("The machine could not do it: {0}", tr(e.message));
    case "declined": return tx("Not approved: the answer in the window was no, or nobody answered within three minutes. Try again and press “Allow the plugin” there.");
    case "digest_changed": return tx("The plugin changed after this page showed it. Nothing was approved. Read it again, then approve.");
    case "needs_config": return tx("A required value is missing. Fill in the settings and save them first.");
    case "no_window": return tx("This machine cannot show a window.");
    case "needs_approval": return tx("Only an approved plugin can do this. Approve it first.");
    case "in_use": return tx("A run is using this. Wait until it ends, then try again.");
    case "name_differs": return tx("The new files have another name. Install them as a skill of their own.");
    case "source": return tr(e.message);
    case "key_taken": return tx("Another connection of this machine has this name. Choose another one.");
    default: {
      const fields = Object.entries(e.fields).filter(([, v]) => v !== e.message).map(([k, v]) => `${k}: ${tr(v)}`);
      return fields.length ? `${errorText(e)} ${fields.join(" · ")}` : errorText(e);
    }
  }
}
/** Without the name the program only explains itself. */
export const approveCommand = (p: Plugin) => `amc-collector plugin approve ${p.key}`;
