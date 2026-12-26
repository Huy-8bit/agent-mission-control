import { create } from "zustand";
import { persist } from "zustand/middleware";
import type { StreamState } from "@/api/stream";

export type ThemeChoice = "system" | "dark" | "light";

type Ui = {
  sidebarCollapsed: boolean;
  toggleSidebar: () => void;
  paletteOpen: boolean;
  setPaletteOpen: (v: boolean) => void;
  helpOpen: boolean;
  setHelpOpen: (v: boolean) => void;
  createTask: { open: boolean; parentId?: string };
  openCreateTask: (parentId?: string) => void;
  closeCreateTask: () => void;
  /** `asked`: the person opened it on this page, so it may take the keyboard. */
  assistant: { open: boolean; id?: string; big?: boolean; size?: { w: number; h: number }; asked?: boolean };
  setAssistant: (p: Partial<Ui["assistant"]>) => void;
};

export const useUi = create<Ui>()(
  persist(
    (set) => ({
      sidebarCollapsed: false,
      toggleSidebar: () => set((s) => ({ sidebarCollapsed: !s.sidebarCollapsed })),
      paletteOpen: false,
      setPaletteOpen: (paletteOpen) => set({ paletteOpen }),
      helpOpen: false,
      setHelpOpen: (helpOpen) => set({ helpOpen }),
      createTask: { open: false },
      openCreateTask: (parentId) => set({ createTask: { open: true, parentId } }),
      closeCreateTask: () => set({ createTask: { open: false } }),
      assistant: { open: false },
      setAssistant: (p) => set((s) => ({ assistant: { ...s.assistant, asked: true, ...p } })),
    }),
    { name: "amc.ui", partialize: (s) => ({ sidebarCollapsed: s.sidebarCollapsed, assistant: { open: s.assistant.open, id: s.assistant.id, big: s.assistant.big, size: s.assistant.size } }) },
  ),
);

type Connection = { state: StreamState; lastUpdateAt: number | null; set: (p: Partial<Omit<Connection, "set">>) => void };
export const useConnection = create<Connection>()((set) => ({ state: "connecting", lastUpdateAt: null, set: (p) => set(p) }));

const THEME_KEY = "amc.theme";
const systemDark = () => typeof matchMedia !== "function" || !matchMedia("(prefers-color-scheme: light)").matches;

function readTheme(): ThemeChoice {
  try {
    const t = localStorage.getItem(THEME_KEY);
    return t === "dark" || t === "light" ? t : "system";
  } catch {
    return "system";
  }
}
function applyTheme(choice: ThemeChoice): "dark" | "light" {
  const t = choice === "system" ? (systemDark() ? "dark" : "light") : choice;
  document.documentElement.dataset.theme = t;
  return t;
}

export type Density = "comfortable" | "compact";
const DENSITY_KEY = "amc.density";
const readDensity = (): Density => {
  try {
    return localStorage.getItem(DENSITY_KEY) === "compact" ? "compact" : "comfortable";
  } catch {
    return "comfortable";
  }
};
const applyDensity = (d: Density) => { document.documentElement.dataset.density = d; return d; };
export const useDensity = create<{ density: Density; setDensity: (d: Density) => void }>()((set) => ({
  density: applyDensity(readDensity()),
  setDensity: (d) => {
    try {
      localStorage.setItem(DENSITY_KEY, d);
    } catch {
      /* not persisted */
    }
    set({ density: applyDensity(d) });
  },
}));

type Theme = { choice: ThemeChoice; resolved: "dark" | "light"; setChoice: (c: ThemeChoice) => void };
export const useTheme = create<Theme>()((set) => {
  const choice = readTheme();
  return {
    choice,
    resolved: applyTheme(choice),
    setChoice: (c) => {
      try {
        if (c === "system") localStorage.removeItem(THEME_KEY);
        else localStorage.setItem(THEME_KEY, c);
      } catch {
        /* storage may be blocked; the choice then lasts for this page */
      }
      set({ choice: c, resolved: applyTheme(c) });
    },
  };
});
if (typeof matchMedia === "function") {
  matchMedia("(prefers-color-scheme: light)").addEventListener?.("change", () => {
    const { choice } = useTheme.getState();
    if (choice === "system") useTheme.setState({ resolved: applyTheme("system") });
  });
}
