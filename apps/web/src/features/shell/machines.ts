import { useMachines } from "@/api/queries";
import { tx } from "@/lib/i18n";

/** The name of a machine says something only when there are several. */
export const useManyMachines = () => (useMachines().data?.length ?? 0) > 1;

/** Ways to name a machine that leave its name out while there is only one. */
export function useMachineWords() {
  const many = useManyMachines();
  return {
    many,
    /** "Claude Code on desk", or only "Claude Code". */
    on: (provider: string | null | undefined, machine: string | null | undefined) => (many && machine ? tx("{0} on {1}", provider ?? "", machine) : (provider ?? "")),
    place: (machine: string) => (many ? machine : tx("your machine")),
  };
}
