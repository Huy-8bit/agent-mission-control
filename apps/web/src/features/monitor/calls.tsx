import { useEffect, useMemo } from "react";
import type { ToolCall } from "@/api/types";
import { useToolCalls, type ScopeIds } from "@/api/queries";
import { ErrorState, RowSkeleton } from "@/components/states";
import { ToolCallDetail } from "@/features/panels/tool-calls";
import { tx } from "@/lib/i18n";

/** Pages that are read at most to find a call, 100 calls each. */
const MAX_PAGES = 10;

/** The calls with these ids. The server lists calls only by scope, so pages are read until all are found. */
export function useCallsById(ids: readonly string[], scope: ScopeIds) {
  const q = useToolCalls(scope, ids.length > 0);
  const found = useMemo(() => {
    const by = new Map(q.rows.map((c) => [c.id, c]));
    return ids.flatMap((id) => by.get(id) ?? []);
  }, [q.rows, ids]);
  const { hasNextPage, isFetching, fetchNextPage } = q;
  const pages = q.data?.pages.length ?? 0;
  const more = found.length < ids.length && hasNextPage && pages < MAX_PAGES;
  useEffect(() => { if (more && !isFetching) void fetchNextPage(); }, [more, isFetching, fetchNextPage]);
  return { calls: found as ToolCall[], pending: ids.length > 0 && (!q.data || more), error: q.error, retry: () => void q.refetch() };
}

export function CallById({ id, scope }: { id: string; scope: ScopeIds }) {
  const ids = useMemo(() => [id], [id]);
  const { calls, pending, error, retry } = useCallsById(ids, scope);
  const [call] = calls;
  if (call) return <ToolCallDetail call={call} />;
  if (pending) return error ? <ErrorState error={error} retry={retry} /> : <RowSkeleton rows={3} />;
  return <p className="p-3 text-sm text-ink-3">{tx("The input and output of this step are not stored any more, or it is too far back.")}</p>;
}
