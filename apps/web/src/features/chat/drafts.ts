import { useCallback } from "react";
import { create } from "zustand";
import { persist } from "zustand/middleware";

const KEEP = 40;
type Drafts = { text: Record<string, { text: string; at: number }>; put: (key: string, text: string) => void };

/** What was typed and not sent, by conversation. Only the text: files are kept by the server, and a message that is not sent yet has none. */
export const useDrafts = create<Drafts>()(
  persist(
    (set) => ({
      text: {},
      put: (key, text) => set((s) => {
        const rest = Object.entries(s.text).filter(([k]) => k !== key);
        return { text: Object.fromEntries((text ? [...rest, [key, { text, at: Date.now() }] as const] : rest).sort((a, b) => b[1].at - a[1].at).slice(0, KEEP)) };
      }),
    }),
    { name: "amc.drafts" },
  ),
);

export function useDraft(key: string): [string, (text: string) => void] {
  const text = useDrafts((s) => s.text[key]?.text ?? "");
  const put = useDrafts((s) => s.put);
  return [text, useCallback((t: string) => put(key, t), [put, key])];
}
