import { useSyncExternalStore } from "react";
import { create } from "zustand";
import { persist } from "zustand/middleware";

/** Where the chat stands: over the page, beside it, or as a page of its own. */
export type Mode = "floating" | "docked" | "page";
export type Focus = { kind: "workspace" | "project" | "task" | "session" | "agent"; id: string };

type Store = {
  /** What the person chose. Null: nothing yet, and the size of the window decides. */
  mode: Mode | null; setMode: (mode: Mode) => void;
  width: number; setWidth: (width: number) => void;
  /** What "this" means. Undefined: what the open page shows. Null: nothing in particular. */
  focus: Focus | null | undefined; setFocus: (focus: Focus | null | undefined) => void;
  /** The page from which the full page was opened, to go back to. */
  from: string | undefined; setFrom: (from: string) => void;
};

export const DOCK = 400;
/** Below this width of the window there is no room for a column beside the page. */
export const DOCK_FROM = 1024;
/** From this width the chat stands beside the page unless the person chose otherwise: the navigation (about 250), the chat (400) and a task page with two columns (960) all fit. */
export const DOCK_BY_ITSELF = 1680;

export const shownMode = (chosen: Mode | null, width: number): Mode => {
  const mode = chosen ?? (width >= DOCK_BY_ITSELF ? "docked" : "floating");
  return mode === "docked" && width < DOCK_FROM ? "floating" : mode;
};
const onResize = (fn: () => void) => { window.addEventListener("resize", fn); return () => window.removeEventListener("resize", fn); };
export const useWindowWidth = () => useSyncExternalStore(onResize, () => window.innerWidth);
export const useAssistant = create<Store>()(
  persist(
    (set) => ({
      mode: null, setMode: (mode) => set({ mode }),
      width: DOCK, setWidth: (width) => set({ width }),
      focus: undefined, setFocus: (focus) => set({ focus }),
      from: undefined, setFrom: (from) => set({ from }),
    }),
    {
      name: "amc.assistant", partialize: ({ mode, width }) => ({ mode, width }),
      // "floating" was written for everybody before there was a choice to make, so it says nothing.
      version: 1,
      migrate: (old, version) => {
        const kept = old as Pick<Store, "mode" | "width">;
        return version < 1 && kept.mode === "floating" ? { ...kept, mode: null } : kept;
      },
    },
  ),
);
