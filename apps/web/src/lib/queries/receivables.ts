import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useQuery } from "@tanstack/react-query";

export type Receivable = ApiSchemas["Receivable"];

export const receivablePath =
  "/api/v1/spaces/{spaceId}/accounts/{accountId}/receivable";
export const receivableCollectionsPath =
  "/api/v1/spaces/{spaceId}/accounts/{accountId}/receivable/collections";
export const receivableLendingsPath =
  "/api/v1/spaces/{spaceId}/accounts/{accountId}/receivable/lendings";

export const receivableKeys = {
  all: (spaceId: string, accountId: string) =>
    ["finance", spaceId, "receivables", accountId] as const,
  detail: (spaceId: string, accountId: string) =>
    [...receivableKeys.all(spaceId, accountId), "detail"] as const,
};

export function useReceivable(
  spaceId: string,
  accountId: string,
  enabled = true,
) {
  return useQuery({
    queryKey: receivableKeys.detail(spaceId, accountId),
    enabled: Boolean(spaceId && accountId) && enabled,
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(receivablePath, {
          signal,
          params: { path: { spaceId, accountId } },
        }),
      ),
    retry: false,
  });
}
