import { create } from "zustand";
import { persist } from "zustand/middleware";

/** Where the chat stands: over the page, beside it, or as a page of its own. */
export type Mode = "floating" | "docked" | "page";
export type Focus = { kind: "workspace" | "project" | "task" | "session" | "agent"; id: string };

type Store = {
  mode: Mode; setMode: (mode: Mode) => void;
  width: number; setWidth: (width: number) => void;
  /** What "this" means. Undefined: what the open page shows. Null: nothing in particular. */
  focus: Focus | null | undefined; setFocus: (focus: Focus | null | undefined) => void;
  /** The page from which the full page was opened, to go back to. */
  from: string | undefined; setFrom: (from: string) => void;
};

export const DOCK = 400;
export const useAssistant = create<Store>()(
  persist(
    (set) => ({
      mode: "floating", setMode: (mode) => set({ mode }),
      width: DOCK, setWidth: (width) => set({ width }),
      focus: undefined, setFocus: (focus) => set({ focus }),
      from: undefined, setFrom: (from) => set({ from }),
    }),
    { name: "amc.assistant", partialize: ({ mode, width }) => ({ mode, width }) },
  ),
);
