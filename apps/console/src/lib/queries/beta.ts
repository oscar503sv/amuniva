import { apiClient, unwrap } from "@amuniva/api-client";
import { queryOptions } from "@tanstack/react-query";

export const betaKey = ["console", "beta-invitations"] as const;
export function invitations(cursor?: string) {
  return queryOptions({
    queryKey: [...betaKey, cursor],
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET("/console/api/v1/beta-invitations", {
          params: { query: { cursor } },
          signal,
        }),
      ),
    retry: false,
    gcTime: 0,
  });
}
