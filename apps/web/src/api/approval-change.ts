import { useQuery } from "@tanstack/react-query";
import { api } from "./client";
import { useFallbackInterval } from "./queries";
import type { components } from "./schema";

/** What a yes to an approval would change. Every name and text in it is untrusted. */
export type ApprovalChange = components["schemas"]["ApprovalChange"];

/** 404: this approval has no preview. Read again after every change of what it names, see api/invalidation.ts. */
export const useApprovalChange = (id: string, enabled: boolean) => {
  const refetchInterval = useFallbackInterval();
  return useQuery({ queryKey: ["approval-change", { id }], queryFn: ({ signal }) => api.get("/approvals/{id}/change", { path: { id }, signal }), enabled, refetchInterval, refetchOnMount: "always" });
};
