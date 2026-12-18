import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useQuery } from "@tanstack/react-query";

export type Account = ApiSchemas["Account"];

// TODO(AMU-033): replace with the shared accounts query hook and keys from
// `lib/queries/accounts.ts` once merged. Generic ["accounts", spaceId] prefix
// so invalidation shared with accounts/activity works.
export const accountsKey = (spaceId: string | undefined) =>
  ["accounts", spaceId] as const;

export function useActiveAccounts(spaceId: string | undefined) {
  return useQuery({
    queryKey: accountsKey(spaceId),
    enabled: Boolean(spaceId),
    queryFn: async ({ signal }) => {
      const data = await unwrap(
        await apiClient.GET("/api/v1/spaces/{spaceId}/accounts", {
          params: { path: { spaceId: spaceId! }, query: { status: "ACTIVE" } },
          signal,
        }),
      );
      return data.accounts;
    },
  });
}
