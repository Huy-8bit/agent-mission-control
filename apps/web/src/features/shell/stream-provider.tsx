import { useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import { api } from "@/api/client";
import { InvalidationBatcher } from "@/api/invalidation";
import { StreamClient } from "@/api/stream";
import { activity } from "@/stores/activity";
import { useConnection } from "@/stores/ui";

let client: StreamClient | null = null;
export const reconnectNow = () => client?.reconnect();

/** Puts the newest stored events in front of the live ones, so the view starts with context and has no gap. */
export async function seedActivity(signal?: AbortSignal) {
  const r = await api.get("/events", { query: { limit: 200 }, signal });
  activity.seed(r.items);
}

/** Runs the single event stream while the user is signed in. */
export function useStream() {
  const qc = useQueryClient();
  useEffect(() => {
    const { set } = useConnection.getState();
    const batcher = new InvalidationBatcher(qc);
    let wasLive = false;
    client = new StreamClient({
      onEvents: (events) => {
        activity.push(events);
        batcher.events(events);
        set({ lastUpdateAt: Date.now() });
      },
      onKinds: (kinds) => {
        batcher.kinds(kinds);
        set({ lastUpdateAt: Date.now() });
      },
      onReset: () => {
        batcher.everything();
        // Events were skipped. A list with a hole in it would look complete, so start again.
        activity.clear();
        void seedActivity().catch(() => undefined);
      },
      onState: (state) => {
        // `change` messages are not replayed, so refetch what is on screen after a gap.
        if (state === "live" && wasLive) batcher.everything();
        if (state === "live") wasLive = true;
        set(state === "live" ? { state, lastUpdateAt: Date.now() } : { state });
      },
      onRefused: () => void qc.refetchQueries({ queryKey: ["me"] }),
    });
    client.start();
    return () => {
      client?.stop();
      client = null;
      batcher.dispose();
    };
  }, [qc]);
}
