import { useQuery, useInfiniteQuery } from "@tanstack/react-query";
import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiPaths } from "@amuniva/api-client";

const path = "/api/v1/spaces/{spaceId}/transactions";
export type TransactionFilters = Omit<
  NonNullable<ApiPaths[typeof path]["get"]["parameters"]["query"]>,
  "cursor"
>;
export const transactionsKey = (spaceId: string) =>
  ["finance", spaceId, "transactions"] as const;

export function useTransactions(
  spaceId: string,
  filters: TransactionFilters = {},
  enabled = true,
) {
  return useInfiniteQuery({
    queryKey: [...transactionsKey(spaceId), filters],
    enabled,
    initialPageParam: undefined as string | undefined,
    queryFn: async ({ signal, pageParam }) =>
      unwrap(
        await apiClient.GET(path, {
          signal,
          params: {
            path: { spaceId },
            query: { ...filters, cursor: pageParam },
          },
        }),
      ),
    getNextPageParam: (last) => last.nextCursor ?? undefined,
    retry: false,
  });
}

export const movementDetailPath =
  "/api/v1/spaces/{spaceId}/transactions/{transactionId}";

export function useActivityCategories(spaceId: string) {
  return useQuery({
    queryKey: ["finance", spaceId, "activity-categories"],
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET("/api/v1/spaces/{spaceId}/categories", {
          signal,
          params: { path: { spaceId } },
        }),
      ),
    select: (data) => data.categories,
    retry: false,
  });
}

export function useMovementDetail(spaceId: string, id: string) {
  return useQuery({
    queryKey: ["finance", spaceId, "transaction", id],
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(movementDetailPath, {
          signal,
          params: { path: { spaceId, transactionId: id } },
        }),
      ),
    retry: false,
  });
}
