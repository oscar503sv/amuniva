import { apiClient, unwrap } from "@amuniva/api-client";
import { useQuery } from "@tanstack/react-query";

export const accountsPath = "/api/v1/spaces/{spaceId}/accounts";
export const accountPath = "/api/v1/spaces/{spaceId}/accounts/{accountId}";
export type AccountStatus = "ACTIVE" | "ARCHIVED" | "ALL";
export const accountsKey = (spaceId: string) =>
  ["finance", spaceId, "accounts"] as const;

export function useAccounts(
  spaceId: string,
  status: AccountStatus = "ACTIVE",
  enabled = true,
) {
  return useQuery({
    queryKey: [...accountsKey(spaceId), "list", status],
    enabled: Boolean(spaceId) && enabled,
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(accountsPath, {
          signal,
          params: { path: { spaceId }, query: { status } },
        }),
      ),
    select: (data) => data.accounts,
    retry: false,
  });
}

export function useAccount(spaceId: string, accountId: string) {
  return useQuery({
    queryKey: [...accountsKey(spaceId), "detail", accountId],
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(accountPath, {
          signal,
          params: { path: { spaceId, accountId } },
        }),
      ),
    retry: false,
  });
}
