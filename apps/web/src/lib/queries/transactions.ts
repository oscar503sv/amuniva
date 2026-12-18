import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiPaths } from "@amuniva/api-client";
import { useInfiniteQuery } from "@tanstack/react-query";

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
