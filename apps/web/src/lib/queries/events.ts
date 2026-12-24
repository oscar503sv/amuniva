import { apiClient, unwrap, type ApiSchemas } from "@amuniva/api-client";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { spaceFinanceKey } from "./finance";
export type EventBudget = ApiSchemas["EventBudget"];
export const eventsPath = "/api/v1/spaces/{spaceId}/event-budgets";
export const eventPath = "/api/v1/spaces/{spaceId}/event-budgets/{budgetId}";
const movementsPath =
  "/api/v1/spaces/{spaceId}/event-budgets/{budgetId}/movements";
export const eventLinkPath =
  "/api/v1/spaces/{spaceId}/event-budgets/{budgetId}/movements/{transactionId}";

const eventKey = (id: string) => [...spaceFinanceKey(id), "events"] as const;
export const eventListKey = (spaceId: string, status: EventBudget["status"]) =>
  [...eventKey(spaceId), "list", status] as const;
export function useEvents(
  spaceId: string,
  status: EventBudget["status"] = "ACTIVE",
  enabled = true,
) {
  return useQuery({
    queryKey: eventListKey(spaceId, status),
    enabled,
    retry: false,
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(eventsPath, {
          params: { path: { spaceId }, query: { status } },
          signal,
        }),
      ),
    select: (data) => data.budgets,
  });
}
export function useEvent(spaceId: string, budgetId?: string) {
  return useQuery({
    queryKey: [...eventKey(spaceId), budgetId],
    enabled: !!budgetId,
    retry: false,
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(eventPath, {
          params: { path: { spaceId, budgetId: budgetId! } },
          signal,
        }),
      ),
  });
}
export function useEventMovements(spaceId: string, budgetId: string) {
  return useInfiniteQuery({
    queryKey: [...eventKey(spaceId), budgetId, "movements"],
    initialPageParam: undefined as string | undefined,
    retry: false,
    queryFn: async ({ signal, pageParam }) =>
      unwrap(
        await apiClient.GET(movementsPath, {
          params: { path: { spaceId, budgetId }, query: { cursor: pageParam } },
          signal,
        }),
      ),
    getNextPageParam: (page) => page.nextCursor ?? undefined,
  });
}
