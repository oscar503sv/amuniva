import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useInfiniteQuery } from "@tanstack/react-query";

const path =
  "/api/v1/spaces/{spaceId}/accounts/{accountId}/installment-purchases";

export type InstallmentPurchase =
  ApiSchemas["InstallmentPurchaseList"]["installmentPurchases"][number];

export const installmentPurchasesKey = (spaceId: string, accountId: string) =>
  ["finance", spaceId, "installment-purchases", accountId] as const;

export function useInstallmentPurchases(
  spaceId: string,
  accountId: string,
  enabled = true,
) {
  return useInfiniteQuery({
    queryKey: installmentPurchasesKey(spaceId, accountId),
    enabled: Boolean(spaceId && accountId) && enabled,
    initialPageParam: undefined as string | undefined,
    queryFn: async ({ signal, pageParam }) =>
      unwrap(
        await apiClient.GET(path, {
          signal,
          params: {
            path: { spaceId, accountId },
            query: { pageSize: 20, cursor: pageParam },
          },
        }),
      ),
    getNextPageParam: (last) => last.nextCursor ?? undefined,
    retry: false,
  });
}
